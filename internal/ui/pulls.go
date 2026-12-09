package ui

import (
	"context"
	"fmt"
	"image"
	"strings"

	"gioui.org/layout"

	"github.com/aethctl/tendril/internal/diff"
	"github.com/aethctl/tendril/internal/gh"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

const (
	pullsRepo = iota
	pullsMine
	pullsReview
	pullsClosed
)

// pullsPage lists pull requests and opens one as a workspace.
type pullsPage struct {
	filter   kit.Filters
	search   kit.Search
	typedAt  timeT
	list     scroller
	clicks   map[string]*kit.Click
	results  []gh.PullSummary
	queryFor string
	loading  bool
	create   kit.Plaque

	// the open pull request
	slug       string
	number     int
	detail     *gh.PullDetail
	detailErr  string
	files      diffView
	filesFor   string
	tabs       kit.Tabs
	body       scroller
	notes      []markdownView
	notesFor   string
	comment    kit.TextField
	send       kit.Plaque
	approve    kit.Plaque
	changes    kit.Plaque
	method     kit.Segmented
	merge      kit.Plaque
	draft      kit.Plaque
	closeIt    kit.Plaque
	edit       kit.Plaque
	browse     kit.IconPlaque
	pluginMenu kit.Plaque
	checkClick map[int]*kit.Click
}

func (p *pullsPage) ensure(a *App) {
	if p.queryFor == "" {
		p.load(a)
	}
}

func (p *pullsPage) scopeChanged(a *App) {
	p.queryFor = ""
	if a.page == pagePulls {
		p.load(a)
	}
}

func (p *pullsPage) query(a *App) string {
	scope := a.scopeSlug()
	q := "archived:false sort:updated-desc "
	switch p.filter.Selected {
	case pullsRepo:
		if scope == "" {
			q += "is:open author:@me "
		} else {
			q += "is:open repo:" + scope + " "
		}
	case pullsMine:
		q += "is:open author:@me "
	case pullsReview:
		q += "is:open review-requested:@me "
	case pullsClosed:
		if scope != "" {
			q += "is:closed repo:" + scope + " "
		} else {
			q += "is:closed author:@me "
		}
	}
	return q + strings.TrimSpace(p.search.Text())
}

func (p *pullsPage) load(a *App) {
	if !a.session.signedIn() {
		return
	}
	q := p.query(a)
	p.queryFor = q
	p.loading = true
	a.task("pulls", func(ctx context.Context) (func(), error) {
		res, err := a.gh.SearchPulls(ctx, q, 50)
		return func() {
			if p.queryFor != q {
				return
			}
			p.loading = false
			if err == nil {
				p.results = res
			}
		}, err
	})
}

// openPull opens a pull request's workspace.
func (p *pullsPage) openPull(a *App, slug string, number int) {
	if a.scopeSlug() != slug {
		a.setScope(slug)
	}
	p.slug, p.number = slug, number
	p.detail, p.detailErr = nil, ""
	p.tabs.Selected = 0
	a.goTo(pagePulls)
	p.loadDetail(a)
}

func (p *pullsPage) loadDetail(a *App) {
	slug, number := p.slug, p.number
	a.task("pull-detail", func(ctx context.Context) (func(), error) {
		d, err := a.gh.PullDetail(ctx, slug, number)
		return func() {
			if p.slug != slug || p.number != number {
				return
			}
			if err != nil {
				p.detailErr = sentence(err.Error())
				return
			}
			p.detail = &d
		}, nil
	})
}

func (p *pullsPage) layout(gtx C, a *App) D {
	th := a.th
	scope := a.scopeSlug()
	first := "This repository"
	if scope == "" {
		first = "Open"
	}
	p.filter.Labels = []string{first, "Yours", "Review requests", "Closed"}
	p.filter.Counts = nil
	if _, ok := p.filter.Changed(); ok {
		p.load(a)
	}
	if debounced(gtx, &p.search.Editor, &p.typedAt) {
		p.load(a)
	}
	if p.queryFor != p.query(a) && !p.loading {
		p.load(a)
	}
	p.search.Placeholder = "Search, e.g. label:bug"
	listW := min(max(gtx.Dp(400), gtx.Constraints.Max.X*40/100), gtx.Dp(560))
	return layout.Flex{}.Layout(gtx,
		rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(listW, gtx.Constraints.Max.Y))
			return layout.Inset{Left: 20, Right: 13, Top: 8}.Layout(gtx, func(gtx C) D {
				return col(gtx,
					rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							flexed(func(gtx C) D { return p.search.Layout(gtx, th) }),
							hgap(8),
							rigid(func(gtx C) D { return p.createAction(gtx, a) }),
						)
					}),
					vgap(8),
					rigid(func(gtx C) D { return p.filter.Layout(gtx, th) }),
					vgap(8),
					flexed(func(gtx C) D { return p.pullList(gtx, a) }),
				)
			})
		}),
		rigid(func(gtx C) D {
			vline(gtx, 0, 0, gtx.Constraints.Max.Y, th.R.Vein)
			return D{Size: image.Pt(gtx.Dp(1), gtx.Constraints.Max.Y)}
		}),
		flexed(func(gtx C) D { return p.workspace(gtx, a) }),
	)
}

