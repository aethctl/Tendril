package ui

import (
	"fmt"
	"image"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

type pageID int

const (
	pageHome pageID = iota
	pageRepos
	pageChanges
	pageHistory
	pageBranches
	pagePulls
	pageActions
	pageIssues
	pageReleases
	pageEditor
	pageTerminal
	pageSettings
	pageCount
)

type pageInfo struct {
	name  string
	gloss string // the real Japanese word, shown only with the gloss on
	glyph []byte
}

var pages = [pageCount]pageInfo{
	{"Home", "総覧", iHistory},
	{"Repositories", "書庫", iFolder},
	{"Changes", "変更", iEdit},
	{"History", "履歴", iCommit},
	{"Branches", "分岐", iBranch},
	{"Pull requests", "合流", iMerge},
	{"Actions", "工程", iRocket},
	{"Issues", "課題", iBug},
	{"Releases", "公開", iRelease},
	{"Editor", "編集", iCode},
	{"Terminal", "", iTerminal},
	{"Settings", "設定", iSettings},
}

func pageByName(name string) (pageID, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	for i, p := range pages {
		if strings.ToLower(p.name) == name || strings.ReplaceAll(strings.ToLower(p.name), " ", "") == name || fmt.Sprintf("%02d", i) == name {
			return pageID(i), true
		}
	}
	return pageHome, false
}

// goTo opens a page and loads what it shows.
func (a *App) goTo(p pageID) {
	if p < 0 || p >= pageCount {
		return
	}
	a.page = p
	switch p {
	case pageRepos:
		a.repos.ensure(a)
	case pagePulls:
		a.pulls.ensure(a)
	case pageActions:
		a.actions.ensure(a)
	case pageIssues:
		a.issues.ensure(a)
	case pageReleases:
		a.releases.ensure(a)
	case pageHistory:
		a.history.ensure(a)
	case pageChanges:
		if a.repo != nil {
			a.repo.refreshStatus(a)
		}
	case pageBranches:
		if a.repo != nil {
			a.repo.refreshRefs(a)
		}
	}
	if a.win != nil {
		a.win.Invalidate()
	}
}

// sidebar is the always-shown tree beside the page.
type sidebar struct {
	collapse kit.IconPlaque
	railRepo kit.IconPlaque
	railList layout.List
	lines    [pageCount]kit.Click
	mark     anim.Tween // the selection mark's y, travelling between lines
	markInit bool
	plate    kit.Click
	account  kit.Click
	refresh  kit.IconPlaque
	monitor  kit.IconPlaque
	picker   repoPicker
	list     layout.List
}

const (
	sideWidth = 260
	lineH     = 44
)

// count is the trailing figure on a tree line, or "" for none.
func (a *App) lineCount(p pageID) (string, palette.Tone) {
	switch p {
	case pageRepos:
		if n := len(a.repos.all); n > 0 {
			return pad2(n), palette.Idle
		}
	case pageChanges:
		if a.repo != nil && a.repo.loaded {
			if n := a.repo.status.Conflicts(); n > 0 {
				return pad2(n), palette.Failed
			}
			if n := len(a.repo.status.Changes); n > 0 {
				return pad2(n), palette.Attention
			}
		}
	case pageBranches:
		if a.repo != nil && len(a.repo.branches) > 0 {
			n := 0
			for _, b := range a.repo.branches {
				if !b.Remote {
					n++
				}
			}
			return pad2(n), palette.Idle
		}
	case pagePulls:
		if n := len(a.home.reviews); n > 0 {
			return pad2(n), palette.Attention
		}
		if n := len(a.home.mine); n > 0 {
			return pad2(n), palette.Idle
		}
	case pageActions:
		if a.ci.active {
			return "CI", palette.Becoming
		}
		if n := a.home.failingCount(); n > 0 {
			return pad2(n), palette.Failed
		}
		if n := a.home.runningCount(); n > 0 {
			return pad2(n), palette.Becoming
		}
	case pageIssues:
		if n := len(a.home.issues); n > 0 {
			return pad2(n), palette.Idle
		}
	}
	return "", palette.Idle
}

func (a *App) layoutSidebar(gtx C) D {
	th := a.th
	s := &a.nav
	width := gtx.Constraints.Max.X
	height := gtx.Constraints.Max.Y
	a.moveArea(gtx, image.Pt(width, gtx.Dp(64)))

	// Keep each header element at its natural height before centring it.
	headH := gtx.Dp(64)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(width, headH)}
	centre := func(x int, d D, c op.CallOp) {
		place(g, image.Pt(x, (headH-d.Size.Y)/2), c)
	}
	d, c := lift(g, func(gtx C) D { return a.brandMark(gtx, 44) })
	centre(gtx.Dp(10), d, c)
	x := gtx.Dp(10) + d.Size.X + gtx.Dp(3)
	label := g
	label.Constraints.Max.X = max(0, width-x-gtx.Dp(110))
	d, c = lift(label, func(gtx C) D { return txt(gtx, th, semibold(sized(th.T.Row, 23, 30)), th.R.Fg, "Tendril") })
	centre(x, d, c)

	s.refresh.Kind, s.refresh.Small, s.refresh.Icon, s.refresh.Description = kit.PlaqueQuiet, true, icon(iRefresh), "Refresh"
	s.refresh.Busy = a.isBusy("overview")
	if s.refresh.Clicked(gtx) {
		a.refresh(true)
	}
	d, c = lift(g, func(gtx C) D { return s.refresh.Layout(gtx, th) })
	right := width - gtx.Dp(8) - d.Size.X
	centre(right, d, c)

	s.monitor.Kind, s.monitor.Small, s.monitor.Icon, s.monitor.Description = kit.PlaqueQuiet, true, icon(iMonitor), "Open the development monitor"
	if s.monitor.Clicked(gtx) {
		a.openMonitor()
	}
	d, c = lift(g, func(gtx C) D { return s.monitor.Layout(gtx, th) })
	centre(right-d.Size.X, d, c)
	right -= d.Size.X
	d, c = lift(g, func(gtx C) D { return a.collapseButton(gtx) })
	centre(right-d.Size.X, d, c)

	// Reserve the footer before laying out the scrollable navigation.
	line := gtx.Dp(lineH)
	plateH := gtx.Dp(66)
	footY := height - gtx.Dp(6) - 2*line
	plateY := footY - gtx.Dp(10) - plateH
	treeY := headH + gtx.Dp(8)
	tree, call := lift(g, func(gtx C) D {
		gtx.Constraints.Max = image.Pt(width-gtx.Dp(8), max(0, plateY-treeY-gtx.Dp(12)))
		return a.layoutTree(gtx)
	})
	place(gtx, image.Pt(gtx.Dp(4), treeY), call)

	recentY := treeY + tree.Size.Y + gtx.Dp(24)
	available := plateY - recentY - gtx.Dp(12)
	if available >= gtx.Dp(80) {
		st := op.Offset(image.Pt(gtx.Dp(16), recentY)).Push(gtx.Ops)
		g.Constraints = layout.Constraints{Max: image.Pt(width-gtx.Dp(32), available)}
		a.recentSidebar(g)
		st.Pop()
	}

	hairline(gtx, gtx.Dp(12), width-gtx.Dp(12), plateY-gtx.Dp(8), th.R.Line())
	g.Constraints = layout.Exact(image.Pt(width-gtx.Dp(8), line))
	st := op.Offset(image.Pt(gtx.Dp(4), footY)).Push(gtx.Ops)
	a.treeLine(g, pageSettings)
	st.Pop()
	st = op.Offset(image.Pt(gtx.Dp(4), footY+line)).Push(gtx.Ops)
	a.accountLine(g)
	st.Pop()

	g.Constraints = layout.Exact(image.Pt(width-gtx.Dp(20), plateH))
	st = op.Offset(image.Pt(gtx.Dp(10), plateY)).Push(gtx.Ops)
	a.repoPlate(g)
	st.Pop()
	return D{Size: image.Pt(width, height)}
}

