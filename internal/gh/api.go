package gh

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

func esc(s string) string { return url.PathEscape(s) }

func repoPath(slug string) string {
	owner, name, _ := strings.Cut(slug, "/")
	return "repos/" + esc(owner) + "/" + esc(name)
}

// Viewer returns the signed-in user.
func (c *Client) Viewer(ctx context.Context) (User, error) {
	var u User
	_, err := c.Get(ctx, "user", &u)
	return u, err
}

// Orgs lists the viewer's organisations.
func (c *Client) Orgs(ctx context.Context) ([]Org, error) {
	orgs, _, err := Pages[Org](ctx, c, "user/orgs?per_page=100", 3)
	return orgs, err
}

// Repos lists every repository the viewer owns, collaborates on or reaches
// through an organisation, most recently pushed first.
func (c *Client) Repos(ctx context.Context, maxPages int) ([]Repo, bool, error) {
	return Pages[Repo](ctx, c, "user/repos?per_page=100&sort=pushed&affiliation=owner,collaborator,organization_member", maxPages)
}

type RepositorySearch struct {
	Total      int    `json:"total_count"`
	Incomplete bool   `json:"incomplete_results"`
	Items      []Repo `json:"items"`
}

func (c *Client) SearchRepositories(ctx context.Context, query string, page int) (RepositorySearch, error) {
	var res RepositorySearch
	q := url.Values{"q": {strings.TrimSpace(query)}, "per_page": {"50"}, "page": {strconv.Itoa(max(1, min(page, 20)))}}
	_, err := c.Get(ctx, "search/repositories?"+q.Encode(), &res)
	return res, err
}

// Repo reads one repository.
func (c *Client) Repo(ctx context.Context, slug string) (Repo, error) {
	var r Repo
	_, err := c.Get(ctx, repoPath(slug), &r)
	return r, err
}

// NewRepo describes a repository to create.
type NewRepo struct {
	Org         string `json:"-"` // empty: the viewer's own account
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Private     bool   `json:"private"`
	AutoInit    bool   `json:"auto_init"`
	License     string `json:"license_template,omitempty"`
	Gitignore   string `json:"gitignore_template,omitempty"`
}

// CreateRepo creates a repository.
func (c *Client) CreateRepo(ctx context.Context, n NewRepo) (Repo, error) {
	path := "user/repos"
	if n.Org != "" {
		path = "orgs/" + esc(n.Org) + "/repos"
	}
	var r Repo
	err := c.Send(ctx, http.MethodPost, path, n, &r)
	return r, err
}

// Readme returns the repository's README as text.
func (c *Client) Readme(ctx context.Context, slug, ref string) (string, error) {
	text, _, err := c.ReadmeDocument(ctx, slug, ref)
	return text, err
}

func (c *Client) ReadmeDocument(ctx context.Context, slug, ref string) (string, string, error) {
	p := repoPath(slug) + "/readme"
	if ref != "" {
		p += "?ref=" + url.QueryEscape(ref)
	}
	var content Content
	if _, err := c.Get(ctx, p, &content); err != nil {
		return "", "", err
	}
	text, err := decodeContent(content)
	return text, content.Path, err
}

func (c *Client) ReadAsset(ctx context.Context, slug, path, ref string, w io.Writer) error {
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for i := range parts {
		parts[i] = esc(parts[i])
	}
	p := repoPath(slug) + "/contents/" + strings.Join(parts, "/")
	if ref != "" {
		p += "?ref=" + url.QueryEscape(ref)
	}
	return c.Download(ctx, p, "application/vnd.github.raw+json", w, nil)
}

func decodeContent(c Content) (string, error) {
	if c.Encoding != "base64" {
		return c.Content, nil
	}
	data, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(c.Content, "\n", ""))
	return string(data), err
}

// Contents lists a folder at ref.
func (c *Client) Contents(ctx context.Context, slug, path, ref string) ([]Content, error) {
	p := repoPath(slug) + "/contents/" + strings.TrimPrefix(path, "/")
	if ref != "" {
		p += "?ref=" + url.QueryEscape(ref)
	}
	var list []Content
	_, err := c.Get(ctx, p, &list)
	return list, err
}