func (p *pullsPage) pullList(gtx C, a *App) D {
	th := a.th
	if len(p.results) == 0 {
		if p.loading {
			sk := kit.Skeleton{Active: true, Rows: 6}
			return sk.Layout(gtx, th)
		}
		return emptyNote(gtx, th, "No pull request matches.")
	}
	reviewSet := map[string]bool{}
	for _, r := range a.home.reviews {
		reviewSet[fmt.Sprint(r.Repo, r.Number)] = true
	}
	return p.list.layout(gtx, th, len(p.results), func(gtx C, i int) D {
		pr := p.results[i]
		click := clickIn(&p.clicks, fmt.Sprint(pr.Repo, pr.Number))
		if click.Clicked(gtx) {
			p.openPull(a, pr.Repo, pr.Number)
		}
		return listRow(gtx, th, click, pr.Repo == p.slug && pr.Number == p.number, func(gtx C) D {
			return pullRow(gtx, a, pr, reviewSet[fmt.Sprint(pr.Repo, pr.Number)])
		})
	})
}

// createAction opens a pull request from the checked-out branch.
func (p *pullsPage) createAction(gtx C, a *App) D {
	th := a.th
	r := a.repo
	if r == nil || r.slug == "" || r.status.Head == "" {
		return D{}
	}
	p.create.Kind, p.create.Label, p.create.Small = kit.PlaqueLine, "New", true
	if p.create.Clicked(gtx) {
		p.newPull(a)
	}
	return p.create.Layout(gtx, th)
}

func (p *pullsPage) newPull(a *App) {
	r := a.repo
	head := r.status.Head
	base := defaultBranch(r)
	subject := ""
	for _, b := range r.branches {
		if !b.Remote && b.Name == head {
			subject = b.Subject
		}
	}
	slug := r.slug
	intro := fmt.Sprintf("From %s into %s on %s.", head, base, slug)
	if r.status.Upstream == "" {
		intro += " This branch is not published yet; push it from Changes first."
	}
	f := newForm("New pull request", intro, "Open pull request", func(v []string, flags []bool) {
		n := gh.NewPull{Base: v[0], Head: head, Title: v[1], Body: v[2], Draft: flags[3]}
		a.task("create-pull", func(ctx context.Context) (func(), error) {
			pr, err := a.gh.CreatePull(ctx, slug, n)
			if err != nil {
				return nil, err
			}
			return func() {
				a.notify(fmt.Sprintf("Opened #%d", pr.Number), "", nil)
				p.openPull(a, slug, pr.Number)
				p.load(a)
			}, nil
		})
	})
	f.text("Into", base, "", true, nil)
	f.text("Title", subject, "", true, nil)
	f.long("Description", "", "What this changes and why")
	f.flag("Open as a draft", false)
	a.openModal(f)
}

// blocker is one reason a pull request cannot merge yet.
type blocker struct {
	tone palette.Tone
	text string
}

