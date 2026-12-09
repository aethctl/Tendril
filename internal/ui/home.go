package ui

import (
	"context"
	"fmt"
	"image"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/aethctl/tendril/internal/gh"
	"github.com/aethctl/tendril/internal/gitx"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

// homePage is the dashboard: the whole development picture at once.
type homePage struct {
	overview gh.Overview
	loaded   bool
	mine     []gh.PullSummary
	reviews  []gh.PullSummary
	issues   []gh.Issue
	runs     []gh.Run
	notes    []gh.Notification
	local    []localTree
	seenFail map[int64]bool
	seenRev  map[string]bool
	primed   bool

	list         layout.List
	firstGo      kit.Plaque
	moreWaiting  kit.Plaque
	showWaiting  bool
	calendarDay  string
	moreActivity kit.Plaque
	showActivity bool
	clicks       map[string]*kit.Click
}

// localTree is a repository on disk and what is uncommitted in it.
type localTree struct {
	path   string
	slug   string
	status gitx.Status
}

func (h *homePage) click(key string) *kit.Click {
	if h.clicks == nil {
		h.clicks = map[string]*kit.Click{}
	}
	c, ok := h.clicks[key]
	if !ok {
		c = &kit.Click{}
		h.clicks[key] = c
	}
	return c
}

func (h *homePage) failingCount() int {
	latest := latestRuns(h.runs)
	n := 0
	for _, r := range latest {
		if r.Failed() {
			n++
		}
	}
	return n
}

func (h *homePage) runningCount() int {
	n := 0
	for _, r := range h.runs {
		if r.Active() {
			n++
		}
	}
	return n
}

// latestRuns keeps the newest run of each workflow on each repository and
// branch, so a build fixed since is not reported as failing.
func latestRuns(runs []gh.Run) []gh.Run {
	seen := map[string]bool{}
	var out []gh.Run
	for _, r := range runs {
		k := fmt.Sprint(r.Repository.FullName, r.WorkflowID, r.HeadBranch)
		if !seen[k] {
			seen[k] = true
			out = append(out, r)
		}
	}
	return out
}

// streaks returns the current and longest run of days with contributions.
func (h *homePage) streaks() (current, longest int) {
	days := h.overview.Calendar
	run := 0
	for _, d := range days {
		if d.Count > 0 {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	// the current streak may still include today without a contribution yet
	for i := len(days) - 1; i >= 0; i-- {
		if days[i].Count > 0 {
			current++
		} else if i != len(days)-1 {
			break
		}
	}
	return
}

// load reads everything the dashboard shows. Each part loads on its own, so
// the page fills in as answers arrive and one slow part never holds others.
func (h *homePage) load(a *App) {
	if !a.session.signedIn() {
		return
	}
	a.task("overview", func(ctx context.Context) (func(), error) {
		o, err := a.gh.Overview(ctx, 10)
		if err != nil {
			return nil, err
		}
		return func() {
			h.overview, h.loaded = o, true
			h.loadRuns(a)
		}, nil
	})
	a.task("home-pulls", func(ctx context.Context) (func(), error) {
		mine, err := a.gh.SearchPulls(ctx, "is:open author:@me archived:false sort:updated-desc", 20)
		if err != nil {
			return nil, err
		}
		reviews, err := a.gh.SearchPulls(ctx, "is:open review-requested:@me archived:false sort:updated-desc", 20)
		if err != nil {
			return nil, err
		}
		return func() {
			h.notifyReviews(a, reviews)
			h.mine, h.reviews = mine, reviews
		}, nil
	})
	a.task("home-issues", func(ctx context.Context) (func(), error) {
		issues, err := a.gh.Search(ctx, "is:issue is:open involves:@me archived:false", 12)
		return func() { h.issues = issues }, err
	})
	a.task("home-notes", func(ctx context.Context) (func(), error) {
		notes, err := a.gh.Notifications(ctx, false)
		if err != nil {
			return func() {}, nil // the inbox needs the notifications scope; stay quiet without it
		}
		return func() { h.notes = notes }, nil
	})
	h.loadLocal(a)
}

// loadRuns reads recent workflow runs of the most recently pushed
// repositories. Conditional requests make an unchanged answer free.
func (h *homePage) loadRuns(a *App) {
	var slugs []string
	for i, r := range h.overview.Repos {
		if i >= 6 {
			break
		}
		slugs = append(slugs, r.Slug)
	}
	a.task("home-runs", func(ctx context.Context) (func(), error) {
		var all []gh.Run
		for _, slug := range slugs {
			runs, err := a.gh.Runs(ctx, slug, gh.RunFilter{PerPage: 6})
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				continue
			}
			all = append(all, runs...)
		}
		sort.Slice(all, func(i, j int) bool { return all[i].CreatedAt.After(all[j].CreatedAt) })
		return func() {
			h.notifyRuns(a, all)
			h.runs = all
		}, nil
	})
}

// notifyRuns raises a desktop notification for a build that newly failed.
func (h *homePage) notifyRuns(a *App, runs []gh.Run) {
	if h.seenFail == nil {
		h.seenFail = map[int64]bool{}
	}
	for _, r := range latestRuns(runs) {
		if !r.Failed() || h.seenFail[r.ID] {
			continue
		}
		h.seenFail[r.ID] = true
		if h.primed && a.settings.Notify && !a.shot {
			run := r
			a.notifier.Notify("Build failed: "+r.Repository.FullName, r.Name+" on "+r.HeadBranch, true, func() {
				a.post(func() { a.actions.openRun(a, run.Repository.FullName, run.ID) })
			})
		}
	}
	h.primed = true
}

// notifyReviews raises a notification for a newly requested review.
func (h *homePage) notifyReviews(a *App, reviews []gh.PullSummary) {
	if h.seenRev == nil {
		h.seenRev = map[string]bool{}
		for _, p := range reviews {
			h.seenRev[fmt.Sprint(p.Repo, p.Number)] = true
		}
		return
	}
	for _, p := range reviews {
		k := fmt.Sprint(p.Repo, p.Number)
		if h.seenRev[k] {
			continue
		}
		h.seenRev[k] = true
		if a.settings.Notify && !a.shot {
			pr := p
			a.notifier.Notify("Review requested", fmt.Sprintf("%s #%d: %s", p.Repo, p.Number, p.Title), false, func() {
				a.post(func() { a.pulls.openPull(a, pr.Repo, pr.Number) })
			})
		}
	}
}

// loadLocal reads the status of known local repositories, newest first.
func (h *homePage) loadLocal(a *App) {
	a.task("home-local", func(ctx context.Context) (func(), error) {
		list, err := a.store.LocalRepos(ctx)
		if err != nil {
			return nil, err
		}
		var trees []localTree
		for _, r := range list {
			if len(trees) >= 12 {
				break
			}
			if _, err := os.Stat(r.Path); err != nil {
				continue
			}
			st, err := (gitx.Repo{Dir: r.Path}).Status(ctx)
			if err != nil {
				continue
			}
			trees = append(trees, localTree{path: r.Path, slug: r.Slug, status: st})
		}
		return func() { h.local = trees }, nil
	})
}

func (h *homePage) layout(gtx C, a *App) D {
	h.list.Axis = layout.Vertical
	sections := []W{
		func(gtx C) D { return h.head(gtx, a) },
		func(gtx C) D { return h.summary(gtx, a) },
		func(gtx C) D { return h.contributions(gtx, a) },
		func(gtx C) D { return h.needsYou(gtx, a) },
		func(gtx C) D { return h.builds(gtx, a) },
		func(gtx C) D {
			if h.moreActivity.Clicked(gtx) {
				h.showActivity = !h.showActivity
			}
			h.moreActivity.Kind = kit.PlaqueQuiet
			h.moreActivity.Label = "Show more activity"
			if h.showActivity {
				h.moreActivity.Label = "Hide additional activity"
			}
			return h.moreActivity.Layout(gtx, a.th)
		},
	}
	if h.showActivity {
		sections = append(sections,
			func(gtx C) D { return h.pulls(gtx, a) },
			func(gtx C) D { return h.issuesSection(gtx, a) },
			func(gtx C) D { return h.pulse(gtx, a) },
			func(gtx C) D { return h.workingTrees(gtx, a) },
			func(gtx C) D { return h.inbox(gtx, a) },
		)
	}
	return sheetInsets.Layout(gtx, func(gtx C) D {
		return h.list.Layout(gtx, len(sections), func(gtx C, i int) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return sections[i](gtx)
		})
	})
}

func (h *homePage) head(gtx C, a *App) D {
	th := a.th
	name := h.overview.Name
	if name == "" {
		name = a.session.viewer.Name
	}
	if name == "" {
		name = a.session.login
	}
	return layout.Inset{Top: 8, Bottom: 24}.Layout(gtx, func(gtx C) D {
		return row(gtx,
			rigid(func(gtx C) D { return a.avatar(gtx, a.session.viewer.AvatarURL, a.session.login, 52) }), hgap(16),
			flexed(func(gtx C) D {
				return col(gtx,
					rigid(func(gtx C) D { return txt(gtx, th, sized(th.T.Sentence, 30, 38), th.R.Fg, name) }),
					rigid(func(gtx C) D { return txt(gtx, th, th.T.Detail, th.R.Fg2, "@"+a.session.login) }),
				)
			}),
		)
	})
}

func (h *homePage) summary(gtx C, a *App) D {
	th := a.th
	failing := h.failingCount()
	facts := []struct {
		name  string
		value int
		glyph []byte
		tone  palette.Tone
		page  pageID
	}{
		{"Repositories", len(a.repos.all), iFolder, palette.Idle, pageRepos},
		{"Pull requests", len(h.mine), iMerge, palette.Idle, pagePulls},
		{"Reviews", len(h.reviews), iForum, palette.Attention, pagePulls},
		{"Failed builds", failing, iRocket, palette.Failed, pageActions},
	}
	n := 4
	if gtx.Constraints.Max.X < gtx.Dp(660) {
		n = 2
	}
	return layout.Inset{Bottom: 20}.Layout(gtx, func(gtx C) D {
		var rows []layout.FlexChild
		for start := 0; start < len(facts); start += n {
			start := start
			if start > 0 {
				rows = append(rows, vgap(10))
			}
			rows = append(rows, rigid(func(gtx C) D {
				var children []layout.FlexChild
				for i, f := range facts[start:min(start+n, len(facts))] {
					f := f
					if i > 0 {
						children = append(children, hgap(10))
					}
					children = append(children, flexed(func(gtx C) D {
						click := h.click("summary:" + f.name)
						if click.Clicked(gtx) {
							if f.name == "Reviews" {
								a.pulls.filter.Selected = pullsReview
							}
							if f.name == "Failed builds" {
								a.actions.filter.Selected = runsFailed
							}
							a.goTo(f.page)
						}
						return click.Layout(gtx, func(gtx C) D {
							return kit.SlabContent(gtx, th, func(gtx C) D {
								ink := th.R.Sel
								if f.value > 0 && f.tone != palette.Idle {
									ink = mineral(th, f.tone)
								}
								return col(gtx,
									rigid(func(gtx C) D { return glyph(gtx, f.glyph, 19, ink) }), vgap(12),
									rigid(func(gtx C) D { return txt(gtx, th, sized(th.T.Sentence, 29, 35), th.R.Fg, fmt.Sprint(f.value)) }),
									rigid(func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg2, f.name) }),
								)
							})
						})
					}))
				}
				return row(gtx, children...)
			}))
		}
		return col(gtx, rows...)
	})
}