// layoutTree draws the numbered lines 00 to 08 and the selection mark.
func (a *App) layoutTree(gtx C) D {
	th := a.th
	s := &a.nav
	width := gtx.Constraints.Max.X
	h := gtx.Dp(lineH)
	n := int(pageSettings)

	if n*h > gtx.Constraints.Max.Y {
		s.list.Axis = layout.Vertical
		s.markInit = false
		return s.list.Layout(gtx, n, func(gtx C, i int) D {
			gtx.Constraints = layout.Exact(image.Pt(width, h))
			if a.page == pageID(i) {
				fillCut(gtx, th, image.Rect(0, 0, width, h), th.Cut.Small, th.R.Select())
			}
			return a.treeLine(gtx, pageID(i))
		})
	}
	// the selection mark travels to the open line
	if a.page < pageSettings {
		target := float32(int(a.page) * h)
		s.mark.Duration = th.Motion.Move
		if !s.markInit {
			s.mark.Duration = 0
			s.markInit = true
		}
		s.mark.Set(gtx, target)
		y := int(s.mark.Value(gtx))
		fillCut(gtx, th, image.Rect(0, y, width, y+h), th.Cut.Small, th.R.Select())
	}
	for i := 0; i < n; i++ {
		st := op.Offset(image.Pt(0, i*h)).Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Exact(image.Pt(width, h))
		a.treeLine(g, pageID(i))
		st.Pop()
	}
	return D{Size: image.Pt(width, n*h)}
}

