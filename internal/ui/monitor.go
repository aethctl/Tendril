package ui

import (
	"fmt"
	"image"
	"os"
	"os/exec"
	"syscall"

	"gioui.org/layout"

	"github.com/aethctl/tendril/internal/gh"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

// monitorPage is the compact development monitor: a narrow window that
// keeps builds, reviews, pull requests, working trees and the week's
// contributions in view while you work elsewhere.
type monitorPage struct {
	list    scroller
	clicks  map[string]*kit.Click
	full    kit.IconPlaque
	refresh kit.IconPlaque
}

func (m *monitorPage) click(k string) *kit.Click {
	return clickIn(&m.clicks, k)
}

func (m *monitorPage) layout(gtx C, a *App) D {
	th := a.th
	size := gtx.Constraints.Max
	planes := th.Planes()
	gap := gtx.Dp(6)
	pane := image.Rect(gap, gap, size.X-gap, size.Y-gap)
	fillCut(gtx, th, pane, th.Cut.Large, planes.Pane)
	if planes.PaneStroke.A > 0 {
		strokeCut(gtx, th, pane, th.Cut.Large, planes.PaneStroke)
	}
	st := opOffset(gtx, pane.Min)
	g := gtx
	g.Constraints = layout.Exact(pane.Size())
	a.moveArea(g, image.Pt(pane.Dx(), gtx.Dp(44)))
	if !a.session.checked {
		a.layoutWaiting(g, "Checking your GitHub sign-in")
		st.Pop()
		return D{Size: size}
	}
	if !a.session.signedIn() {
		a.signin.layout(g, a)
		st.Pop()
		return D{Size: size}
	}
	sections := []W{
		func(gtx C) D { return m.head(gtx, a) },
		func(gtx C) D { return m.builds(gtx, a) },
		func(gtx C) D { return m.pulls(gtx, a) },
		func(gtx C) D { return m.trees(gtx, a) },
		func(gtx C) D { return m.week(gtx, a) },
	}
	layout.Inset{Left: 16, Right: 12, Top: 8, Bottom: 8}.Layout(g, func(gtx C) D {
		return m.list.layout(gtx, th, len(sections), func(gtx C, i int) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return sections[i](gtx)
		})
	})
	st.Pop()
	return D{Size: size}
}

func (m *monitorPage) head(gtx C, a *App) D {
	th := a.th
	m.full.Kind, m.full.Small, m.full.Icon, m.full.Description = kit.PlaqueQuiet, true, icon(iOpen), "Open the full window"
	m.refresh.Kind, m.refresh.Small, m.refresh.Icon, m.refresh.Description = kit.PlaqueQuiet, true, icon(iRefresh), "Refresh"
	m.refresh.Busy = a.isBusy("overview")
	if m.full.Clicked(gtx) {
		if exe, err := os.Executable(); err == nil {
			cmd := exec.Command(exe)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			if cmd.Start() == nil {
				go cmd.Wait()
			}
		}
	}
	if m.refresh.Clicked(gtx) {
		a.refresh(true)
	}
	failing, running := a.home.failingCount(), a.home.runningCount()
	tone, word := palette.Alive, "All green"
	switch {
	case failing > 0:
		tone, word = palette.Failed, plural(failing, "failing", "failing")
	case running > 0:
		tone, word = palette.Becoming, plural(running, "running", "running")
	}
	return layout.Inset{Bottom: 13}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			rigid(func(gtx C) D { return a.brandMark(gtx, 20) }),
			hgap(10),
			rigid(func(gtx C) D { return caps(gtx, th, th.T.Group, th.R.Fg2, 1.6, "Monitor") }),
			hgap(10),
			rigid(claimW(th, tone, word)),
			flexed(func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
			rigid(func(gtx C) D { return m.refresh.Layout(gtx, th) }),
			rigid(func(gtx C) D { return m.full.Layout(gtx, th) }),
			rigid(a.windowControls),
		)
	})
}

func (m *monitorPage) section(gtx C, a *App, title string, n int, empty string, item func(C, int) D) D {
	th := a.th
	return layout.Inset{Bottom: 21}.Layout(gtx, func(gtx C) D {
		children := []layout.FlexChild{
			rigid(func(gtx C) D { return smallHead(gtx, th, title, n) }),
			vgap(6),
		}
		if n == 0 {
			children = append(children, rigid(func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg3, empty) }))
		}
		for i := 0; i < n; i++ {
			i := i
			children = append(children, rigid(func(gtx C) D { return item(gtx, i) }))
		}
		return col(gtx, children...)
	})
}