func (h *homePage) leadSentence(failing, running int) string {
	if !h.loaded {
		return "Reading your account."
	}
	var parts []string
	if n := len(h.reviews); n > 0 {
		parts = append(parts, plural(n, "review waits", "reviews wait")+" for you")
	}
	if failing > 0 {
		parts = append(parts, plural(failing, "build is", "builds are")+" failing")
	}
	if running > 0 {
		parts = append(parts, plural(running, "build is", "builds are")+" running")
	}
	dirty := 0
	for _, t := range h.local {
		if t.status.Dirty() {
			dirty++
		}
	}
	if dirty > 0 {
		parts = append(parts, plural(dirty, "local repository has", "local repositories have")+" uncommitted work")
	}
	if len(parts) == 0 {
		return "Nothing waits for you. Every build you can see is green."
	}
	s := strings.Join(parts, ", ")
	if i := strings.LastIndex(s, ", "); i >= 0 {
		s = s[:i] + " and " + s[i+2:]
	}
	return sentence(s)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func (h *homePage) contributions(gtx C, a *App) D {
	th := a.th
	current, longest := h.streaks()
	o := h.overview
	return layout.Inset{Bottom: 24}.Layout(gtx, func(gtx C) D {
		return kit.SlabContent(gtx, th, func(gtx C) D {
			return col(gtx,
				rigid(func(gtx C) D { return sectionHead(gtx, th, "Contributions", "") }),
				vgap(10),
				rigid(func(gtx C) D {
					return row(gtx,
						flexed(func(gtx C) D {
							return col(gtx,
								rigid(func(gtx C) D { return txt(gtx, th, sized(th.T.Sentence, 30, 36), th.R.Sel, thousands(o.Contributions)) }),
								rigid(func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg2, "In the past year") }),
							)
						}),
						flexed(func(gtx C) D {
							return col(gtx,
								rigid(func(gtx C) D {
									return txt(gtx, th, sized(th.T.Sentence, 24, 32), th.R.Fg, fmt.Sprintf("%d days", current))
								}),
								rigid(func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg2, "Current streak") }),
							)
						}),
						flexed(func(gtx C) D {
							return col(gtx,
								rigid(func(gtx C) D {
									return txt(gtx, th, sized(th.T.Sentence, 24, 32), th.R.Fg, fmt.Sprintf("%d days", longest))
								}),
								rigid(func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg2, "Longest streak") }),
							)
						}),
					)
				}),
				vgap(12),
				rigid(func(gtx C) D { return h.calendar(gtx, a) }),
				vgap(12),
				rigid(func(gtx C) D {
					return specStrip(gtx, th, []spec{
						{Label: "Commits", Value: thousands(o.Commits)}, {Label: "PRs", Value: thousands(o.PullsOpened)},
						{Label: "Reviews", Value: thousands(o.Reviews)}, {Label: "Issues", Value: thousands(o.Issues)},
					})
				}),
			)
		})
	})
}

