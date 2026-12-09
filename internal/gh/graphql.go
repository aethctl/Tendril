package gh

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

// ContributionDay is one square of the contribution calendar.
type ContributionDay struct {
	Date  time.Time
	Count int
	Level int // 0 to 4, GitHub's own quartile
}

// Overview is the dashboard's single GraphQL reading.
type Overview struct {
	Login         string
	Name          string
	AvatarURL     string
	Followers     int
	Contributions int // in the last year
	Calendar      []ContributionDay
	Commits       int // commit contributions this year
	PullsOpened   int
	Reviews       int
	Issues        int
	Repos         []RepoPulse
}

// RepoPulse is a recently pushed repository with its latest default-branch
// commits, their CI state and its newest release.
type RepoPulse struct {
	Slug          string
	Private       bool
	Stars         int
	Forks         int
	PushedAt      time.Time
	DefaultBranch string
	Language      string
	LanguageColor string
	Commits       []PulseCommit
	Release       *PulseRelease
	OpenPulls     int
	OpenIssues    int
}

// PulseCommit is a commit on a default branch.
type PulseCommit struct {
	Oid     string
	Message string
	Date    time.Time
	Author  string
	Login   string
	CI      string // SUCCESS, FAILURE, PENDING, ERROR, EXPECTED or empty
}

// PulseRelease is a repository's newest release.
type PulseRelease struct {
	Name       string
	Tag        string
	Published  time.Time
	Prerelease bool
	Draft      bool
}

const overviewQuery = `query($repos: Int!) {
  viewer {
    login name avatarUrl
    followers { totalCount }
    contributionsCollection {
      totalCommitContributions totalPullRequestContributions
      totalPullRequestReviewContributions totalIssueContributions
      contributionCalendar {
        totalContributions
        weeks { contributionDays { date contributionCount contributionLevel } }
      }
    }
    repositories(first: $repos, orderBy: {field: PUSHED_AT, direction: DESC},
      ownerAffiliations: [OWNER, COLLABORATOR, ORGANIZATION_MEMBER]) {
      nodes {
        nameWithOwner isPrivate stargazerCount forkCount pushedAt
        primaryLanguage { name color }
        pullRequests(states: OPEN) { totalCount }
        issues(states: OPEN) { totalCount }
        releases(first: 1, orderBy: {field: CREATED_AT, direction: DESC}) {
          nodes { name tagName publishedAt isPrerelease isDraft }
        }
        defaultBranchRef {
          name
          target { ... on Commit {
            history(first: 6) { nodes {
              oid messageHeadline committedDate
              author { name user { login } }
              statusCheckRollup { state }
            } }
          } }
        }
      }
    }
  }
}`