func (a *App) treeLine(gtx C, p pageID) D {
	th := a.th
	click := &a.nav.lines[p]
	if click.Clicked(gtx) {
		a.goTo(p)
	}
	size := gtx.Constraints.Max
	selected := a.page == p
	return click.Layout(gtx, func(gtx C) D {
		r := image.Rect(0, 0, size.X, size.Y)
		if !selected {
			hoverWash(gtx, th, r, click)
		} else if p == pageSettings {
			fillCut(gtx, th, r, th.Cut.Small, th.R.Select())
		}
		ink, glyphInk := th.R.Fg2, th.R.Fg3
		if selected {
			ink, glyphInk = th.R.OnContainer, th.R.Sel
		} else if click.Hovered() {
			ink = th.R.Fg
		}
		mid := size.Y / 2
		x := gtx.Dp(14)
		d, c := lift(gtx, func(gtx C) D {
			if p == pageTerminal {
				return glyph(gtx, iTerminal, 18, glyphInk)
			}
			return octicon(gtx, [pageCount]string{"home", "repo", "file-diff", "history", "git-branch", "git-pull-request", "workflow", "issue-opened", "tag", "code", "", "gear"}[p], 18, glyphInk)
		})
		place(gtx, image.Pt(x, mid-d.Size.Y/2), c)
		x += d.Size.X + gtx.Dp(14)
		right := size.X - gtx.Dp(14)
		count, tone := a.lineCount(p)
		if count != "" && tone != palette.Idle {
			d, c = lift(gtx, func(gtx C) D { return txt(gtx, th, th.T.MonoSm, mineral(th, tone), strings.TrimLeft(count, "0")) })
			right -= d.Size.X
			place(gtx, image.Pt(right, mid-d.Size.Y/2), c)
			right -= gtx.Dp(10)
		}
		if a.look.Gloss {
			d, c = lift(gtx, func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg3, pages[p].gloss) })
			right -= d.Size.X
			place(gtx, image.Pt(right, mid-d.Size.Y/2), c)
			right -= gtx.Dp(8)
		}
		g := gtx
		g.Constraints = layout.Constraints{Max: image.Pt(max(0, right-x), size.Y)}
		d, c = lift(g, func(gtx C) D { return txt(gtx, th, th.T.Row, ink, pages[p].name) })
		place(gtx, image.Pt(x, mid-d.Size.Y/2), c)
		return D{Size: size}
	})
}