// calendar draws the weekly engraved chart and the 53-week map under it,
// cells sized to fill the width.
func (h *homePage) calendar(gtx C, a *App) D {
	th := a.th
	days := h.overview.Calendar
	width := gtx.Constraints.Max.X
	weeks := 53
	if len(days) > 0 {
		weeks = (len(days) + int(days[0].Date.Weekday()) + 6) / 7
	}
	gap := max(1, min(gtx.Dp(3), width/160))
	cell := max(1, (width-(weeks-1)*gap)/weeks)
	gridW := weeks*cell + (weeks-1)*gap

	// weekly sums for the chart
	var weekly []float64
	if len(days) > 0 {
		sum := 0
		for i, d := range days {
			sum += d.Count
			if d.Date.Weekday() == time.Saturday || i == len(days)-1 {
				weekly = append(weekly, float64(sum))
				sum = 0
			}
		}
	}
	chartH := gtx.Dp(64)
	y := 0
	if len(weekly) > 1 {
		g := gtx
		g.Constraints = layout.Exact(image.Pt(gridW, chartH))
		chart := kit.EngravedChart{Values: weekly, Min: 0, Max: math.NaN(), Height: unit.Dp(64)}
		chartTheme := *th
		chartTheme.R.Fg = th.R.Sel
		chart.Layout(g, &chartTheme)
	} else {
		hairline(gtx, 0, gridW, chartH-1, th.R.Vein)
	}
	y += chartH + gtx.Dp(13)

	// months over the grid
	monthY := y
	y += gtx.Dp(14)
	if len(days) == 0 {
		for w := 0; w < weeks; w++ {
			for d := 0; d < 7; d++ {
				x, yy := w*(cell+gap), y+d*(cell+gap)
				square(gtx, image.Rect(x, yy, x+cell, yy+cell), th.R.Line())
			}
		}
		return D{Size: image.Pt(width, y+7*(cell+gap))}
	}
	first := days[0].Date
	offset := int(first.Weekday())
	prevMonth := time.Month(0)
	detail := "Hover or select a day to inspect its activity"
	for i, d := range days {
		idx := i + offset
		w, dow := idx/7, idx%7
		if w >= weeks {
			break
		}
		x, yy := w*(cell+gap), y+dow*(cell+gap)
		r := image.Rect(x, yy, x+cell, yy+cell)
		key := d.Date.Format("2006-01-02")
		click := h.click("calendar:" + key)
		if click.Clicked(gtx) {
			h.calendarDay = key
		}
		st := op.Offset(r.Min).Push(gtx.Ops)
		cg := gtx
		cg.Constraints = layout.Exact(r.Size())
		click.Layout(cg, func(gtx C) D {
			square(gtx, image.Rectangle{Max: r.Size()}, levelInk(a, d.Level))
			if click.Hovered() || h.calendarDay == key {
				strokeCut(gtx, th, image.Rectangle{Max: r.Size()}, 0, th.R.Fg)
			}
			return D{Size: r.Size()}
		})
		st.Pop()
		if h.calendarDay == key && !strings.HasPrefix(detail, "Hovering ") {
			detail = fmt.Sprintf("%s · %s", d.Date.Format("2 Jan 2006"), plural(d.Count, "contribution", "contributions"))
		}
		if click.Hovered() {
			detail = fmt.Sprintf("Hovering %s · %s", d.Date.Format("2 Jan 2006"), plural(d.Count, "contribution", "contributions"))
		}
		if dow == 0 && d.Date.Month() != prevMonth && w < weeks-2 {
			prevMonth = d.Date.Month()
			m := d.Date.Format("Jan")
			_, c := lift(gtx, func(gtx C) D { return txt(gtx, th, th.T.MonoSm, th.R.Fg3, m) })
			place(gtx, image.Pt(x, monthY), c)
		}
	}
	y += 7*(cell+gap) + gtx.Dp(8)
	// legend: less to more
	lx := gridW
	for lvl := 4; lvl >= 0; lvl-- {
		lx -= gtx.Dp(9)
		square(gtx, image.Rect(lx, y, lx+gtx.Dp(8), y+gtx.Dp(8)), levelInk(a, lvl))
		lx -= gtx.Dp(3)
	}
	d, c := lift(gtx, func(gtx C) D { return txt(gtx, th, th.T.MonoSm, th.R.Fg3, "Less") })
	place(gtx, image.Pt(lx-d.Size.X-gtx.Dp(6), y-gtx.Dp(2)), c)
	_, c = lift(gtx, func(gtx C) D {
		return txt(gtx, th, th.T.MonoSm, th.R.Fg3, fmt.Sprintf("%s · %s", first.Format("2 Jan 2006"), days[len(days)-1].Date.Format("2 Jan 2006")))
	})
	place(gtx, image.Pt(0, y-gtx.Dp(2)), c)
	y += gtx.Dp(20)
	st := op.Offset(image.Pt(0, y)).Push(gtx.Ops)
	detailD := txt(gtx, th, th.T.Detail, th.R.Fg2, strings.TrimPrefix(detail, "Hovering "))
	st.Pop()
	return D{Size: image.Pt(width, y+detailD.Size.Y)}
}