// Overview reads the viewer's profile, contribution year and recently pushed
// repositories in one request.
func (c *Client) Overview(ctx context.Context, repos int) (Overview, error) {
	var data struct {
		Viewer struct {
			Login     string
			Name      string
			AvatarURL string `json:"avatarUrl"`
			Followers struct{ TotalCount int }
			Contrib   struct {
				TotalCommitContributions            int
				TotalPullRequestContributions       int
				TotalPullRequestReviewContributions int
				TotalIssueContributions             int
				ContributionCalendar                struct {
					TotalContributions int
					Weeks              []struct {
						ContributionDays []struct {
							Date              string
							ContributionCount int
							ContributionLevel string
						}
					}
				}
			} `json:"contributionsCollection"`
			Repositories struct {
				Nodes []struct {
					NameWithOwner   string
					IsPrivate       bool
					StargazerCount  int
					ForkCount       int
					PushedAt        time.Time
					PrimaryLanguage *struct{ Name, Color string }
					PullRequests    struct{ TotalCount int }
					Issues          struct{ TotalCount int }
					Releases        struct {
						Nodes []struct {
							Name, TagName         string
							PublishedAt           *time.Time
							IsPrerelease, IsDraft bool
						}
					}
					DefaultBranchRef *struct {
						Name   string
						Target struct {
							History struct {
								Nodes []struct {
									Oid             string
									MessageHeadline string
									CommittedDate   time.Time
									Author          struct {
										Name string
										User *struct{ Login string }
									}
									StatusCheckRollup *struct{ State string }
								}
							}
						}
					}
				}
			}
		}
	}
	if err := c.GraphQL(ctx, overviewQuery, map[string]any{"repos": repos}, &data); err != nil {
		return Overview{}, err
	}
	v := data.Viewer
	o := Overview{
		Login: v.Login, Name: v.Name, AvatarURL: v.AvatarURL, Followers: v.Followers.TotalCount,
		Contributions: v.Contrib.ContributionCalendar.TotalContributions,
		Commits:       v.Contrib.TotalCommitContributions,
		PullsOpened:   v.Contrib.TotalPullRequestContributions,
		Reviews:       v.Contrib.TotalPullRequestReviewContributions,
		Issues:        v.Contrib.TotalIssueContributions,
	}
	for _, w := range v.Contrib.ContributionCalendar.Weeks {
		for _, d := range w.ContributionDays {
			t, _ := time.Parse("2006-01-02", d.Date)
			o.Calendar = append(o.Calendar, ContributionDay{Date: t, Count: d.ContributionCount, Level: level(d.ContributionLevel)})
		}
	}
	for _, n := range v.Repositories.Nodes {
		p := RepoPulse{Slug: n.NameWithOwner, Private: n.IsPrivate, Stars: n.StargazerCount, Forks: n.ForkCount,
			PushedAt: n.PushedAt, OpenPulls: n.PullRequests.TotalCount, OpenIssues: n.Issues.TotalCount}
		if n.PrimaryLanguage != nil {
			p.Language, p.LanguageColor = n.PrimaryLanguage.Name, n.PrimaryLanguage.Color
		}
		if len(n.Releases.Nodes) > 0 {
			r := n.Releases.Nodes[0]
			p.Release = &PulseRelease{Name: r.Name, Tag: r.TagName, Prerelease: r.IsPrerelease, Draft: r.IsDraft}
			if r.PublishedAt != nil {
				p.Release.Published = *r.PublishedAt
			}
		}
		if b := n.DefaultBranchRef; b != nil {
			p.DefaultBranch = b.Name
			for _, h := range b.Target.History.Nodes {
				pc := PulseCommit{Oid: h.Oid, Message: h.MessageHeadline, Date: h.CommittedDate, Author: h.Author.Name}
				if h.Author.User != nil {
					pc.Login = h.Author.User.Login
				}
				if h.StatusCheckRollup != nil {
					pc.CI = h.StatusCheckRollup.State
				}
				p.Commits = append(p.Commits, pc)
			}
		}
		o.Repos = append(o.Repos, p)
	}
	return o, nil
}

func level(s string) int {
	switch s {
	case "FIRST_QUARTILE":
		return 1
	case "SECOND_QUARTILE":
		return 2
	case "THIRD_QUARTILE":
		return 3
	case "FOURTH_QUARTILE":
		return 4
	}
	return 0
}

// PullSummary is a pull request in a global list, with what blocks it.
type PullSummary struct {
	Repo           string
	Number         int
	Title          string
	Author         string
	Draft          bool
	State          string // OPEN, CLOSED, MERGED
	UpdatedAt      time.Time
	CreatedAt      time.Time
	ReviewDecision string // APPROVED, CHANGES_REQUESTED, REVIEW_REQUIRED or empty
	Checks         string // rollup: SUCCESS, FAILURE, PENDING, ERROR or empty
	Mergeable      string // MERGEABLE, CONFLICTING, UNKNOWN
	Additions      int
	Deletions      int
	Comments       int
	HeadRef        string
	BaseRef        string
}

const pullSearchQuery = `query($q: String!, $n: Int!) {
  search(query: $q, type: ISSUE, first: $n) {
    nodes { ... on PullRequest {
      number title isDraft state updatedAt createdAt reviewDecision mergeable
      additions deletions headRefName baseRefName
      comments { totalCount }
      author { login }
      repository { nameWithOwner }
      commits(last: 1) { nodes { commit { statusCheckRollup { state } } } }
    } }
  }
}`