// File reads one file's text at ref (files above 1 MB are not served inline).
func (c *Client) File(ctx context.Context, slug, path, ref string) (string, error) {
	p := repoPath(slug) + "/contents/" + strings.TrimPrefix(path, "/")
	if ref != "" {
		p += "?ref=" + url.QueryEscape(ref)
	}
	var content Content
	if _, err := c.Get(ctx, p, &content); err != nil {
		return "", err
	}
	if content.Encoding == "none" || (content.Content == "" && content.Size > 0) {
		return "", fmt.Errorf("%s is too large to show here; open it on GitHub", path)
	}
	return decodeContent(content)
}

// Branches lists remote branches.
func (c *Client) Branches(ctx context.Context, slug string) ([]Branch, error) {
	b, _, err := Pages[Branch](ctx, c, repoPath(slug)+"/branches?per_page=100", 5)
	return b, err
}

// PullFilter narrows a repository's pull request list.
type PullFilter struct {
	State string // open, closed, all
}

// Pulls lists a repository's pull requests, newest update first.
func (c *Client) Pulls(ctx context.Context, slug string, f PullFilter) ([]Pull, error) {
	state := f.State
	if state == "" {
		state = "open"
	}
	p, _, err := Pages[Pull](ctx, c, repoPath(slug)+"/pulls?per_page=50&sort=updated&direction=desc&state="+state, 2)
	return p, err
}

// Pull reads one pull request.
func (c *Client) Pull(ctx context.Context, slug string, number int) (Pull, error) {
	var p Pull
	_, err := c.Get(ctx, fmt.Sprintf("%s/pulls/%d", repoPath(slug), number), &p)
	return p, err
}

// PullFiles lists a pull request's changed files (GitHub serves up to 3000).
func (c *Client) PullFiles(ctx context.Context, slug string, number int) ([]PullFile, error) {
	f, _, err := Pages[PullFile](ctx, c, fmt.Sprintf("%s/pulls/%d/files?per_page=100", repoPath(slug), number), 30)
	return f, err
}

// NewPull describes a pull request to open.
type NewPull struct {
	Title string `json:"title"`
	Head  string `json:"head"`
	Base  string `json:"base"`
	Body  string `json:"body,omitempty"`
	Draft bool   `json:"draft"`
}

// CreatePull opens a pull request.
func (c *Client) CreatePull(ctx context.Context, slug string, n NewPull) (Pull, error) {
	var p Pull
	err := c.Send(ctx, http.MethodPost, repoPath(slug)+"/pulls", n, &p)
	return p, err
}

// EditPull changes a pull request's title, body or state (open, closed).
func (c *Client) EditPull(ctx context.Context, slug string, number int, fields map[string]any) (Pull, error) {
	var p Pull
	err := c.Send(ctx, http.MethodPatch, fmt.Sprintf("%s/pulls/%d", repoPath(slug), number), fields, &p)
	return p, err
}

// Reviews lists a pull request's reviews.
func (c *Client) Reviews(ctx context.Context, slug string, number int) ([]Review, error) {
	r, _, err := Pages[Review](ctx, c, fmt.Sprintf("%s/pulls/%d/reviews?per_page=100", repoPath(slug), number), 5)
	return r, err
}

type PullReviewComment struct {
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Body     string `json:"body"`
	DiffHunk string `json:"diff_hunk"`
}

func (c *Client) PullReviewComments(ctx context.Context, slug string, number int) ([]PullReviewComment, error) {
	items, _, err := Pages[PullReviewComment](ctx, c, fmt.Sprintf("%s/pulls/%d/comments?per_page=100", repoPath(slug), number), 3)
	return items, err
}

// SubmitReview submits a review: APPROVE, REQUEST_CHANGES or COMMENT.
func (c *Client) SubmitReview(ctx context.Context, slug string, number int, event, body string) error {
	return c.Send(ctx, http.MethodPost, fmt.Sprintf("%s/pulls/%d/reviews", repoPath(slug), number),
		map[string]string{"event": event, "body": body}, nil)
}

// Merge merges a pull request with merge, squash or rebase, only if the head
// is still sha, so a push that lands while the user decides is never merged
// unseen.
func (c *Client) Merge(ctx context.Context, slug string, number int, method, sha, title string) error {
	body := map[string]string{"merge_method": method, "sha": sha}
	if title != "" {
		body["commit_title"] = title
	}
	return c.Send(ctx, http.MethodPut, fmt.Sprintf("%s/pulls/%d/merge", repoPath(slug), number), body, nil)
}