// datasheet is the year's figures, keys in mono split by one vein rule.
func (h *homePage) datasheet(gtx C, a *App) D {
	o := h.overview
	current, longest := h.streaks()
	best, bestDay := 0, time.Time{}
	for _, d := range o.Calendar {
		if d.Count > best {
			best, bestDay = d.Count, d.Date
		}
	}
	rows := [][2]string{
		{"year", thousands(o.Contributions)},
		{"commits", thousands(o.Commits)},
		{"pull requests", thousands(o.PullsOpened)},
		{"reviews", thousands(o.Reviews)},
		{"issues", thousands(o.Issues)},
		{"streak", fmt.Sprintf("%d days", current)},
		{"longest", fmt.Sprintf("%d days", longest)},
	}
	if best > 0 {
		rows = append(rows, [2]string{"best day", fmt.Sprintf("%d on %s", best, bestDay.Format("2 Jan"))})
	}
	return dataSheet(gtx, a, rows)
}

// dataSheet draws two columns of facts split by a vein rule, as Home's
// datasheet does.
func dataSheet(gtx C, a *App, rows [][2]string) D {
	th := a.th
	keyW := gtx.Dp(96)
	y := 0
	width := gtx.Constraints.Max.X
	lineH := gtx.Dp(22)
	for _, r := range rows {
		r := r
		_, c := lift(gtx, func(gtx C) D { return txt(gtx, th, monoStyle(th, 10, 16), th.R.Fg3, r[0]) })
		place(gtx, image.Pt(0, y+gtx.Dp(3)), c)
		g := gtx
		g.Constraints.Max.X = width - keyW - gtx.Dp(13)
		_, c = lift(g, func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, r[1]) })
		place(gtx, image.Pt(keyW+gtx.Dp(13), y), c)
		y += lineH
	}
	vline(gtx, keyW, 0, y, th.R.Vein)
	return D{Size: image.Pt(width, y)}
}

func (h *homePage) leftColumn(gtx C, a *App) D {
	return col(gtx,
		rigid(func(gtx C) D { return h.needsYou(gtx, a) }),
		rigid(func(gtx C) D { return h.builds(gtx, a) }),
		rigid(func(gtx C) D { return h.pulls(gtx, a) }),
		rigid(func(gtx C) D { return h.issuesSection(gtx, a) }),
	)
}

func (h *homePage) rightColumn(gtx C, a *App) D {
	return col(gtx,
		rigid(func(gtx C) D { return h.pulse(gtx, a) }),
		rigid(func(gtx C) D { return h.workingTrees(gtx, a) }),
		rigid(func(gtx C) D { return h.inbox(gtx, a) }),
	)
}

// waiting is one item in Needs you.
type waiting struct {
	key   string
	tone  palette.Tone
	word  string
	title string
	proof string
	open  func()
}

