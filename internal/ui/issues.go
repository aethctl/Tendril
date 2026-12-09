package ui

import (
	"context"
	"fmt"
	"image"
	"sort"
	"strings"
	"time"

	"gioui.org/layout"

	"github.com/aethctl/tendril/internal/gh"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

const (
	issuesOpen = iota
	issuesMine
	issuesAssigned
	issuesClosed
)

// issuesPage searches a repository's issues and opens one.
type issuesPage struct {
	filter   kit.Filters
	search   kit.Search
	typedAt  time.Time
	list     scroller
	clicks   map[string]*kit.Click
	results  []gh.Issue
	queryFor string
	loading  bool
	create   kit.Plaque

	slug      string
	number    int
	issue     *gh.Issue
	comments  []gh.Comment
	notes     []markdownView
	notesFor  string
	body      scroller
	comment   kit.TextField
	send      kit.Plaque
	closeIt   kit.Plaque
	edit      kit.Plaque
	meta      kit.Plaque
	browse    kit.IconPlaque
	labels    []gh.Label
	people    []gh.User
	stones    []gh.Milestone
	fieldsFor string
}

func (p *issuesPage) ensure(a *App) {
	if p.queryFor == "" {
		p.load(a)
	}
}

func (p *issuesPage) scopeChanged(a *App) {
	p.queryFor = ""
	if a.page == pageIssues {
		p.load(a)
	}
}

func (p *issuesPage) query(a *App) string {
	q := "is:issue archived:false sort:updated-desc "
	scope := a.scopeSlug()
	if scope != "" {
		q += "repo:" + scope + " "
	} else {
		q += "involves:@me "
	}
	switch p.filter.Selected {
	case issuesOpen:
		q += "is:open "
	case issuesMine:
		q += "is:open author:@me "
	case issuesAssigned:
		q += "is:open assignee:@me "
	case issuesClosed:
		q += "is:closed "
	}
	return q + strings.TrimSpace(p.search.Text())
}

func (p *issuesPage) load(a *App) {
	if !a.session.signedIn() {
		return
	}
	q := p.query(a)
	p.queryFor, p.loading = q, true
	a.task("issues", func(ctx context.Context) (func(), error) {
		res, err := a.gh.Search(ctx, q, 50)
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

// openIssue opens one issue, from anywhere.
func (p *issuesPage) openIssue(a *App, slug string, number int) {
	if a.scopeSlug() != slug {
		a.setScope(slug)
	}
	p.slug, p.number = slug, number
	p.issue, p.comments = nil, nil
	a.goTo(pageIssues)
	p.loadIssue(a)
}

func (p *issuesPage) loadIssue(a *App) {
	slug, number := p.slug, p.number
	a.task("issue", func(ctx context.Context) (func(), error) {
		is, err := a.gh.Issue(ctx, slug, number)
		if err != nil {
			return nil, err
		}
		comments, err := a.gh.Comments(ctx, slug, number)
		if err != nil {
			return nil, err
		}
		return func() {
			if p.slug == slug && p.number == number {
				p.issue, p.comments = &is, comments
			}
		}, nil
	})
}

// loadFields reads the repository's labels, assignable people and
// milestones once, for the editors.
func (p *issuesPage) loadFields(a *App, slug string) {
	if p.fieldsFor == slug {
		return
	}
	p.fieldsFor = slug
	a.task("issue-fields", func(ctx context.Context) (func(), error) {
		labels, _ := a.gh.Labels(ctx, slug)
		people, _ := a.gh.Assignees(ctx, slug)
		stones, _ := a.gh.Milestones(ctx, slug)
		return func() { p.labels, p.people, p.stones = labels, people, stones }, nil
	})
}

func (p *issuesPage) layout(gtx C, a *App) D {
	th := a.th
	p.filter.Labels = []string{"Open", "Yours", "Assigned to you", "Closed"}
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
	listW := min(max(gtx.Dp(380), gtx.Constraints.Max.X*38/100), gtx.Dp(540))
	return layout.Flex{}.Layout(gtx,
		rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(listW, gtx.Constraints.Max.Y))
			return layout.Inset{Left: 20, Right: 13, Top: 8}.Layout(gtx, func(gtx C) D {
				return col(gtx,
					rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							flexed(func(gtx C) D { return p.search.Layout(gtx, th) }),
							hgap(8),
							rigid(func(gtx C) D {
								if a.scopeSlug() == "" {
									return D{}
								}
								p.create.Kind, p.create.Label, p.create.Small = kit.PlaqueLine, "New", true
								if p.create.Clicked(gtx) {
									p.newIssue(a)
								}
								return p.create.Layout(gtx, th)
							}),
						)
					}),
					vgap(8),
					rigid(func(gtx C) D { return p.filter.Layout(gtx, th) }),
					vgap(8),
					flexed(func(gtx C) D { return p.issueList(gtx, a) }),
				)
			})
		}),
		rigid(func(gtx C) D {
			vline(gtx, 0, 0, gtx.Constraints.Max.Y, th.R.Vein)
			return D{Size: image.Pt(gtx.Dp(1), gtx.Constraints.Max.Y)}
		}),
		flexed(func(gtx C) D { return p.detail(gtx, a) }),
	)
}