// Comments lists the conversation of an issue or pull request.
func (c *Client) Comments(ctx context.Context, slug string, number int) ([]Comment, error) {
	cm, _, err := Pages[Comment](ctx, c, fmt.Sprintf("%s/issues/%d/comments?per_page=100", repoPath(slug), number), 10)
	return cm, err
}

// AddComment posts to the conversation of an issue or pull request.
func (c *Client) AddComment(ctx context.Context, slug string, number int, body string) (Comment, error) {
	var cm Comment
	err := c.Send(ctx, http.MethodPost, fmt.Sprintf("%s/issues/%d/comments", repoPath(slug), number), map[string]string{"body": body}, &cm)
	return cm, err
}

// Search runs an issue or pull request search, for the global lists.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]Issue, error) {
	var res struct {
		Items []Issue `json:"items"`
	}
	per := min(max(limit, 1), 100)
	_, err := c.Get(ctx, "search/issues?per_page="+strconv.Itoa(per)+"&sort=updated&q="+url.QueryEscape(query), &res)
	return res.Items, err
}

// IssueFilter narrows a repository's issue list.
type IssueFilter struct {
	State    string // open, closed, all
	Labels   string
	Assignee string
}

// Issues lists issues (not pull requests), newest update first.
func (c *Client) Issues(ctx context.Context, slug string, f IssueFilter) ([]Issue, error) {
	state := f.State
	if state == "" {
		state = "open"
	}
	q := "per_page=50&sort=updated&state=" + state
	if f.Labels != "" {
		q += "&labels=" + url.QueryEscape(f.Labels)
	}
	if f.Assignee != "" {
		q += "&assignee=" + url.QueryEscape(f.Assignee)
	}
	all, _, err := Pages[Issue](ctx, c, repoPath(slug)+"/issues?"+q, 3)
	issues := all[:0]
	for _, i := range all {
		if !i.IsPR() {
			issues = append(issues, i)
		}
	}
	return issues, err
}

// IssueFields create or change an issue. Nil fields are left as they are.
type IssueFields struct {
	Title     *string   `json:"title,omitempty"`
	Body      *string   `json:"body,omitempty"`
	State     *string   `json:"state,omitempty"`
	Labels    *[]string `json:"labels,omitempty"`
	Assignees *[]string `json:"assignees,omitempty"`
	Milestone *int      `json:"milestone,omitempty"`
}

// Issue reads one issue.
func (c *Client) Issue(ctx context.Context, slug string, number int) (Issue, error) {
	var i Issue
	_, err := c.Get(ctx, fmt.Sprintf("%s/issues/%d", repoPath(slug), number), &i)
	return i, err
}

// CreateIssue opens an issue.
func (c *Client) CreateIssue(ctx context.Context, slug string, f IssueFields) (Issue, error) {
	var i Issue
	err := c.Send(ctx, http.MethodPost, repoPath(slug)+"/issues", f, &i)
	return i, err
}

// EditIssue changes an issue.
func (c *Client) EditIssue(ctx context.Context, slug string, number int, f IssueFields) (Issue, error) {
	var i Issue
	err := c.Send(ctx, http.MethodPatch, fmt.Sprintf("%s/issues/%d", repoPath(slug), number), f, &i)
	return i, err
}

// Labels lists a repository's labels.
func (c *Client) Labels(ctx context.Context, slug string) ([]Label, error) {
	l, _, err := Pages[Label](ctx, c, repoPath(slug)+"/labels?per_page=100", 3)
	return l, err
}

// Milestones lists open milestones.
func (c *Client) Milestones(ctx context.Context, slug string) ([]Milestone, error) {
	m, _, err := Pages[Milestone](ctx, c, repoPath(slug)+"/milestones?per_page=100&state=open", 2)
	return m, err
}

// Assignees lists users who can be assigned.
func (c *Client) Assignees(ctx context.Context, slug string) ([]User, error) {
	u, _, err := Pages[User](ctx, c, repoPath(slug)+"/assignees?per_page=100", 3)
	return u, err
}

// Workflows lists a repository's workflows.
func (c *Client) Workflows(ctx context.Context, slug string) ([]Workflow, error) {
	var res struct {
		Workflows []Workflow `json:"workflows"`
	}
	_, err := c.Get(ctx, repoPath(slug)+"/actions/workflows?per_page=100", &res)
	return res.Workflows, err
}

// RunFilter narrows run history.
type RunFilter struct {
	HeadSHA  string
	Workflow int64
	Branch   string
	Status   string // completed, in_progress, failure, success, queued
	PerPage  int
}