func (h *homePage) waitingItems(a *App) []waiting {
	var items []waiting
	for _, p := range h.reviews {
		p := p
		items = append(items, waiting{key: fmt.Sprint("rev", p.Repo, p.Number), tone: palette.Attention, word: "Review",
			title: p.Title, proof: fmt.Sprintf("%s #%d by %s", p.Repo, p.Number, p.Author),
			open: func() { a.pulls.openPull(a, p.Repo, p.Number) }})
	}
	for _, r := range latestRuns(h.runs) {
		if !r.Failed() {
			continue
		}
		r := r
		items = append(items, waiting{key: fmt.Sprint("run", r.ID), tone: palette.Failed, word: "Failing",
			title: r.Name + " on " + r.HeadBranch, proof: r.Repository.FullName + " · " + firstLine(r.DisplayTitle),
			open: func() { a.actions.openRun(a, r.Repository.FullName, r.ID) }})
	}
	for _, p := range h.mine {
		if p.Mergeable == "CONFLICTING" || p.ReviewDecision == "CHANGES_REQUESTED" {
			p := p
			word := "Conflicts"
			if p.ReviewDecision == "CHANGES_REQUESTED" {
				word = "Changes asked"
			}
			items = append(items, waiting{key: fmt.Sprint("mine", p.Repo, p.Number), tone: palette.Attention, word: word,
				title: p.Title, proof: fmt.Sprintf("%s #%d", p.Repo, p.Number),
				open: func() { a.pulls.openPull(a, p.Repo, p.Number) }})
		}
	}
	return items
}

func (h *homePage) needsYou(gtx C, a *App) D {
	th := a.th
	items := h.waitingItems(a)
	if len(items) == 0 {
		return D{}
	}
	if h.firstGo.Clicked(gtx) && items[0].open != nil {
		items[0].open()
	}
	h.firstGo.Kind, h.firstGo.Label, h.firstGo.Small = kit.PlaqueQuiet, "Open first", true
	if h.moreWaiting.Clicked(gtx) {
		h.showWaiting = !h.showWaiting
	}
	shown := items
	if !h.showWaiting {
		shown = nil
	}
	return layout.Inset{Bottom: 24}.Layout(gtx, func(gtx C) D {
		return kit.SlabContent(gtx, th, func(gtx C) D {
			children := []layout.FlexChild{
				rigid(func(gtx C) D {
					return row(gtx,
						rigid(func(gtx C) D { return glyph(gtx, iWarning, 16, th.R.Amber) }), hgap(8),
						flexed(func(gtx C) D {
							return txt(gtx, th, semibold(th.T.Row), th.R.Fg, fmt.Sprintf("Needs attention (%d)", len(items)))
						}),
						rigid(func(gtx C) D { return h.firstGo.Layout(gtx, th) }),
					)
				}), vgap(6),
			}
			for _, it := range shown {
				it := it
				children = append(children, rigid(func(gtx C) D {
					click := h.click(it.key)
					if click.Clicked(gtx) && it.open != nil {
						it.open()
					}
					return listRow(gtx, th, click, false, func(gtx C) D {
						return row(gtx,
							flexed(func(gtx C) D {
								return col(gtx,
									rigid(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, it.title) }),
									rigid(func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg2, it.proof) }),
								)
							}), hgap(8), rigid(claimW(th, it.tone, it.word)),
						)
					})
				}))
			}
			if len(items) > 0 {
				h.moreWaiting.Kind, h.moreWaiting.Small = kit.PlaqueQuiet, true
				h.moreWaiting.Label = fmt.Sprintf("Show all %d", len(items))
				if h.showWaiting {
					h.moreWaiting.Label = "Show less"
				}
				children = append(children, rigid(func(gtx C) D { return h.moreWaiting.Layout(gtx, th) }))
			}
			return col(gtx, children...)
		})
	})
}

// builds lists running and recent runs: a flake per state, the duration in
// mono, a blade for what still runs.
func (h *homePage) builds(gtx C, a *App) D {
	th := a.th
	runs := latestRuns(h.runs)
	if len(runs) > 4 {
		runs = runs[:4]
	}
	return h.section(gtx, a, "Recent builds", "", len(runs), "Recent workflow runs of your busiest repositories appear here.", func(gtx C, i int) D {
		r := runs[i]
		click := h.click(fmt.Sprint("build", r.ID))
		if click.Clicked(gtx) {
			a.actions.openRun(a, r.Repository.FullName, r.ID)
		}
		tone, word := runTone(r)
		return listRow(gtx, th, click, false, func(gtx C) D {
			return col(gtx,
				rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						rigid(func(gtx C) D { return kit.Flake(gtx, th, tone, 1, 10) }),
						hgap(10),
						flexed(func(gtx C) D {
							return col(gtx,
								rigid(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, r.Name) }),
								rigid(func(gtx C) D {
									return txt(gtx, th, th.T.Detail, th.R.Fg2, fmt.Sprintf("%s · %s", r.Repository.FullName, r.HeadBranch))
								}),
							)
						}),
						hgap(13),
						rigid(func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx,
								rigid(func(gtx C) D { return txt(gtx, th, th.T.Label, mineral(th, tone), word) }),
								rigid(func(gtx C) D {
									return txt(gtx, th, monoStyle(th, 10, 15), th.R.Fg3, duration(r.Duration(gtx.Now))+" · "+gh.Since(r.CreatedAt, gtx.Now))
								}),
							)
						}),
					)
				}),
				rigid(func(gtx C) D {
					if !r.Active() {
						return D{}
					}
					p := kit.BladeProgress{Fraction: -1, Active: true}
					return layout.Inset{Top: 6, Left: 20}.Layout(gtx, func(gtx C) D { return p.Layout(gtx, th) })
				}),
			)
		})
	})
}

func runTone(r gh.Run) (palette.Tone, string) {
	switch {
	case r.Status == "queued" || r.Status == "waiting" || r.Status == "pending" || r.Status == "requested":
		return palette.Becoming, "Queued"
	case r.Active():
		return palette.Becoming, "Running"
	case r.Conclusion == "success":
		return palette.Alive, "Passed"
	case r.Failed():
		return palette.Failed, "Failed"
	case r.Conclusion == "cancelled":
		return palette.Paused, "Cancelled"
	case r.Conclusion == "action_required":
		return palette.Attention, "Waiting"
	case r.Conclusion == "skipped":
		return palette.Paused, "Skipped"
	}
	return palette.Idle, sentenceWord(r.Conclusion)
}