func (a *App) recentSidebar(gtx C) D {
	th := a.th
	repos := a.home.overview.Repos
	n := min(len(repos), 3, max(0, (gtx.Constraints.Max.Y-gtx.Dp(30))/max(1, gtx.Dp(34))))
	if n == 0 {
		return D{}
	}
	children := []layout.FlexChild{
		rigid(func(gtx C) D { return txt(gtx, th, th.T.Label, th.R.Fg3, "Recent repositories") }),
		vgap(8),
	}
	for _, repo := range repos[:n] {
		repo := repo
		children = append(children, rigid(func(gtx C) D {
			click := a.home.click("sidebar:" + repo.Slug)
			if click.Clicked(gtx) {
				a.repos.openSlug(a, repo.Slug)
			}
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return listRow(gtx, th, click, false, func(gtx C) D {
				return row(gtx, rigid(func(gtx C) D { return glyph(gtx, iFolder, 14, th.R.Fg3) }), hgap(9),
					flexed(func(gtx C) D {
						_, name, ok := strings.Cut(repo.Slug, "/")
						if !ok {
							name = repo.Slug
						}
						return txt(gtx, th, th.T.Detail, th.R.Fg2, name)
					}))
			})
		}))
	}
	return col(gtx, children...)
}

// accountLine shows who is signed in and whether GitHub is reachable.
func (a *App) accountLine(gtx C) D {
	th := a.th
	click := &a.nav.account
	if click.Clicked(gtx) {
		a.prefs.section = prefAccount
		a.goTo(pageSettings)
	}
	size := gtx.Constraints.Max
	return click.Layout(gtx, func(gtx C) D {
		hoverWash(gtx, th, image.Rect(0, 0, size.X, size.Y), click)
		mid := size.Y / 2
		x := gtx.Dp(8)
		login := a.session.login
		word, tone := "Signed out", palette.Attention
		switch {
		case !a.session.checked:
			word, tone = "Checking", palette.Becoming
		case a.session.noCLI:
			word, tone = "Needs gh", palette.Failed
		case a.session.expired:
			word, tone = "Expired", palette.Failed
		case a.session.signedIn() && a.gh.Offline():
			word, tone = "Offline", palette.Attention
		case a.session.signedIn():
			word, tone = "Connected", palette.Alive
		}
		av := gtx.Dp(20)
		st := op.Offset(image.Pt(x, mid-av/2)).Push(gtx.Ops)
		a.avatar(gtx, a.session.viewer.AvatarURL, login, 20)
		st.Pop()
		x += av + gtx.Dp(10)
		name := login
		if name == "" {
			name = "Sign in"
		}
		d, c := lift(gtx, func(gtx C) D { return txt(gtx, th, th.T.Label, th.R.Fg, name) })
		place(gtx, image.Pt(x, mid-d.Size.Y/2), c)
		d, c = lift(gtx, claimW(th, tone, word))
		place(gtx, image.Pt(size.X-gtx.Dp(10)-d.Size.X, mid-d.Size.Y/2), c)
		return D{Size: size}
	})
}

// brandMark draws the Tendril branch symbol in the current foreground colour.
func (a *App) brandMark(gtx C, size int) D {
	px := gtx.Dp(unitDp(size))
	scale := float32(px) / 128
	pt := func(x, y float32) f32.Point { return f32.Pt(x*scale, y*scale) }
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(pt(34, 38))
	p.LineTo(pt(34, 90))
	p.MoveTo(pt(94, 38))
	p.LineTo(pt(94, 47))
	p.CubeTo(pt(94, 73), pt(34, 58), pt(34, 85))
	for _, c := range [][2]float32{{34, 28}, {94, 28}, {34, 100}} {
		x, y := c[0], c[1]
		const k = 5.5228475
		p.MoveTo(pt(x+10, y))
		p.CubeTo(pt(x+10, y+k), pt(x+k, y+10), pt(x, y+10))
		p.CubeTo(pt(x-k, y+10), pt(x-10, y+k), pt(x-10, y))
		p.CubeTo(pt(x-10, y-k), pt(x-k, y-10), pt(x, y-10))
		p.CubeTo(pt(x+k, y-10), pt(x+10, y-k), pt(x+10, y))
		p.Close()
	}
	paint.FillShape(gtx.Ops, a.th.R.Fg, clip.Stroke{Path: p.End(), Width: 10 * scale}.Op())
	return D{Size: image.Pt(px, px)}
}