// builds shows what runs now and what fails, most urgent first.
func (m *monitorPage) builds(gtx C, a *App) D {
	th := a.th
	var shown []gh.Run
	for _, r := range a.home.runs {
		if r.Active() {
			shown = append(shown, r)
		}
	}
	for _, r := range latestRuns(a.home.runs) {
		if r.Failed() {
			shown = append(shown, r)
		}
	}
	if len(shown) > 6 {
		shown = shown[:6]
	}
	return m.section(gtx, a, "Builds", len(shown), "Nothing running, nothing failing.", func(gtx C, i int) D {
		r := shown[i]
		c := m.click(fmt.Sprint("run", r.ID))
		if c.Clicked(gtx) {
			openURL(a, r.HTMLURL)
		}
		tone, word := runTone(r)
		return listRow(gtx, th, c, false, func(gtx C) D {
			return col(gtx,
				rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						rigid(func(gtx C) D { return kit.Flake(gtx, th, tone, 1, 9) }),
						hgap(8),
						flexed(func(gtx C) D { return txt(gtx, th, th.T.Label, th.R.Fg, r.Name+" · "+r.HeadBranch) }),
						rigid(func(gtx C) D { return txt(gtx, th, monoStyle(th, 10, 14), mineral(th, tone), word) }),
					)
				}),
				rigid(func(gtx C) D {
					return layout.Inset{Left: 17}.Layout(gtx, func(gtx C) D {
						return txt(gtx, th, th.T.Caption, th.R.Fg3, r.Repository.FullName+" · "+duration(r.Duration(gtx.Now)))
					})
				}),
				rigid(func(gtx C) D {
					if !r.Active() {
						return D{}
					}
					bp := kit.BladeProgress{Fraction: -1, Active: true}
					return layout.Inset{Top: 4, Left: 17}.Layout(gtx, func(gtx C) D { return bp.Layout(gtx, th) })
				}),
			)
		})
	})
}

func (m *monitorPage) pulls(gtx C, a *App) D {
	th := a.th
	all := append(append([]gh.PullSummary{}, a.home.reviews...), a.home.mine...)
	if len(all) > 6 {
		all = all[:6]
	}
	return m.section(gtx, a, "Pull requests", len(all), "No open pull requests and no reviews asked.", func(gtx C, i int) D {
		p := all[i]
		c := m.click(fmt.Sprint("pr", p.Repo, p.Number))
		if c.Clicked(gtx) {
			openURL(a, fmt.Sprintf("https://github.com/%s/pull/%d", p.Repo, p.Number))
		}
		tone, word := pullClaim(p)
		if i < len(a.home.reviews) {
			tone, word = palette.Attention, "Review"
		}
		return listRow(gtx, th, c, false, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				flexed(func(gtx C) D {
					return col(gtx,
						rigid(func(gtx C) D { return txt(gtx, th, th.T.Label, th.R.Fg, p.Title) }),
						rigid(func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg3, fmt.Sprintf("%s #%d", p.Repo, p.Number)) }),
					)
				}),
				hgap(8),
				rigid(claimW(th, tone, word)),
			)
		})
	})
}

func (m *monitorPage) trees(gtx C, a *App) D {
	th := a.th
	var dirty []localTree
	for _, t := range a.home.local {
		if t.status.Dirty() || t.status.Ahead > 0 || t.status.Behind > 0 {
			dirty = append(dirty, t)
		}
	}
	return m.section(gtx, a, "Working trees", len(dirty), "Every local repository is clean and in step.", func(gtx C, i int) D {
		t := dirty[i]
		c := m.click("tree" + t.path)
		if c.Clicked(gtx) {
			a.openTerminal(t.path)
		}
		return listRow(gtx, th, c, false, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				flexed(func(gtx C) D { return txt(gtx, th, th.T.Label, th.R.Fg, baseName(t.path)) }),
				rigid(func(gtx C) D { return a.aheadBehind(gtx, t.status.Ahead, t.status.Behind) }),
				hgap(8),
				rigid(func(gtx C) D {
					if !t.status.Dirty() {
						return D{}
					}
					return txt(gtx, th, monoStyle(th, 10, 14), th.R.Amber, plural(len(t.status.Changes), "change", "changes"))
				}),
			)
		})
	})
}

// week is the last twelve weeks of contributions, sized to the window.
func (m *monitorPage) week(gtx C, a *App) D {
	th := a.th
	return layout.Inset{Bottom: 13}.Layout(gtx, func(gtx C) D {
		return col(gtx,
			rigid(func(gtx C) D { return smallHead(gtx, th, "Contributions", a.home.overview.Contributions) }),
			vgap(8),
			rigid(func(gtx C) D {
				gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(136)))
				return a.activityMap(gtx)
			}),
		)
	})
}