func sentenceWord(s string) string {
	s = strings.ReplaceAll(s, "_", " ")
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func duration(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
}

// pulls lists your open pull requests and the reviews asked of you, each
// with its review decision and checks.
func (h *homePage) pulls(gtx C, a *App) D {
	th := a.th
	all := append(append([]gh.PullSummary{}, h.reviews...), h.mine...)
	if len(all) > 10 {
		all = all[:10]
	}
	reviewSet := map[string]bool{}
	for _, p := range h.reviews {
		reviewSet[fmt.Sprint(p.Repo, p.Number)] = true
	}
	return h.section(gtx, a, "Pull requests", "03 / 06", len(all), "Your open pull requests and the reviews asked of you appear here.", func(gtx C, i int) D {
		p := all[i]
		click := h.click(fmt.Sprint("pr", p.Repo, p.Number))
		if click.Clicked(gtx) {
			a.pulls.openPull(a, p.Repo, p.Number)
		}
		return listRow(gtx, th, click, false, func(gtx C) D {
			return pullRow(gtx, a, p, reviewSet[fmt.Sprint(p.Repo, p.Number)])
		})
	})
}

// pullRow is one pull request: number, title, repository, the review state
// and its checks, and a bar of its added and removed lines.
func pullRow(gtx C, a *App, p gh.PullSummary, reviewAsked bool) D {
	th := a.th
	tone, word := pullClaim(p)
	if reviewAsked {
		tone, word = palette.Attention, "Review asked"
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		rigid(func(gtx C) D {
			return fixedWidth(gtx, gtx.Dp(44), func(gtx C) D { return txt(gtx, th, monoStyle(th, 10, 15), th.R.Fg3, fmt.Sprintf("#%d", p.Number)) })
		}),
		flexed(func(gtx C) D {
			return col(gtx,
				rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						flexed(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, p.Title) }),
						rigid(func(gtx C) D {
							if !p.Draft {
								return D{}
							}
							return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D { return caps(gtx, th, th.T.MonoSm, th.R.Fg3, 1.2, "Draft") })
						}),
					)
				}),
				rigid(func(gtx C) D {
					return txt(gtx, th, th.T.Detail, th.R.Fg2, fmt.Sprintf("%s · %s · %s", p.Repo, p.Author, gh.Since(p.UpdatedAt, gtx.Now)))
				}),
			)
		}),
		hgap(13),
		rigid(func(gtx C) D { return changeBar(gtx, a, p.Additions, p.Deletions, 56) }),
		hgap(13),
		rigid(func(gtx C) D {
			return fixedWidth(gtx, gtx.Dp(120), func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx,
					rigid(claimW(th, tone, word)),
					rigid(func(gtx C) D {
						if p.Checks == "" {
							return D{}
						}
						ct := toneOf(p.Checks)
						return txt(gtx, th, th.T.Caption, mineral(th, ct), "Checks "+strings.ToLower(checkWord(p.Checks)))
					}),
				)
			})
		}),
	)
}

func pullClaim(p gh.PullSummary) (palette.Tone, string) {
	switch {
	case p.State == "MERGED":
		return palette.Alive, "Merged"
	case p.State == "CLOSED":
		return palette.Paused, "Closed"
	case p.Mergeable == "CONFLICTING":
		return palette.Failed, "Conflicts"
	case p.Checks == "FAILURE" || p.Checks == "ERROR":
		return palette.Failed, "Checks fail"
	case p.ReviewDecision == "CHANGES_REQUESTED":
		return palette.Attention, "Changes asked"
	case p.ReviewDecision == "APPROVED":
		return palette.Alive, "Approved"
	case p.Draft:
		return palette.Paused, "Draft"
	case p.Checks == "PENDING" || p.Checks == "EXPECTED":
		return palette.Becoming, "Checking"
	case p.ReviewDecision == "REVIEW_REQUIRED":
		return palette.Becoming, "In review"
	}
	return palette.Alive, "Open"
}

func checkWord(s string) string {
	switch s {
	case "SUCCESS":
		return "Passed"
	case "FAILURE", "ERROR":
		return "Failed"
	case "PENDING", "EXPECTED":
		return "Running"
	}
	return sentenceWord(strings.ToLower(s))
}

// changeBar is a small bar split into added and removed lines.
func changeBar(gtx C, a *App, added, deleted, widthDp int) D {
	th := a.th
	w := gtx.Dp(unitDp(widthDp))
	h := gtx.Dp(6)
	total := added + deleted
	fillRect(gtx, image.Rect(0, 0, w, h), th.R.Field)
	if total > 0 {
		aw := w * added / total
		fillRect(gtx, image.Rect(0, 0, aw, h), th.R.Jade)
		fillRect(gtx, image.Rect(aw, 0, w, h), th.R.Jasper)
	}
	return D{Size: image.Pt(w, h)}
}