// Runs lists workflow runs, newest first.
func (c *Client) Runs(ctx context.Context, slug string, f RunFilter) ([]Run, error) {
	per := f.PerPage
	if per == 0 {
		per = 30
	}
	path := repoPath(slug) + "/actions/runs"
	if f.Workflow != 0 {
		path = fmt.Sprintf("%s/actions/workflows/%d/runs", repoPath(slug), f.Workflow)
	}
	q := "?per_page=" + strconv.Itoa(per)
	if f.Branch != "" {
		q += "&branch=" + url.QueryEscape(f.Branch)
	}
	if f.HeadSHA != "" {
		q += "&head_sha=" + url.QueryEscape(f.HeadSHA)
	}
	if f.Status != "" {
		q += "&status=" + url.QueryEscape(f.Status)
	}
	var res struct {
		Runs []Run `json:"workflow_runs"`
	}
	_, err := c.Get(ctx, path+q, &res)
	return res.Runs, err
}

// Run reads one run.
func (c *Client) Run(ctx context.Context, slug string, id int64) (Run, error) {
	var r Run
	_, err := c.Get(ctx, fmt.Sprintf("%s/actions/runs/%d", repoPath(slug), id), &r)
	return r, err
}

// Jobs lists the latest attempt's jobs of a run, with their steps.
func (c *Client) Jobs(ctx context.Context, slug string, run int64) ([]Job, error) {
	var res struct {
		Jobs []Job `json:"jobs"`
	}
	_, err := c.Get(ctx, fmt.Sprintf("%s/actions/runs/%d/jobs?per_page=100", repoPath(slug), run), &res)
	return res.Jobs, err
}

// Artifacts lists a run's artifacts.
func (c *Client) Artifacts(ctx context.Context, slug string, run int64) ([]Artifact, error) {
	var res struct {
		Artifacts []Artifact `json:"artifacts"`
	}
	_, err := c.Get(ctx, fmt.Sprintf("%s/actions/runs/%d/artifacts?per_page=100", repoPath(slug), run), &res)
	return res.Artifacts, err
}

// Rerun starts a whole run again.
func (c *Client) Rerun(ctx context.Context, slug string, run int64) error {
	return c.Send(ctx, http.MethodPost, fmt.Sprintf("%s/actions/runs/%d/rerun", repoPath(slug), run), nil, nil)
}

// RerunFailed starts only the failed jobs of a run again.
func (c *Client) RerunFailed(ctx context.Context, slug string, run int64) error {
	return c.Send(ctx, http.MethodPost, fmt.Sprintf("%s/actions/runs/%d/rerun-failed-jobs", repoPath(slug), run), nil, nil)
}

// RerunJob starts one job again.
func (c *Client) RerunJob(ctx context.Context, slug string, job int64) error {
	return c.Send(ctx, http.MethodPost, fmt.Sprintf("%s/actions/jobs/%d/rerun", repoPath(slug), job), nil, nil)
}

// CancelRun cancels an active run.
func (c *Client) CancelRun(ctx context.Context, slug string, run int64) error {
	return c.Send(ctx, http.MethodPost, fmt.Sprintf("%s/actions/runs/%d/cancel", repoPath(slug), run), nil, nil)
}

// Releases lists releases, newest first.
func (c *Client) Releases(ctx context.Context, slug string) ([]Release, error) {
	r, _, err := Pages[Release](ctx, c, repoPath(slug)+"/releases?per_page=50", 2)
	return r, err
}

// Tags lists tags on GitHub.
func (c *Client) Tags(ctx context.Context, slug string) ([]GitTag, error) {
	t, _, err := Pages[GitTag](ctx, c, repoPath(slug)+"/tags?per_page=100", 2)
	return t, err
}