func pullBlockers(d *gh.PullDetail) []blocker {
	var out []blocker
	failed, pending := 0, 0
	for _, c := range d.Checks {
		switch toneOf(c.State) {
		case palette.Failed:
			failed++
		case palette.Becoming:
			pending++
		}
	}
	if d.State != "OPEN" {
		return nil
	}
	if d.Mergeable == "CONFLICTING" {
		out = append(out, blocker{palette.Failed, "Conflicts with " + d.BaseRef + ". Merge or rebase the base branch into " + d.HeadRef + " and resolve them."})
	}
	if failed > 0 {
		out = append(out, blocker{palette.Failed, plural(failed, "check failed", "checks failed") + "."})
	}
	if d.ReviewDecision == "CHANGES_REQUESTED" {
		out = append(out, blocker{palette.Attention, "A reviewer asked for changes."})
	}
	if d.ReviewDecision == "REVIEW_REQUIRED" {
		out = append(out, blocker{palette.Attention, "An approving review is required."})
	}
	if d.Draft {
		out = append(out, blocker{palette.Paused, "This is a draft. Mark it ready for review to merge."})
	}
	if d.MergeState == "BEHIND" {
		out = append(out, blocker{palette.Attention, "The branch is behind " + d.BaseRef + "."})
	}
	if pending > 0 {
		out = append(out, blocker{palette.Becoming, plural(pending, "check is", "checks are") + " still running."})
	}
	if d.MergeState == "BLOCKED" && len(out) == 0 {
		out = append(out, blocker{palette.Attention, "Branch protection blocks merging."})
	}
	return out
}

func (p *pullsPage) workspace(gtx C, a *App) D {
	th := a.th
	if p.slug == "" {
		return layout.Center.Layout(gtx, func(gtx C) D { return emptyNote(gtx, th, "Choose a pull request.") })
	}
	if p.detailErr != "" {
		return layout.Center.Layout(gtx, func(gtx C) D { return emptyNote(gtx, th, p.detailErr) })
	}
	d := p.detail
	if d == nil {
		return a.layoutWaiting(gtx, fmt.Sprintf("Reading #%d", p.number))
	}
	p.tabs.Labels = []string{"Conversation", fmt.Sprintf("Files %s", pad2(d.ChangedFiles)), fmt.Sprintf("Checks %s", pad2(len(d.Checks)))}
	return layout.Inset{Left: 28, Right: 18, Top: 13}.Layout(gtx, func(gtx C) D {
		return col(gtx,
			rigid(func(gtx C) D { return p.head(gtx, a, d) }),
			vgap(13),
			rigid(func(gtx C) D { return p.mergeBox(gtx, a, d) }),
			rigid(func(gtx C) D { return a.pullPluginButton(gtx, p, d) }),
			rigid(func(gtx C) D { return p.tabs.Layout(gtx, th) }),
			vgap(8),
			flexed(func(gtx C) D {
				switch p.tabs.Selected {
				case 1:
					return p.filesTab(gtx, a, d)
				case 2:
					return p.checksTab(gtx, a, d)
				}
				return p.conversation(gtx, a, d)
			}),
		)
	})
}