func (h *homePage) issuesSection(gtx C, a *App) D {
	th := a.th
	issues := h.issues
	if len(issues) > 6 {
		issues = issues[:6]
	}
	return h.section(gtx, a, "Issues", "04 / 06", len(issues), "Open issues you take part in appear here.", func(gtx C, i int) D {
		is := issues[i]
		click := h.click(fmt.Sprint("issue", is.HTMLURL))
		if click.Clicked(gtx) {
			a.issues.openIssue(a, is.Repo(), is.Number)
		}
		return listRow(gtx, th, click, false, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(func(gtx C) D {
					return fixedWidth(gtx, gtx.Dp(44), func(gtx C) D { return txt(gtx, th, monoStyle(th, 10, 15), th.R.Fg3, fmt.Sprintf("#%d", is.Number)) })
				}),
				flexed(func(gtx C) D {
					return col(gtx,
						rigid(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, is.Title) }),
						rigid(func(gtx C) D {
							return txt(gtx, th, th.T.Detail, th.R.Fg2, fmt.Sprintf("%s · %d comments · %s", is.Repo(), is.Comments, gh.Since(is.UpdatedAt, gtx.Now)))
						}),
					)
				}),
				rigid(func(gtx C) D { return labelChips(gtx, a, is.Labels, 2) }),
			)
		})
	})
}

// pulse is each recently pushed repository on a 14-day axis: one mark per
// default-branch commit, coloured by its checks, and its stars and forks.
func (h *homePage) pulse(gtx C, a *App) D {
	th := a.th
	repos := h.overview.Repos
	if len(repos) > 7 {
		repos = repos[:7]
	}
	return h.section(gtx, a, "Repositories", "05 / 06", len(repos), "Your most recently pushed repositories appear here.", func(gtx C, i int) D {
		r := repos[i]
		click := h.click("pulse" + r.Slug)
		if click.Clicked(gtx) {
			a.repos.openSlug(a, r.Slug)
		}
		return listRow(gtx, th, click, false, func(gtx C) D {
			return col(gtx,
				rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						rigid(func(gtx C) D {
							sz := gtx.Dp(8)
							ink := th.R.Fg3
							if c, ok := hexInk(r.LanguageColor); ok {
								ink = c
							}
							square(gtx, image.Rect(0, 0, sz, sz), ink)
							return D{Size: image.Pt(sz, sz)}
						}),
						hgap(8),
						flexed(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, r.Slug) }),
						rigid(func(gtx C) D {
							s := fmt.Sprintf("★%d  ⑂%d", r.Stars, r.Forks)
							return txt(gtx, th, monoStyle(th, 10, 15), th.R.Fg3, s)
						}),
					)
				}),
				vgap(6),
				rigid(func(gtx C) D { return commitAxis(gtx, a, r.Commits, 14) }),
				rigid(func(gtx C) D {
					meta := []string{}
					if r.Language != "" {
						meta = append(meta, r.Language)
					}
					meta = append(meta, "pushed "+gh.Since(r.PushedAt, gtx.Now)+" ago")
					if r.OpenPulls > 0 {
						meta = append(meta, plural(r.OpenPulls, "pull request", "pull requests"))
					}
					if r.Release != nil {
						meta = append(meta, "release "+r.Release.Tag)
					}
					return txt(gtx, th, th.T.Caption, th.R.Fg3, strings.Join(meta, " · "))
				}),
			)
		})
	})
}

// commitAxis draws a tick ruler for the last days with a mark per commit.
func commitAxis(gtx C, a *App, commits []gh.PulseCommit, days int) D {
	th := a.th
	w := gtx.Constraints.Max.X
	h := gtx.Dp(16)
	base := h - gtx.Dp(3)
	hairline(gtx, 0, w, base, th.R.Vein)
	for d := 0; d <= days; d++ {
		x := w * d / days
		tall := gtx.Dp(3)
		if d%7 == 0 {
			tall = gtx.Dp(6)
		}
		vline(gtx, min(x, w-1), base-tall, base, th.R.Vein)
	}
	now := gtx.Now
	span := time.Duration(days) * 24 * time.Hour
	for _, c := range commits {
		age := now.Sub(c.Date)
		if age > span || age < 0 {
			continue
		}
		x := w - int(float64(w)*float64(age)/float64(span))
		ink := th.R.Fg2
		if c.CI != "" {
			ink = mineral(th, toneOf(c.CI))
		}
		diamond(gtx, image.Pt(min(max(x, 4), w-4), base-gtx.Dp(5)), gtx.Dp(4), ink)
	}
	return D{Size: image.Pt(w, h+gtx.Dp(4))}
}

// workingTrees shows local repositories and what is uncommitted in each:
// staged, changed and untracked as one segmented bar.
func (h *homePage) workingTrees(gtx C, a *App) D {
	th := a.th
	trees := h.local
	return h.section(gtx, a, "Working trees", "06 / 06", len(trees), "Repositories you open or clone with Tendril appear here with their uncommitted work.", func(gtx C, i int) D {
		t := trees[i]
		click := h.click("tree" + t.path)
		if click.Clicked(gtx) {
			a.openRepo(t.path)
			a.goTo(pageChanges)
		}
		staged, changed, untracked := 0, 0, 0
		for _, c := range t.status.Changes {
			switch {
			case c.Untracked:
				untracked++
			case c.Staged():
				staged++
			default:
				changed++
			}
		}
		return listRow(gtx, th, click, a.repo != nil && a.repo.repo.Dir == t.path, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				flexed(func(gtx C) D {
					return col(gtx,
						rigid(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, baseName(t.path)) }),
						rigid(func(gtx C) D {
							b := t.status.Head
							if b == "" {
								b = short(t.status.Oid)
							}
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								rigid(func(gtx C) D { return txt(gtx, th, monoStyle(th, 10, 15), th.R.Fg3, b) }),
								hgap(8),
								rigid(func(gtx C) D { return a.aheadBehind(gtx, t.status.Ahead, t.status.Behind) }),
							)
						}),
					)
				}),
				rigid(func(gtx C) D {
					if !t.status.Dirty() {
						return claimW(th, palette.Alive, "Clean")(gtx)
					}
					return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx,
						rigid(func(gtx C) D { return stackBar(gtx, a, []int{staged, changed, untracked}, 96) }),
						vgap(4),
						rigid(func(gtx C) D {
							return txt(gtx, th, monoStyle(th, 10, 15), th.R.Fg3, fmt.Sprintf("%d staged · %d changed · %d new", staged, changed, untracked))
						}),
					)
				}),
			)
		})
	})
}