func (p *issuesPage) issueList(gtx C, a *App) D {
	th := a.th
	if len(p.results) == 0 {
		if p.loading {
			sk := kit.Skeleton{Active: true, Rows: 6}
			return sk.Layout(gtx, th)
		}
		return emptyNote(gtx, th, "No issue matches.")
	}
	return p.list.layout(gtx, th, len(p.results), func(gtx C, i int) D {
		is := p.results[i]
		slug := is.Repo()
		click := clickIn(&p.clicks, fmt.Sprint(slug, is.Number))
		if click.Clicked(gtx) {
			p.openIssue(a, slug, is.Number)
		}
		return listRow(gtx, th, click, slug == p.slug && is.Number == p.number, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(func(gtx C) D {
					return fixedWidth(gtx, gtx.Dp(48), func(gtx C) D { return txt(gtx, th, monoStyle(th, 10, 15), th.R.Fg3, fmt.Sprintf("#%d", is.Number)) })
				}),
				flexed(func(gtx C) D {
					return col(gtx,
						rigid(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, is.Title) }),
						rigid(func(gtx C) D {
							meta := fmt.Sprintf("%s · %s · %d comments", is.User.Login, gh.Since(is.UpdatedAt, gtx.Now), is.Comments)
							if a.scopeSlug() == "" {
								meta = slug + " · " + meta
							}
							return txt(gtx, th, th.T.Caption, th.R.Fg2, meta)
						}),
					)
				}),
				rigid(func(gtx C) D { return labelChips(gtx, a, is.Labels, 2) }),
			)
		})
	})
}

func issueClaim(is *gh.Issue) (palette.Tone, string) {
	if is.State == "closed" {
		if is.StateReason == "not_planned" {
			return palette.Paused, "Not planned"
		}
		return palette.Alive, "Closed"
	}
	return palette.Becoming, "Open"
}

func (p *issuesPage) detail(gtx C, a *App) D {
	th := a.th
	if p.slug == "" {
		return layout.Center.Layout(gtx, func(gtx C) D { return emptyNote(gtx, th, "Choose an issue.") })
	}
	is := p.issue
	if is == nil {
		return a.layoutWaiting(gtx, fmt.Sprintf("Reading #%d", p.number))
	}
	p.loadFields(a, p.slug)
	key := fmt.Sprint(p.slug, is.Number, is.UpdatedAt, len(p.comments))
	if p.notesFor != key {
		p.notesFor = key
		p.notes = make([]markdownView, len(p.comments)+1)
		body := is.Body
		if strings.TrimSpace(body) == "" {
			body = "No description."
		}
		p.notes[0].set(body)
		for i, c := range p.comments {
			p.notes[i+1].set(c.Body)
		}
	}
	p.actions(gtx, a, is)
	tone, word := issueClaim(is)
	return layout.Inset{Left: 28, Right: 18, Top: 13}.Layout(gtx, func(gtx C) D {
		return col(gtx,
			rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Start}.Layout(gtx,
					flexed(func(gtx C) D { return para(gtx, th, th.T.Section, th.R.Fg, 2, is.Title) }),
					hgap(8),
					rigid(func(gtx C) D {
						return layout.Flex{}.Layout(gtx,
							rigid(func(gtx C) D { return p.edit.Layout(gtx, th) }),
							rigid(func(gtx C) D { return p.meta.Layout(gtx, th) }),
							rigid(func(gtx C) D { return p.closeIt.Layout(gtx, th) }),
							rigid(func(gtx C) D { return p.browse.Layout(gtx, th) }),
						)
					}),
				)
			}),
			vgap(6),
			rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					rigid(claimW(th, tone, word)),
					hgap(13),
					rigid(func(gtx C) D {
						return txt(gtx, th, th.T.Detail, th.R.Fg2, fmt.Sprintf("#%d opened by %s %s ago", is.Number, is.User.Login, gh.Since(is.CreatedAt, gtx.Now)))
					}),
				)
			}),
			vgap(13),
			rigid(func(gtx C) D { return p.facts(gtx, a, is) }),
			vgap(13),
			flexed(func(gtx C) D {
				n := len(p.comments) + 1
				return p.body.layout(gtx, th, n, func(gtx C, i int) D {
					author, at := is.User.Login, is.CreatedAt
					if i > 0 {
						author, at = p.comments[i-1].User.Login, p.comments[i-1].CreatedAt
					}
					return layout.Inset{Right: 13, Bottom: 13}.Layout(gtx, func(gtx C) D {
						return noteCard(gtx, a, author, at, &p.notes[i], nil)
					})
				})
			}),
			rigid(func(gtx C) D { return p.composer(gtx, a, is) }),
		)
	})
}