func (p *pullsPage) head(gtx C, a *App, d *gh.PullDetail) D {
	th := a.th
	p.browse.Kind, p.browse.Small, p.browse.Icon, p.browse.Description = kit.PlaqueQuiet, true, icon(iOpen), "Open on GitHub"
	if p.browse.Clicked(gtx) {
		openURL(a, fmt.Sprintf("https://github.com/%s/pull/%d", d.Repo, d.Number))
	}
	p.edit.Kind, p.edit.Small, p.edit.Label = kit.PlaqueQuiet, true, "Edit"
	if p.edit.Clicked(gtx) && d.CanUpdate {
		slug, number := d.Repo, d.Number
		f := newForm(fmt.Sprintf("Edit #%d", number), "", "Save", func(v []string, _ []bool) {
			a.task("edit-pull", func(ctx context.Context) (func(), error) {
				_, err := a.gh.EditPull(ctx, slug, number, map[string]any{"title": v[0], "body": v[1]})
				if err != nil {
					return nil, err
				}
				return func() { a.notify("Pull request updated", "", nil); p.loadDetail(a) }, nil
			})
		})
		f.text("Title", d.Title, "", true, nil)
		f.long("Description", d.Body, "")
		a.openModal(f)
	}
	tone, word := pullClaim(gh.PullSummary{State: d.State, Draft: d.Draft, Mergeable: d.Mergeable, ReviewDecision: d.ReviewDecision})
	return col(gtx,
		rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Start}.Layout(gtx,
				flexed(func(gtx C) D { return para(gtx, th, th.T.Section, th.R.Fg, 2, d.Title) }),
				hgap(8),
				rigid(func(gtx C) D {
					if !d.CanUpdate {
						return D{}
					}
					return layout.Flex{}.Layout(gtx,
						rigid(func(gtx C) D { return p.edit.Layout(gtx, th) }),
						rigid(func(gtx C) D {
							if d.State != "OPEN" {
								return D{}
							}
							return p.draft.Layout(gtx, th)
						}),
						rigid(func(gtx C) D {
							if d.State != "OPEN" {
								return D{}
							}
							return p.closeIt.Layout(gtx, th)
						}),
					)
				}),
				rigid(func(gtx C) D { return p.browse.Layout(gtx, th) }),
			)
		}),
		vgap(6),
		rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(claimW(th, tone, word)),
				hgap(13),
				rigid(func(gtx C) D { return a.avatar(gtx, d.AuthorAvatar, d.Author, 18) }),
				hgap(6),
				rigid(func(gtx C) D {
					return txt(gtx, th, th.T.Detail, th.R.Fg2, fmt.Sprintf("%s wants to merge into", d.Author))
				}),
				hgap(6),
				rigid(func(gtx C) D { return txt(gtx, th, monoStyle(th, 11, 16), th.R.Fg, d.BaseRef) }),
				hgap(6),
				rigid(func(gtx C) D { return txt(gtx, th, th.T.Detail, th.R.Fg2, "from") }),
				hgap(6),
				rigid(func(gtx C) D { return txt(gtx, th, monoStyle(th, 11, 16), th.R.Fg, d.HeadRef) }),
			)
		}),
		vgap(13),
		rigid(func(gtx C) D {
			return specStrip(gtx, th, []spec{
				{Label: "Number", Value: fmt.Sprintf("#%d", d.Number)},
				{Label: "Commits", Value: pad2(d.CommitCount)},
				{Label: "Files", Value: pad2(d.ChangedFiles)},
				{Label: "Added", Value: thousands(d.Additions)},
				{Label: "Removed", Value: thousands(d.Deletions)},
				{Label: "Opened", Value: gh.Since(d.CreatedAt, gtx.Now) + " ago"},
			})
		}),
	)
}