// SearchPulls runs a pull request search through GraphQL, so each result
// carries its review decision, check state and mergeability.
func (c *Client) SearchPulls(ctx context.Context, query string, n int) ([]PullSummary, error) {
	if !strings.Contains(query, "is:pr") {
		query = "is:pr " + query
	}
	var data struct {
		Search struct {
			Nodes []struct {
				Number                   int
				Title                    string
				IsDraft                  bool
				State                    string
				UpdatedAt, CreatedAt     time.Time
				ReviewDecision           string
				Mergeable                string
				Additions, Deletions     int
				HeadRefName, BaseRefName string
				Comments                 struct{ TotalCount int }
				Author                   *struct{ Login string }
				Repository               struct{ NameWithOwner string }
				Commits                  struct {
					Nodes []struct {
						Commit struct {
							StatusCheckRollup *struct{ State string }
						}
					}
				}
			}
		}
	}
	if err := c.GraphQL(ctx, pullSearchQuery, map[string]any{"q": query, "n": n}, &data); err != nil {
		return nil, err
	}
	var out []PullSummary
	for _, p := range data.Search.Nodes {
		if p.Number == 0 {
			continue
		}
		s := PullSummary{Repo: p.Repository.NameWithOwner, Number: p.Number, Title: p.Title, Draft: p.IsDraft, State: p.State,
			UpdatedAt: p.UpdatedAt, CreatedAt: p.CreatedAt, ReviewDecision: p.ReviewDecision, Mergeable: p.Mergeable,
			Additions: p.Additions, Deletions: p.Deletions, Comments: p.Comments.TotalCount, HeadRef: p.HeadRefName, BaseRef: p.BaseRefName}
		if p.Author != nil {
			s.Author = p.Author.Login
		}
		if len(p.Commits.Nodes) > 0 && p.Commits.Nodes[0].Commit.StatusCheckRollup != nil {
			s.Checks = p.Commits.Nodes[0].Commit.StatusCheckRollup.State
		}
		out = append(out, s)
	}
	return out, nil
}

// Check is one required or optional check on a pull request's head.
type Check struct {
	Name     string
	State    string // SUCCESS, FAILURE, PENDING, ... normalised from runs and statuses
	Required bool
	URL      string
	Summary  string
	RunID    int64 // the Actions run, when the check is a GitHub Actions job
}

// PullDetail is everything the pull request workspace shows at once.
type PullDetail struct {
	ID               string // GraphQL node id, for draft and ready mutations
	Repo             string
	Number           int
	Title            string
	Body             string
	State            string
	Draft            bool
	Author           string
	AuthorAvatar     string
	HeadRef, BaseRef string
	HeadOid          string
	CreatedAt        time.Time
	UpdatedAt        time.Time
	Mergeable        string // MERGEABLE, CONFLICTING, UNKNOWN
	MergeState       string // CLEAN, BLOCKED, BEHIND, DIRTY, UNSTABLE, HAS_HOOKS, DRAFT, UNKNOWN
	ReviewDecision   string
	Additions        int
	Deletions        int
	ChangedFiles     int
	CommitCount      int
	CanUpdate        bool
	AllowMerge       bool
	AllowSquash      bool
	AllowRebase      bool
	Checks           []Check
	Timeline         []TimelineItem
	Reviewers        []string // requested, not yet reviewed
}

// TimelineItem is one entry in the conversation.
type TimelineItem struct {
	Kind   string // comment, review, commit, event
	Author string
	Body   string
	State  string // a review's state or an event's description
	At     time.Time
}