// facts are the labels, people and milestone.
func (p *issuesPage) facts(gtx C, a *App, is *gh.Issue) D {
	th := a.th
	var who []string
	for _, u := range is.Assignees {
		who = append(who, u.Login)
	}
	assignees := strings.Join(who, ", ")
	if assignees == "" {
		assignees = "nobody"
	}
	milestone := "none"
	if is.Milestone != nil {
		milestone = is.Milestone.Title
	}
	return col(gtx,
		rigid(func(gtx C) D {
			return specStrip(gtx, th, []spec{
				{Label: "Assigned", Value: assignees},
				{Label: "Milestone", Value: milestone},
				{Label: "Comments", Value: pad2(is.Comments)},
			})
		}),
		rigid(func(gtx C) D {
			if len(is.Labels) == 0 {
				return D{}
			}
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D { return labelChips(gtx, a, is.Labels, 10) })
		}),
	)
}

func (p *issuesPage) actions(gtx C, a *App, is *gh.Issue) {
	slug, number := p.slug, is.Number
	p.edit.Kind, p.edit.Small, p.edit.Label = kit.PlaqueQuiet, true, "Edit"
	p.meta.Kind, p.meta.Small, p.meta.Label = kit.PlaqueQuiet, true, "Labels and people"
	p.closeIt.Kind, p.closeIt.Small = kit.PlaqueQuiet, true
	p.closeIt.Label = "Close"
	if is.State == "closed" {
		p.closeIt.Label = "Reopen"
	}
	p.browse.Kind, p.browse.Small, p.browse.Icon, p.browse.Description = kit.PlaqueQuiet, true, icon(iOpen), "Open on GitHub"
	if p.browse.Clicked(gtx) {
		openURL(a, is.HTMLURL)
	}
	setState := func(state string, undo bool) {
		a.task("issue-state", func(ctx context.Context) (func(), error) {
			s := state
			if _, err := a.gh.EditIssue(ctx, slug, number, gh.IssueFields{State: &s}); err != nil {
				return nil, err
			}
			return func() {
				p.loadIssue(a)
				p.load(a)
				if undo {
					back := "open"
					if state == "open" {
						back = "closed"
					}
					a.notify(fmt.Sprintf("%s #%d", sentence(map[string]string{"closed": "closed", "open": "reopened"}[state]), number), "Undo", func() {
						a.task("issue-state-undo", func(ctx context.Context) (func(), error) {
							b := back
							if _, err := a.gh.EditIssue(ctx, slug, number, gh.IssueFields{State: &b}); err != nil {
								return nil, err
							}
							return func() { p.loadIssue(a); p.load(a) }, nil
						})
					})
				}
			}, nil
		})
	}
	if p.closeIt.Clicked(gtx) {
		if is.State == "closed" {
			setState("open", true)
		} else {
			setState("closed", true)
		}
	}
	if p.edit.Clicked(gtx) {
		f := newForm(fmt.Sprintf("Edit #%d", number), "", "Save", func(v []string, _ []bool) {
			title, body := v[0], v[1]
			a.task("issue-edit", func(ctx context.Context) (func(), error) {
				if _, err := a.gh.EditIssue(ctx, slug, number, gh.IssueFields{Title: &title, Body: &body}); err != nil {
					return nil, err
				}
				return func() { a.notify("Issue updated", "", nil); p.loadIssue(a) }, nil
			})
		})
		f.text("Title", is.Title, "", true, nil)
		f.long("Description", is.Body, "")
		a.openModal(f)
	}
	if p.meta.Clicked(gtx) {
		p.metaForm(a, is)
	}
}