// mergeBox puts blockers first, then the merge controls.
func (p *pullsPage) mergeBox(gtx C, a *App, d *gh.PullDetail) D {
	th := a.th
	if d.State != "OPEN" {
		return D{}
	}
	blockers := pullBlockers(d)
	var methods []string
	var keys []string
	if d.AllowSquash {
		methods, keys = append(methods, "Squash"), append(keys, "squash")
	}
	if d.AllowMerge {
		methods, keys = append(methods, "Merge commit"), append(keys, "merge")
	}
	if d.AllowRebase {
		methods, keys = append(methods, "Rebase"), append(keys, "rebase")
	}
	p.method.Labels = methods
	if p.method.Selected >= len(methods) {
		p.method.Selected = 0
	}
	hard := false
	for _, b := range blockers {
		if b.tone == palette.Failed || b.tone == palette.Paused {
			hard = true
		}
	}
	canMerge := d.CanUpdate && len(methods) > 0 && d.Mergeable != "CONFLICTING" && !d.Draft
	p.merge.Kind, p.merge.Label = kit.PlaqueGold, "Merge"
	if hard || len(blockers) > 0 {
		p.merge.Kind = kit.PlaqueLine
	}
	if p.merge.Clicked(gtx) && canMerge {
		method := keys[p.method.Selected]
		slug, number, sha := d.Repo, d.Number, d.HeadOid
		body := fmt.Sprintf("%s #%d into %s by %s. Merging cannot be undone from Tendril.", d.Title, number, d.BaseRef, strings.ToLower(methods[p.method.Selected]))
		if len(blockers) > 0 {
			body += " " + blockers[0].text
		}
		a.ask(fmt.Sprintf("Merge #%d?", number), body, "Merge pull request", len(blockers) > 0, "", func() {
			a.task("merge", func(ctx context.Context) (func(), error) {
				// the head commit is pinned, so a push since this was read stops the merge
				if err := a.gh.Merge(ctx, slug, number, method, sha, ""); err != nil {
					return nil, err
				}
				return func() {
					a.notify(fmt.Sprintf("Merged #%d", number), "", nil)
					p.loadDetail(a)
					p.load(a)
				}, nil
			})
		})
	}
	p.draft.Kind, p.draft.Small = kit.PlaqueQuiet, true
	p.draft.Label = "Convert to draft"
	if d.Draft {
		p.draft.Label, p.draft.Kind = "Ready for review", kit.PlaqueLine
	}
	if p.draft.Clicked(gtx) && d.CanUpdate {
		id, to := d.ID, !d.Draft
		a.task("draft", func(ctx context.Context) (func(), error) {
			if err := a.gh.SetDraft(ctx, id, to); err != nil {
				return nil, err
			}
			return func() { p.loadDetail(a) }, nil
		})
	}
	p.closeIt.Kind, p.closeIt.Small, p.closeIt.Label = kit.PlaqueQuiet, true, "Close"
	if p.closeIt.Clicked(gtx) && d.CanUpdate {
		slug, number := d.Repo, d.Number
		a.ask(fmt.Sprintf("Close #%d without merging?", number), "It can be reopened later. The branch is kept.", "Close pull request", true, "", func() {
			a.task("close-pull", func(ctx context.Context) (func(), error) {
				_, err := a.gh.EditPull(ctx, slug, number, map[string]any{"state": "closed"})
				if err != nil {
					return nil, err
				}
				return func() { a.notify(fmt.Sprintf("Closed #%d", number), "", nil); p.loadDetail(a); p.load(a) }, nil
			})
		})
	}
	tone := palette.Alive
	if len(blockers) > 0 {
		tone = blockers[0].tone
	}
	return layout.Inset{Bottom: 13}.Layout(gtx, func(gtx C) D {
		return kit.TonedSlabContent(gtx, th, tone, func(gtx C) D {
			children := []layout.FlexChild{}
			if len(blockers) == 0 {
				children = append(children, rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						rigid(claimW(th, palette.Alive, "Ready")),
						hgap(8),
						rigid(func(gtx C) D {
							return txt(gtx, th, th.T.Detail, th.R.Fg, "Every check passed and nothing blocks merging.")
						}),
					)
				}))
			}
			for _, b := range blockers {
				b := b
				children = append(children, rigid(func(gtx C) D {
					return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							rigid(func(gtx C) D { return kit.Flake(gtx, th, b.tone, 1, 9) }),
							hgap(8),
							flexed(func(gtx C) D { return para(gtx, th, th.T.Detail, th.R.Fg, 2, b.text) }),
						)
					})
				}))
			}
			if d.CanUpdate {
				children = append(children, vgap(8), rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						rigid(func(gtx C) D {
							if len(methods) < 2 {
								return D{}
							}
							return p.method.Layout(gtx, th)
						}),
						flexed(func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
						rigid(func(gtx C) D {
							if !canMerge {
								gtx = gtx.Disabled()
							}
							return p.merge.Layout(gtx, th)
						}),
					)
				}))
			}
			return col(gtx, children...)
		})
	})
}

