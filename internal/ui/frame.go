package ui

import (
	"fmt"
	"image"

	"gioui.org/layout"
	"gioui.org/op"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/design"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

// layoutFrame draws the Hub's frame: the sidebar tree on the paper, the
// page pane beside it, cut 8 and drawn by its hairline, with the masthead
// over the stage.
func (a *App) layoutFrame(gtx C) {
	th := a.th
	size := gtx.Constraints.Max
	side := gtx.Dp(sideWidth)
	if a.settings.SidebarCollapsed {
		side = gtx.Dp(56)
	}

	g := gtx
	g.Constraints = layout.Exact(image.Pt(side, size.Y))
	fillRect(g, image.Rect(0, 0, side, size.Y), th.Planes().Side)
	if a.settings.SidebarCollapsed {
		a.layoutRail(g)
	} else {
		a.layoutSidebar(g)
	}

	// the pane
	gap := gtx.Dp(8)
	pane := image.Rect(side, gap, size.X-gap, size.Y-gap)
	planes := th.Planes()
	fillCut(gtx, th, pane, th.Cut.Large, planes.Pane)
	if planes.PaneStroke.A > 0 {
		strokeCut(gtx, th, pane, th.Cut.Large, planes.PaneStroke)
	}
	st := op.Offset(pane.Min).Push(gtx.Ops)
	clipSt := clipRect(gtx, image.Rectangle{Max: pane.Size()})
	g = gtx
	g.Constraints = layout.Exact(pane.Size())
	quiet := *th
	quiet.R.Fg = palette.Mix(th.R.Ground, th.R.Fg, 0.12)
	if th.Design == design.Lithic {
		kit.RegistrationSheet(g, &quiet)
	}

	a.moveArea(g, image.Pt(pane.Dx(), gtx.Dp(48)))
	controls, cc := lift(g, a.windowControls)
	place(g, image.Pt(pane.Dx()-controls.Size.X-gtx.Dp(10), gtx.Dp(8)), cc)
	header := g
	header.Constraints = layout.Exact(image.Pt(max(0, pane.Dx()-controls.Size.X-gtx.Dp(48)), gtx.Dp(44)))
	ms := op.Offset(image.Pt(gtx.Dp(24), gtx.Dp(4))).Push(g.Ops)
	d, c := lift(header, func(gtx C) D { return txt(gtx, th, semibold(th.T.Row), th.R.Fg, a.where()) })
	place(header, image.Pt(0, (header.Constraints.Max.Y-d.Size.Y)/2), c)
	ms.Pop()

	// the stage
	top := gtx.Dp(48)
	stage := image.Rect(0, top, pane.Dx(), pane.Dy()-gtx.Dp(1))
	ss := op.Offset(stage.Min).Push(g.Ops)
	sc := clipRect(g, image.Rectangle{Max: stage.Size()})
	sg := g
	sg.Constraints = layout.Exact(stage.Size())
	a.layoutPage(sg)
	sc.Pop()
	ss.Pop()
	clipSt.Pop()
	st.Pop()
}

// where is the masthead's place line.
func (a *App) where() string {
	name := pages[a.page].name
	switch a.page {
	case pageChanges, pageHistory, pageBranches:
		if a.repo != nil {
			return name + "  /  " + a.repo.name()
		}
	case pagePulls, pageActions, pageIssues, pageReleases:
		if scope := a.scopeSlug(); scope != "" {
			return name + "  /  " + scope
		}
	}
	return name
}

// facts are the masthead's right-hand figures.
func (a *App) facts() []string {
	var f []string
	if a.repo != nil && a.repo.loaded {
		st := a.repo.status
		b := st.Head
		if b == "" {
			b = short(st.Oid)
		}
		if b != "" {
			f = append(f, b)
		}
		if st.Ahead > 0 || st.Behind > 0 {
			f = append(f, fmt.Sprintf("+%d -%d", st.Ahead, st.Behind))
		}
	}
	if r := a.gh.Rate(); r.Known {
		f = append(f, fmt.Sprintf("API %s", thousands(r.Remaining)))
	}
	if a.gh.Offline() {
		f = append(f, "OFFLINE")
	}
	return f
}

// readProgress is how far the page is read, for the masthead's marker.
func (a *App) readProgress() float32 {
	if l := a.pageList(); l != nil {
		p := l.Position
		if p.Length > 0 {
			view := float32(p.Offset + p.First*0)
			_ = view
			return min(1, max(0, float32(p.Offset+p.OffsetLast)/float32(max(1, p.Length))))
		}
	}
	return -1
}

func (a *App) pageList() *layout.List {
	switch a.page {
	case pageHome:
		return &a.home.list
	case pageSettings:
		return &a.prefs.list
	}
	return nil
}

func (a *App) layoutPage(gtx C) D {
	if !a.session.checked && a.page != pageSettings && a.page != pageTerminal {
		return a.layoutWaiting(gtx, "Checking your GitHub sign-in")
	}
	if !a.session.signedIn() && a.needsGitHub(a.page) {
		return a.signin.layout(gtx, a)
	}
	switch a.page {
	case pageHome:
		return a.home.layout(gtx, a)
	case pageRepos:
		return a.repos.layout(gtx, a)
	case pageChanges:
		return a.changes.layout(gtx, a)
	case pageHistory:
		return a.history.layout(gtx, a)
	case pageBranches:
		return a.branches.layout(gtx, a)
	case pagePulls:
		return a.pulls.layout(gtx, a)
	case pageActions:
		return a.actions.layout(gtx, a)
	case pageIssues:
		return a.issues.layout(gtx, a)
	case pageReleases:
		return a.releases.layout(gtx, a)
	case pageEditor:
		return a.editor.layout(gtx, a)
	case pageTerminal:
		return a.terminal.layout(gtx, a)
	case pageSettings:
		return a.prefs.layout(gtx, a)
	}
	return D{}
}

// needsGitHub reports whether a page cannot work without a signed-in account.
func (a *App) needsGitHub(p pageID) bool {
	switch p {
	case pageHome, pagePulls, pageActions, pageIssues, pageReleases:
		return true
	case pageRepos:
		return a.repo == nil
	}
	return false
}

// layoutWaiting is a quiet working seal with a sentence.
func (a *App) layoutWaiting(gtx C, s string) D {
	th := a.th
	w := kit.Working{Active: true}
	return layout.Center.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			rigid(func(gtx C) D { return w.Layout(gtx, th) }),
			vgap(13),
			rigid(func(gtx C) D { return txt(gtx, th, th.T.Detail, th.R.Fg2, s) }),
		)
	})
}

// setScope makes slug the repository the GitHub pages show.
func (a *App) setScope(slug string) {
	a.remote = slug
	a.pulls.scopeChanged(a)
	a.actions.scopeChanged(a)
	a.issues.scopeChanged(a)
	a.releases.scopeChanged(a)
}

// scopeSlug is the GitHub repository the repository-scoped pages show.
func (a *App) scopeSlug() string {
	if a.remote != "" {
		return a.remote
	}
	if a.repo != nil {
		return a.repo.slug
	}
	return ""
}

// sheetInsets are the page's insets in the stage: 28 left, 4 right.
var sheetInsets = layout.Inset{Left: 28, Right: 18, Top: 8}