// metaForm edits labels, assignees and milestone by name, checked against
// what the repository has.
func (p *issuesPage) metaForm(a *App, is *gh.Issue) {
	slug, number := p.slug, is.Number
	var cur []string
	for _, l := range is.Labels {
		cur = append(cur, l.Name)
	}
	var who []string
	for _, u := range is.Assignees {
		who = append(who, u.Login)
	}
	milestone := ""
	if is.Milestone != nil {
		milestone = is.Milestone.Title
	}
	var known []string
	for _, l := range p.labels {
		known = append(known, l.Name)
	}
	sort.Strings(known)
	intro := "Separate names with commas."
	if len(known) > 0 {
		intro += " Labels here: " + strings.Join(known, ", ") + "."
	}
	f := newForm(fmt.Sprintf("Labels and people of #%d", number), intro, "Save", func(v []string, _ []bool) {
		labels := splitNames(v[0])
		people := splitNames(v[1])
		fields := gh.IssueFields{Labels: &labels, Assignees: &people}
		if strings.TrimSpace(v[2]) != "" {
			for _, m := range p.stones {
				if strings.EqualFold(m.Title, strings.TrimSpace(v[2])) {
					n := m.Number
					fields.Milestone = &n
				}
			}
		}
		a.task("issue-meta", func(ctx context.Context) (func(), error) {
			if _, err := a.gh.EditIssue(ctx, slug, number, fields); err != nil {
				return nil, err
			}
			return func() { a.notify("Issue updated", "", nil); p.loadIssue(a) }, nil
		})
	})
	f.text("Labels", strings.Join(cur, ", "), "bug, help wanted", false, func(s string) string {
		if len(p.labels) == 0 {
			return ""
		}
		for _, n := range splitNames(s) {
			found := false
			for _, l := range p.labels {
				if strings.EqualFold(l.Name, n) {
					found = true
				}
			}
			if !found {
				return "No label named \"" + n + "\" in this repository."
			}
		}
		return ""
	})
	f.text("Assignees", strings.Join(who, ", "), "logins", false, func(s string) string {
		if len(p.people) == 0 {
			return ""
		}
		for _, n := range splitNames(s) {
			found := false
			for _, u := range p.people {
				if strings.EqualFold(u.Login, n) {
					found = true
				}
			}
			if !found {
				return n + " cannot be assigned here."
			}
		}
		return ""
	})
	f.text("Milestone", milestone, "none", false, func(s string) string {
		for _, m := range p.stones {
			if strings.EqualFold(m.Title, s) {
				return ""
			}
		}
		return "No open milestone with this title."
	})
	f.gold = false
	a.openModal(f)
}

func splitNames(s string) []string {
	out := []string{}
	for _, n := range strings.Split(s, ",") {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out
}

func (p *issuesPage) composer(gtx C, a *App, is *gh.Issue) D {
	th := a.th
	p.comment.SingleLine = false
	p.comment.Placeholder = "Leave a comment"
	p.send.Kind, p.send.Label, p.send.Small = kit.PlaqueLine, "Comment", true
	text := strings.TrimSpace(p.comment.Text())
	if p.send.Clicked(gtx) && text != "" {
		slug, number := p.slug, is.Number
		a.task("issue-comment", func(ctx context.Context) (func(), error) {
			if _, err := a.gh.AddComment(ctx, slug, number, text); err != nil {
				return nil, err
			}
			return func() { p.comment.SetText(""); p.loadIssue(a) }, nil
		})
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
				return layout.Flex{}.Layout(gtx,
					flexed(func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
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
}

func (p *issuesPage) newIssue(a *App) {
	slug := a.scopeSlug()
	p.loadFields(a, slug)
	f := newForm("New issue in "+slug, "", "Open issue", func(v []string, _ []bool) {
		title, body := v[0], v[1]
		labels := splitNames(v[2])
		fields := gh.IssueFields{Title: &title, Body: &body}
		if len(labels) > 0 {
			fields.Labels = &labels
		}
		a.task("issue-create", func(ctx context.Context) (func(), error) {
			is, err := a.gh.CreateIssue(ctx, slug, fields)
			if err != nil {
				return nil, err
			}
			return func() {
				a.notify(fmt.Sprintf("Opened #%d", is.Number), "", nil)
				p.openIssue(a, slug, is.Number)
				p.load(a)
			}, nil
		})
	})
	f.text("Title", "", "", true, nil)
	f.long("Description", "", "What happened, and what you expected")
	f.text("Labels", "", "optional, separated by commas", false, nil)
	a.openModal(f)
}

// noteCard is one comment: author, age, an optional badge and the body.
func noteCard(gtx C, a *App, author string, at time.Time, md *markdownView, badge W) D {
	th := a.th
	head := func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			rigid(func(gtx C) D { return txt(gtx, th, semibold(th.T.Label), th.R.Fg, author) }),
			hgap(8),
			rigid(func(gtx C) D {
				if badge == nil {
					return D{}
				}
				return badge(gtx)
			}),
			flexed(func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
			rigid(func(gtx C) D { return txt(gtx, th, monoStyle(th, 10, 15), th.R.Fg3, gh.Since(at, gtx.Now)) }),
		)
	}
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
	r := image.Rectangle{Max: image.Pt(gtx.Constraints.Max.X, d.Size.Y)}
	fillCut(gtx, th, r, th.Cut.Small, th.R.Stone1)
	strokeCut(gtx, th, r, th.Cut.Small, th.R.Line())
	c.Add(gtx.Ops)
	return D{Size: r.Size()}
}