// conversation is the description, then every comment, review and commit.
func (p *pullsPage) conversation(gtx C, a *App, d *gh.PullDetail) D {
	th := a.th
	items := append([]gh.TimelineItem{{Kind: "comment", Author: d.Author, Body: d.Body, At: d.CreatedAt}}, d.Timeline...)
	key := fmt.Sprint(d.Repo, d.Number, d.UpdatedAt, len(items))
	if p.notesFor != key {
		p.notesFor = key
		p.notes = make([]markdownView, len(items))
		for i, it := range items {
			body := it.Body
			if i == 0 && strings.TrimSpace(body) == "" {
				body = "No description."
			}
			p.notes[i].set(body)
		}
	}
	self := strings.EqualFold(d.Author, a.session.login)
	p.send.Kind, p.send.Label, p.send.Small = kit.PlaqueLine, "Comment", true
	p.approve.Kind, p.approve.Label, p.approve.Small = kit.PlaqueQuiet, "Approve", true
	p.changes.Kind, p.changes.Label, p.changes.Small = kit.PlaqueQuiet, "Request changes", true
	p.comment.SingleLine = false
	p.comment.Placeholder = "Leave a comment"
	text := strings.TrimSpace(p.comment.Text())
	submit := func(kind string) {
		slug, number := d.Repo, d.Number
		body := text
		a.task("pull-comment", func(ctx context.Context) (func(), error) {
			var err error
			if kind == "" {
				_, err = a.gh.AddComment(ctx, slug, number, body)
			} else {
				err = a.gh.SubmitReview(ctx, slug, number, kind, body)
			}
			if err != nil {
				return nil, err
			}
			return func() { p.comment.SetText(""); p.loadDetail(a) }, nil
		})
	}
	if p.send.Clicked(gtx) && text != "" {
		submit("")
	}
	if p.approve.Clicked(gtx) && !self {
		submit("APPROVE")
	}
	if p.changes.Clicked(gtx) && !self && text != "" {
		submit("REQUEST_CHANGES")
	}
	return col(gtx,
		flexed(func(gtx C) D {
			return p.body.layout(gtx, th, len(items), func(gtx C, i int) D {
				return layout.Inset{Right: 13, Bottom: 13}.Layout(gtx, func(gtx C) D { return p.timelineItem(gtx, a, items[i], i) })
			})
		}),
		rigid(func(gtx C) D {
			if d.State != "OPEN" && !d.CanUpdate {
				return D{}
			}
			return layout.Inset{Top: 8, Bottom: 13, Right: 13}.Layout(gtx, func(gtx C) D {
				return col(gtx,
					rigid(func(gtx C) D {
						gtx.Constraints.Min.Y = gtx.Dp(64)
						gtx.Constraints.Max.Y = gtx.Dp(160)
						return p.comment.Layout(gtx, th)
					}),
					vgap(8),
					rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							flexed(func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
							rigid(func(gtx C) D {
								if self || d.State != "OPEN" {
									return D{}
								}
								return layout.Flex{}.Layout(gtx,
									rigid(func(gtx C) D { return p.changes.Layout(gtx, th) }),
									rigid(func(gtx C) D { return p.approve.Layout(gtx, th) }),
									hgap(8),
								)
							}),
							rigid(func(gtx C) D {
								if text == "" {
									gtx = gtx.Disabled()
								}
								return p.send.Layout(gtx, th)
							}),
						)
					}),
				)
			})
		}),
	)
}

func (p *pullsPage) timelineItem(gtx C, a *App, it gh.TimelineItem, i int) D {
	th := a.th
	head := func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			rigid(func(gtx C) D { return txt(gtx, th, semibold(th.T.Label), th.R.Fg, it.Author) }),
			hgap(8),
			rigid(func(gtx C) D {
				switch it.Kind {
				case "review":
					tone, word := palette.Idle, "Reviewed"
					switch it.State {
					case "APPROVED":
						tone, word = palette.Alive, "Approved"
					case "CHANGES_REQUESTED":
						tone, word = palette.Attention, "Asked for changes"
					case "COMMENTED":
						word = "Commented"
					}
					return claimW(th, tone, word)(gtx)
				case "commit":
					return txt(gtx, th, th.T.Caption, th.R.Fg3, "pushed a commit")
				case "event":
					return txt(gtx, th, th.T.Caption, th.R.Fg3, it.State)
				}
				return D{}
			}),
			flexed(func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
			rigid(func(gtx C) D { return txt(gtx, th, monoStyle(th, 10, 15), th.R.Fg3, gh.Since(it.At, gtx.Now)) }),
		)
	}
	if it.Kind == "commit" || it.Kind == "event" {
		return layout.Inset{Left: 13}.Layout(gtx, func(gtx C) D {
			return col(gtx, rigid(head), rigid(func(gtx C) D {
				if it.Body == "" {
					return D{}
				}
				return txt(gtx, th, th.T.Detail, th.R.Fg2, firstLine(it.Body))
			}))
		})
	}
	md := &p.notes[i]
	d, c := lift(gtx, func(gtx C) D {
		return layout.UniformInset(13).Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			children := []layout.FlexChild{rigid(head), vgap(8)}
			for b := 0; b < md.count(); b++ {
				b := b
				children = append(children, rigid(func(gtx C) D { return md.block(gtx, a, b) }))
			}
			return col(gtx, children...)
		})
	})
	if it.Body == "" && it.Kind == "review" {
		d, c = lift(gtx, func(gtx C) D { return layout.UniformInset(13).Layout(gtx, head) })
	}
	r := image.Rectangle{Max: image.Pt(gtx.Constraints.Max.X, d.Size.Y)}
	fillCut(gtx, th, r, th.Cut.Small, th.R.Stone1)
	strokeCut(gtx, th, r, th.Cut.Small, th.R.Line())
	c.Add(gtx.Ops)
	return D{Size: r.Size()}
}