const pullDetailQuery = `query($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    mergeCommitAllowed squashMergeAllowed rebaseMergeAllowed
    pullRequest(number: $number) {
      id number title body state isDraft createdAt updatedAt
      mergeable mergeStateStatus reviewDecision viewerCanUpdate
      additions deletions changedFiles headRefName baseRefName headRefOid
      author { login avatarUrl }
      commits(last: 1) { totalCount nodes { commit { statusCheckRollup { contexts(first: 100) { nodes {
        __typename
        ... on CheckRun { name status conclusion detailsUrl isRequired(pullRequestNumber: $number) title
          checkSuite { workflowRun { databaseId } } }
        ... on StatusContext { context state targetUrl description isRequired(pullRequestNumber: $number) }
      } } } } } }
      reviewRequests(first: 20) { nodes { requestedReviewer { ... on User { login } ... on Team { name } } } }
      timelineItems(last: 100, itemTypes: [ISSUE_COMMENT, PULL_REQUEST_REVIEW, PULL_REQUEST_COMMIT,
        MERGED_EVENT, CLOSED_EVENT, REOPENED_EVENT, READY_FOR_REVIEW_EVENT, CONVERT_TO_DRAFT_EVENT, HEAD_REF_FORCE_PUSHED_EVENT]) {
        nodes {
          __typename
          ... on IssueComment { author { login } body createdAt }
          ... on PullRequestReview { author { login } body state submittedAt }
          ... on PullRequestCommit { commit { messageHeadline committedDate abbreviatedOid author { name user { login } } } }
          ... on MergedEvent { actor { login } createdAt }
          ... on ClosedEvent { actor { login } createdAt }
          ... on ReopenedEvent { actor { login } createdAt }
          ... on ReadyForReviewEvent { actor { login } createdAt }
          ... on ConvertToDraftEvent { actor { login } createdAt }
          ... on HeadRefForcePushedEvent { actor { login } createdAt }
        }
      }
    }
  }
}`