// activityMap is the sidebar's contribution map: the last weeks, one
// square a day, shaded by GitHub's own quartiles, with the year's figures.
func (a *App) activityMap(gtx C) D {
	th := a.th
	size := gtx.Constraints.Max
	days := a.home.overview.Calendar
	top := 0
	// figures line
	figures := "Recent contributions"
	d, c := lift(gtx, func(gtx C) D { return txt(gtx, th, th.T.Label, th.R.Fg2, figures) })
	place(gtx, image.Pt(0, top), c)
	if a.look.Gloss {
		d2, c2 := lift(gtx, func(gtx C) D { return txt(gtx, th, sized(th.T.Caption, 11, 14), th.R.Fg3, "活動") })
		place(gtx, image.Pt(size.X-d2.Size.X, top), c2)
	}
	top += d.Size.Y + gtx.Dp(8)

	cell, gap := gtx.Dp(9), gtx.Dp(2)
	weeks := (size.X + gap) / (cell + gap)
	if len(days) == 0 {
		// an empty map, so the place keeps its shape while it loads
		for w := 0; w < weeks; w++ {
			for d := 0; d < 7; d++ {
				x, y := w*(cell+gap), top+gtx.Dp(12)+d*(cell+gap)
				square(gtx, image.Rect(x, y, x+cell, y+cell), th.R.Line())
			}
		}
		return D{Size: size}
	}
	// align so the last column is the current week
	last := len(days) - 1
	lastDow := int(days[last].Date.Weekday())
	start := last - lastDow - (weeks-1)*7
	monthY := top
	top += gtx.Dp(12)
	prevMonth := -1
	for w := 0; w < weeks; w++ {
		for d := 0; d < 7; d++ {
			i := start + w*7 + d
			x, y := w*(cell+gap), top+d*(cell+gap)
			r := image.Rect(x, y, x+cell, y+cell)
			if i < 0 || i > last {
				continue
			}
			day := days[i]
			if d == 0 && int(day.Date.Month()) != prevMonth {
				prevMonth = int(day.Date.Month())
				if w < weeks-1 {
					m := strings.ToUpper(day.Date.Format("Jan"))[:1]
					d3, c3 := lift(gtx, func(gtx C) D { return txt(gtx, th, monoStyle(th, 8, 12), th.R.Fg3, m) })
					_ = d3
					place(gtx, image.Pt(x, monthY), c3)
				}
			}
			square(gtx, r, levelInk(a, day.Level))
		}
	}
	y := top + 7*(cell+gap) + gtx.Dp(6)
	streak, _ := a.home.streaks()
	summary := fmt.Sprintf("%s this year · %d-day streak", thousands(a.home.overview.Contributions), streak)
	_, c = lift(gtx, func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg3, summary) })
	place(gtx, image.Pt(0, y), c)
	return D{Size: size}
}

// levelInk shades a contribution level with the accent.
func levelInk(a *App, level int) color4 {
	th := a.th
	switch level {
	case 0:
		return th.R.Line()
	case 1:
		return palette.SRGBAlpha(th.R.Sel, th.R.Ground, 0.30)
	case 2:
		return palette.SRGBAlpha(th.R.Sel, th.R.Ground, 0.52)
	case 3:
		return palette.SRGBAlpha(th.R.Sel, th.R.Ground, 0.76)
	}
	return th.R.Sel
}