// stackBar draws staged (accent), changed (amber) and new (fg3) as one bar.
func stackBar(gtx C, a *App, parts []int, widthDp int) D {
	th := a.th
	w, h := gtx.Dp(unitDp(widthDp)), gtx.Dp(6)
	total := 0
	for _, p := range parts {
		total += p
	}
	fillRect(gtx, image.Rect(0, 0, w, h), th.R.Field)
	inks := []color4{th.R.Sel, th.R.Amber, th.R.Fg3}
	x := 0
	for i, p := range parts {
		if total == 0 || p == 0 {
			continue
		}
		pw := max(gtx.Dp(2), w*p/total)
		fillRect(gtx, image.Rect(x, 0, min(w, x+pw), h), inks[i%len(inks)])
		x += pw + gtx.Dp(1)
	}
	return D{Size: image.Pt(w, h)}
}

// inbox lists unread notifications.
func (h *homePage) inbox(gtx C, a *App) D {
	th := a.th
	notes := h.notes
	if len(notes) > 6 {
		notes = notes[:6]
	}
	return h.section(gtx, a, "Inbox", "", len(notes), "Unread GitHub notifications appear here.", func(gtx C, i int) D {
		n := notes[i]
		click := h.click("note" + n.ID)
		if click.Clicked(gtx) {
			h.openNote(a, n)
		}
		return listRow(gtx, th, click, false, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(func(gtx C) D {
					g := iForum
					switch n.Subject.Type {
					case "PullRequest":
						g = iMerge
					case "Issue":
						g = iBug
					case "Release":
						g = iTag
					case "CheckSuite":
						g = iRocket
					}
					return glyph(gtx, g, 16, th.R.Fg2)
				}),
				hgap(10),
				flexed(func(gtx C) D {
					return col(gtx,
						rigid(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, n.Subject.Title) }),
						rigid(func(gtx C) D {
							return txt(gtx, th, th.T.Detail, th.R.Fg2, fmt.Sprintf("%s · %s · %s", n.Repository.FullName, strings.ReplaceAll(n.Reason, "_", " "), gh.Since(n.UpdatedAt, gtx.Now)))
						}),
					)
				}),
			)
		})
	})
}

// openNote opens what a notification is about, inside Tendril when it can.
func (h *homePage) openNote(a *App, n gh.Notification) {
	num := 0
	if i := strings.LastIndex(n.Subject.URL, "/"); i >= 0 {
		fmt.Sscan(n.Subject.URL[i+1:], &num)
	}
	switch n.Subject.Type {
	case "PullRequest":
		a.pulls.openPull(a, n.Repository.FullName, num)
	case "Issue":
		a.issues.openIssue(a, n.Repository.FullName, num)
	default:
		openURL(a, n.Repository.HTMLURL)
	}
	id := n.ID
	a.task("mark-read"+id, func(ctx context.Context) (func(), error) {
		err := a.gh.MarkRead(ctx, id)
		return func() {
			for i, x := range h.notes {
				if x.ID == id {
					h.notes = append(h.notes[:i], h.notes[i+1:]...)
					break
				}
			}
		}, err
	})
}

// section draws a ruled head and its rows, or a note when there are none.
func (h *homePage) section(gtx C, a *App, title, ordinal string, n int, empty string, item func(C, int) D) D {
	th := a.th
	return layout.Inset{Bottom: 24}.Layout(gtx, func(gtx C) D {
		children := []layout.FlexChild{
			rigid(func(gtx C) D { return sectionHead(gtx, th, title, ordinal) }),
			vgap(13),
		}
		if n == 0 {
			loading := !h.loaded && a.session.signedIn()
			children = append(children, rigid(func(gtx C) D {
				if loading {
					sk := kit.Skeleton{Active: true, Rows: 3}
					return sk.Layout(gtx, th)
				}
				return emptyNote(gtx, th, empty)
			}))
		}
		for i := 0; i < n; i++ {
			i := i
			children = append(children, rigid(func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				d := item(gtx, i)
				return d
			}))
		}
		return col(gtx, children...)
	})
}

// labelChips draws up to n issue labels as small cut tokens in their own
// colours, which are GitHub data rather than Tendril's palette.
func labelChips(gtx C, a *App, labels []gh.Label, n int) D {
	th := a.th
	var children []layout.FlexChild
	for i, l := range labels {
		if i >= n {
			break
		}
		l := l
		children = append(children, hgap(6), rigid(func(gtx C) D {
			ink, ok := hexInk(l.Color)
			if !ok {
				ink = th.R.Fg3
			}
			d, c := lift(gtx, func(gtx C) D {
				return layout.Inset{Left: 6, Right: 6, Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
					return txt(gtx, th, th.T.Caption, th.R.Fg, l.Name)
				})
			})
			r := image.Rectangle{Max: d.Size}
			fillCut(gtx, th, r, th.Cut.Token, palette.SRGBAlpha(ink, th.R.Ground, 0.22))
			strokeCut(gtx, th, r, th.Cut.Token, palette.SRGBAlpha(ink, th.R.Ground, 0.7))
			c.Add(gtx.Ops)
			return d
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

func hexInk(s string) (color4, bool) {
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 {
		return color4{}, false
	}
	var r, g, b uint8
	if _, err := fmt.Sscanf(s, "%02x%02x%02x", &r, &g, &b); err != nil {
		return color4{}, false
	}
	return color4{R: r, G: g, B: b, A: 255}, true
}

func baseName(p string) string {
	if i := strings.LastIndex(strings.TrimRight(p, "/"), "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

var _ = op.Offset