// PullDetail reads one pull request with its checks, reviews and conversation.
func (c *Client) PullDetail(ctx context.Context, slug string, number int) (PullDetail, error) {
	owner, name, _ := strings.Cut(slug, "/")
	type actor struct{ Login string }
	var data struct {
		Repository struct {
			MergeCommitAllowed, SquashMergeAllowed, RebaseMergeAllowed bool
			PullRequest                                                struct {
				ID, Title, Body, State                      string
				Number                                      int
				IsDraft, ViewerCanUpdate                    bool
				CreatedAt, UpdatedAt                        time.Time
				Mergeable, MergeStateStatus, ReviewDecision string
				Additions, Deletions, ChangedFiles          int
				HeadRefName, BaseRefName, HeadRefOid        string
				Author                                      *struct{ Login, AvatarURL string }
				Commits                                     struct {
					TotalCount int
					Nodes      []struct {
						Commit struct {
							StatusCheckRollup *struct {
								Contexts struct {
									Nodes []struct {
										Typename   string `json:"__typename"`
										Name       string
										Status     string
										Conclusion string
										DetailsURL string `json:"detailsUrl"`
										IsRequired bool
										Title      string
										CheckSuite *struct {
											WorkflowRun *struct{ DatabaseID int64 } `json:"workflowRun"`
										}
										Context     string
										State       string
										TargetURL   string `json:"targetUrl"`
										Description string
									}
								}
							}
						}
					}
				}
				ReviewRequests struct {
					Nodes []struct {
						RequestedReviewer struct{ Login, Name string }
					}
				}
				TimelineItems struct {
					Nodes []struct {
						Typename    string `json:"__typename"`
						Author      *actor
						Actor       *actor
						Body        string
						State       string
						CreatedAt   time.Time
						SubmittedAt time.Time
						Commit      *struct {
							MessageHeadline string
							CommittedDate   time.Time
							AbbreviatedOid  string
							Author          struct {
								Name string
								User *actor
							}
						}
					}
				}
			}
		}
	}
	err := c.GraphQL(ctx, pullDetailQuery, map[string]any{"owner": owner, "name": name, "number": number}, &data)
	if err != nil {
		return PullDetail{}, err
	}
	r := data.Repository
	p := r.PullRequest
	d := PullDetail{
		ID: p.ID, Repo: slug, Number: p.Number, Title: p.Title, Body: p.Body, State: p.State, Draft: p.IsDraft,
		HeadRef: p.HeadRefName, BaseRef: p.BaseRefName, HeadOid: p.HeadRefOid, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
		Mergeable: p.Mergeable, MergeState: p.MergeStateStatus, ReviewDecision: p.ReviewDecision,
		Additions: p.Additions, Deletions: p.Deletions, ChangedFiles: p.ChangedFiles, CommitCount: p.Commits.TotalCount,
		CanUpdate: p.ViewerCanUpdate, AllowMerge: r.MergeCommitAllowed, AllowSquash: r.SquashMergeAllowed, AllowRebase: r.RebaseMergeAllowed,
	}
	if p.Author != nil {
		d.Author, d.AuthorAvatar = p.Author.Login, p.Author.AvatarURL
	}
	if len(p.Commits.Nodes) > 0 && p.Commits.Nodes[0].Commit.StatusCheckRollup != nil {
		for _, n := range p.Commits.Nodes[0].Commit.StatusCheckRollup.Contexts.Nodes {
			ch := Check{Required: n.IsRequired}
			if n.Typename == "CheckRun" {
				ch.Name, ch.URL, ch.Summary = n.Name, n.DetailsURL, n.Title
				ch.State = checkRunState(n.Status, n.Conclusion)
				if n.CheckSuite != nil && n.CheckSuite.WorkflowRun != nil {
					ch.RunID = n.CheckSuite.WorkflowRun.DatabaseID
				}
			} else {
				ch.Name, ch.URL, ch.Summary, ch.State = n.Context, n.TargetURL, n.Description, n.State
			}
			d.Checks = append(d.Checks, ch)
		}
	}
	for _, rr := range p.ReviewRequests.Nodes {
		name := rr.RequestedReviewer.Login
		if name == "" {
			name = rr.RequestedReviewer.Name
		}
		if name != "" {
			d.Reviewers = append(d.Reviewers, name)
		}
	}
	login := func(a *actor) string {
		if a == nil {
			return "ghost"
		}
		return a.Login
	}
	for _, t := range p.TimelineItems.Nodes {
		switch t.Typename {
		case "IssueComment":
			d.Timeline = append(d.Timeline, TimelineItem{Kind: "comment", Author: login(t.Author), Body: t.Body, At: t.CreatedAt})
		case "PullRequestReview":
			if t.State == "PENDING" {
				continue
			}
			d.Timeline = append(d.Timeline, TimelineItem{Kind: "review", Author: login(t.Author), Body: t.Body, State: t.State, At: t.SubmittedAt})
		case "PullRequestCommit":
			if t.Commit != nil {
				who := t.Commit.Author.Name
				if t.Commit.Author.User != nil {
					who = t.Commit.Author.User.Login
				}
				d.Timeline = append(d.Timeline, TimelineItem{Kind: "commit", Author: who, Body: t.Commit.MessageHeadline, State: t.Commit.AbbreviatedOid, At: t.Commit.CommittedDate})
			}
		default:
			words := map[string]string{
				"MergedEvent": "merged this", "ClosedEvent": "closed this", "ReopenedEvent": "reopened this",
				"ReadyForReviewEvent": "marked this ready for review", "ConvertToDraftEvent": "turned this into a draft",
				"HeadRefForcePushedEvent": "force-pushed the branch",
			}
			if w, ok := words[t.Typename]; ok {
				d.Timeline = append(d.Timeline, TimelineItem{Kind: "event", Author: login(t.Actor), State: w, At: t.CreatedAt})
			}
		}
	}
	return d, nil
}

func checkRunState(status, conclusion string) string {
	if status != "COMPLETED" {
		return "PENDING"
	}
	switch conclusion {
	case "SUCCESS", "NEUTRAL", "SKIPPED":
		return "SUCCESS"
	case "CANCELLED":
		return "CANCELLED"
	case "ACTION_REQUIRED":
		return "ACTION_REQUIRED"
	}
	return "FAILURE"
}

// SetDraft turns a pull request into a draft or marks it ready for review.
func (c *Client) SetDraft(ctx context.Context, nodeID string, draft bool) error {
	mutation := `mutation($id: ID!) { markPullRequestReadyForReview(input: {pullRequestId: $id}) { clientMutationId } }`
	if draft {
		mutation = `mutation($id: ID!) { convertPullRequestToDraft(input: {pullRequestId: $id}) { clientMutationId } }`
	}
	var out map[string]any
	return c.GraphQL(ctx, mutation, map[string]any{"id": nodeID}, &out)
}