// repoPlate is the open repository under the head: its name, branch and
// how it stands against its upstream. A click opens the repository picker.
func (a *App) repoPlate(gtx C) D {
	th := a.th
	s := &a.nav
	if s.plate.Clicked(gtx) {
		s.picker.open(a)
	}
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(66))
	gtx.Constraints = layout.Exact(size)
	return s.plate.Layout(gtx, func(gtx C) D {
		r := image.Rectangle{Max: size}
		bg := th.R.Field
		if s.plate.Hovered() {
			bg = palette.Mix(bg, th.R.Fg, 0.05)
		}
		kit.FieldSurface(gtx, th, r, gtx.Dp(th.Cut.Mid), bg, 0, false)
		d, c := lift(gtx, func(gtx C) D { return glyph(gtx, iFolder, 20, th.R.Sel) })
		place(gtx, image.Pt(gtx.Dp(12), (size.Y-d.Size.Y)/2), c)
		d, c = lift(gtx, func(gtx C) D { return glyph(gtx, iUnfold, 16, th.R.Fg3) })
		place(gtx, image.Pt(size.X-gtx.Dp(12)-d.Size.X, (size.Y-d.Size.Y)/2), c)
		name, branch := "Open repository", "Choose or clone"
		if a.repo != nil {
			name = a.repo.name()
			st := a.repo.status
			branch = st.Head
			if st.Detached() {
				branch = "Detached at " + short(st.Oid)
			}
			if branch == "" {
				branch = "No commits yet"
			}
			if st.Ahead > 0 || st.Behind > 0 {
				branch += fmt.Sprintf("  ↑%d ↓%d", st.Ahead, st.Behind)
			}
		}
		x := gtx.Dp(44)
		textWidth := max(0, size.X-x-gtx.Dp(38))
		g := gtx
		g.Constraints = layout.Constraints{Max: image.Pt(textWidth, size.Y)}
		d, c = lift(g, func(gtx C) D {
			return col(gtx,
				rigid(func(gtx C) D { return txt(gtx, th, semibold(th.T.Label), th.R.Fg, name) }),
				vgap(4),
				rigid(func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg2, branch) }),
			)
		})
		defer clip.Rect{Min: image.Pt(x, 0), Max: image.Pt(x+textWidth, size.Y)}.Push(gtx.Ops).Pop()
		place(gtx, image.Pt(x, (size.Y-d.Size.Y)/2), c)
		return D{Size: size}
	})
}

// aheadBehind writes ↑2 ↓1 in mono, empty when level.
func (a *App) aheadBehind(gtx C, ahead, behind int) D {
	th := a.th
	if ahead == 0 && behind == 0 {
		return D{}
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		rigid(func(gtx C) D {
			if ahead == 0 {
				return D{}
			}
			return txt(gtx, th, monoStyle(th, 10, 14), th.R.Sel, fmt.Sprintf("↑%d", ahead))
		}),
		hgap(4),
		rigid(func(gtx C) D {
			if behind == 0 {
				return D{}
			}
			return txt(gtx, th, monoStyle(th, 10, 14), th.R.Amber, fmt.Sprintf("↓%d", behind))
		}),
	)
}

// diamond draws a small rotated square, a graph marker.
func diamond(gtx C, center image.Point, r int, ink color4) {
	var p clip.Path
	p.Begin(gtx.Ops)
	c := f32.Pt(float32(center.X), float32(center.Y))
	fr := float32(r)
	p.MoveTo(c.Add(f32.Pt(0, -fr)))
	p.LineTo(c.Add(f32.Pt(fr, 0)))
	p.LineTo(c.Add(f32.Pt(0, fr)))
	p.LineTo(c.Add(f32.Pt(-fr, 0)))
	p.Close()
	paint.FillShape(gtx.Ops, ink, clip.Outline{Path: p.End()}.Op())
}

func unitDp(n int) unit.Dp { return unit.Dp(n) }

var _ = time.Second