// ReleaseFields create or change a release.
type ReleaseFields struct {
	TagName    string `json:"tag_name,omitempty"`
	Target     string `json:"target_commitish,omitempty"`
	Name       string `json:"name"`
	Body       string `json:"body"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

// CreateRelease creates a release (a draft stays private until published).
func (c *Client) CreateRelease(ctx context.Context, slug string, f ReleaseFields) (Release, error) {
	var r Release
	err := c.Send(ctx, http.MethodPost, repoPath(slug)+"/releases", f, &r)
	return r, err
}

// EditRelease changes a release; clearing Draft publishes it.
func (c *Client) EditRelease(ctx context.Context, slug string, id int64, f ReleaseFields) (Release, error) {
	var r Release
	err := c.Send(ctx, http.MethodPatch, fmt.Sprintf("%s/releases/%d", repoPath(slug), id), f, &r)
	return r, err
}

// DeleteRelease deletes a release; its tag stays. The interface asks first.
func (c *Client) DeleteRelease(ctx context.Context, slug string, id int64) error {
	return c.Send(ctx, http.MethodDelete, fmt.Sprintf("%s/releases/%d", repoPath(slug), id), nil, nil)
}

// DeleteAsset deletes a release asset. The interface asks first.
func (c *Client) DeleteAsset(ctx context.Context, slug string, id int64) error {
	return c.Send(ctx, http.MethodDelete, fmt.Sprintf("%s/releases/assets/%d", repoPath(slug), id), nil, nil)
}

// UploadAsset streams a local file to a release without reading it into memory.
func (c *Client) UploadAsset(ctx context.Context, slug string, release int64, path string) (Asset, error) {
	f, err := os.Open(path)
	if err != nil {
		return Asset{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Asset{}, err
	}
	name := info.Name()
	upload := strings.Replace(c.Base, "api.", "uploads.", 1)
	target := fmt.Sprintf("%s/%s/releases/%d/assets?name=%s", strings.TrimSuffix(upload, "/"), repoPath(slug), release, url.QueryEscape(name))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, f)
	if err != nil {
		return Asset{}, err
	}
	req.ContentLength = info.Size()
	token, err := c.Tokens.Token(ctx)
	if err != nil {
		return Asset{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Accept", "application/vnd.github+json")
	client := &http.Client{} // no overall timeout: uploads may be large
	resp, err := client.Do(req)
	if err != nil {
		return Asset{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusCreated {
		return Asset{}, apiError(resp.StatusCode, body)
	}
	var a Asset
	err = jsonUnmarshal(body, &a)
	return a, err
}

// Download streams an API resource (job logs, artifact archives, release
// assets) to w. GitHub redirects these to storage; the token is not sent
// past the redirect.
func (c *Client) Download(ctx context.Context, path, accept string, w io.Writer, progress func(done, total int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url(path), nil)
	if err != nil {
		return err
	}
	token, err := c.Tokens.Token(ctx)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if accept == "" {
		accept = "application/vnd.github+json"
	}
	req.Header.Set("Accept", accept)
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &OfflineError{Err: err}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		c.Tokens.Forget()
		return ErrUnauthorized
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return fmt.Errorf("this file is no longer available on GitHub")
	case resp.StatusCode >= 300:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return apiError(resp.StatusCode, body)
	}
	var done int64
	buf := make([]byte, 64<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
			done += int64(n)
			if progress != nil {
				progress(done, resp.ContentLength)
			}
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			return rerr
		}
	}
}

// JobLogPath is the API path of a job's plain-text log.
func JobLogPath(slug string, job int64) string {
	return fmt.Sprintf("%s/actions/jobs/%d/logs", repoPath(slug), job)
}

// ArtifactPath is the API path of an artifact's zip archive.
func ArtifactPath(slug string, id int64) string {
	return fmt.Sprintf("%s/actions/artifacts/%d/zip", repoPath(slug), id)
}

// AssetPath is the API path of a release asset's bytes.
func AssetPath(slug string, id int64) string {
	return fmt.Sprintf("%s/releases/assets/%d", repoPath(slug), id)
}

// Notifications lists unread inbox threads (all with all set).
func (c *Client) Notifications(ctx context.Context, all bool) ([]Notification, error) {
	n, _, err := Pages[Notification](ctx, c, "notifications?per_page=50&all="+strconv.FormatBool(all), 2)
	return n, err
}

// MarkRead marks one notification thread read.
func (c *Client) MarkRead(ctx context.Context, id string) error {
	return c.Send(ctx, http.MethodPatch, "notifications/threads/"+esc(id), nil, nil)
}

// Since formats a time as a short relative phrase: 4m, 3h, 2d, 5w, 2y.
func Since(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d.Hours())) + "h"
	case d < 14*24*time.Hour:
		return strconv.Itoa(int(d.Hours()/24)) + "d"
	case d < 365*24*time.Hour:
		return strconv.Itoa(int(d.Hours()/24/7)) + "w"
	}
	return strconv.Itoa(int(d.Hours()/24/365)) + "y"
}