func (p *pullsPage) filesTab(gtx C, a *App, d *gh.PullDetail) D {
	key := fmt.Sprint(d.Repo, d.Number, d.HeadOid)
	if p.filesFor != key {
		p.filesFor = key
		p.files.setFiles(nil)
		slug, number := d.Repo, d.Number
		a.task("pull-files", func(ctx context.Context) (func(), error) {
			list, err := a.gh.PullFiles(ctx, slug, number)
			if err != nil {
				return nil, err
			}
			files := make([]diff.File, 0, len(list))
			for _, f := range list {
				df := diff.ParsePatch(f.Filename, f.Patch)
				df.OldPath = f.Filename
				if f.PreviousFilename != "" {
					df.OldPath = f.PreviousFilename
				}
				df.Added, df.Deleted = f.Additions, f.Deletions
				switch f.Status {
				case "added":
					df.Status = 'A'
				case "removed":
					df.Status = 'D'
				case "renamed":
					df.Status = 'R'
				default:
					df.Status = 'M'
				}
				if f.Patch == "" && f.Additions+f.Deletions > 0 {
					df.Binary = true // GitHub leaves out the patch of binary and very large files
				}
				files = append(files, df)
			}
			return func() {
				if p.filesFor == key {
					p.files.setFiles(files)
				}
			}, nil
		})
	}
	return p.files.layout(gtx, a, diffActions{}, "Reading the changed files.")
}

func (p *pullsPage) checksTab(gtx C, a *App, d *gh.PullDetail) D {
	th := a.th
	if len(d.Checks) == 0 {
		return emptyNote(gtx, th, "No checks ran on the latest commit.")
	}
	// failures first, then running, then the rest
	checks := append([]gh.Check{}, d.Checks...)
	rank := func(c gh.Check) int {
		switch toneOf(c.State) {
		case palette.Failed:
			return 0
		case palette.Becoming:
			return 1
		}
		return 2
	}
	for i := 1; i < len(checks); i++ {
		for j := i; j > 0 && rank(checks[j]) < rank(checks[j-1]); j-- {
			checks[j], checks[j-1] = checks[j-1], checks[j]
		}
	}
	return p.body.layout(gtx, th, len(checks), func(gtx C, i int) D {
		c := checks[i]
		if p.checkClick == nil {
			p.checkClick = map[int]*kit.Click{}
		}
		cl, ok := p.checkClick[i]
		if !ok {
			cl = &kit.Click{}
			p.checkClick[i] = cl
		}
		if cl.Clicked(gtx) {
			if c.RunID != 0 {
				a.actions.openRun(a, d.Repo, c.RunID)
			} else if c.URL != "" {
				openURL(a, c.URL)
			}
		}
		tone := toneOf(c.State)
		return listRow(gtx, th, cl, false, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(func(gtx C) D { return kit.Flake(gtx, th, tone, 1, 10) }),
				hgap(10),
				flexed(func(gtx C) D {
					return col(gtx,
						rigid(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, c.Name) }),
						rigid(func(gtx C) D {
							if c.Summary == "" {
								return D{}
							}
							return txt(gtx, th, th.T.Detail, th.R.Fg2, c.Summary)
						}),
					)
				}),
				rigid(func(gtx C) D {
					if !c.Required {
						return D{}
					}
					return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D { return caps(gtx, th, th.T.MonoSm, th.R.Fg3, 1.0, "Required") })
				}),
				rigid(func(gtx C) D { return txt(gtx, th, th.T.Label, mineral(th, tone), checkWord(c.State)) }),
			)
		})
	})
}
