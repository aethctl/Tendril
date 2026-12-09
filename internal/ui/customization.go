package ui

import (
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"image"
)

var schemeNames = [9]string{"Default", "Catppuccin", "Gruvbox", "Rosé Pine", "Nord", "Tokyo Night", "Kanagawa", "Dracula", "Monochrome"}
var schemeIDs = [9]string{"", "catppuccin", "gruvbox", "rose-pine", "nord", "tokyo-night", "kanagawa", "dracula", "monochrome"}

func (p *settingsPage) schemeRow(gtx C, a *App) D {
	th := a.th
	children := []layout.FlexChild{rigid(func(g C) D { return txt(g, th, th.T.Row, th.R.Fg, "Colour scheme") }), vgap(5), rigid(func(g C) D {
		return para(g, th, th.T.Detail, th.R.Fg2, 2, "Independent of interface style. Default follows the palette source.")
	}), vgap(8)}
	for i := 0; i < 9; i += 3 {
		start := i
		children = append(children, rigid(func(g C) D {
			var cells []layout.FlexChild
			for j := start; j < start+3; j++ {
				idx := j
				cells = append(cells, flexed(func(g C) D {
					b := &p.schemeButtons[idx]
					b.Label = schemeNames[idx]
					b.Small = true
					b.Kind = kit.PlaqueQuiet
					if a.settings.Appearance.Scheme == schemeIDs[idx] {
						b.Kind = kit.PlaqueGold
					}
					if b.Clicked(g) {
						a.settings.Appearance.Scheme = schemeIDs[idx]
						a.saveSettings()
					}
					return b.Layout(g, th)
				}))
			}
			return row(g, cells...)
		}), vgap(4))
	}
	return col(gtx, children...)
}

func (a *App) collapseButton(gtx C) D {
	b := &a.nav.collapse
	b.Small, b.Kind = true, kit.PlaqueQuiet
	b.Icon, b.Description = icon(iArrowBack), "Collapse sidebar"
	if a.settings.SidebarCollapsed {
		b.Icon, b.Description = icon(iArrowFwd), "Expand sidebar"
	}
	if b.Clicked(gtx) {
		a.settings.SidebarCollapsed = !a.settings.SidebarCollapsed
		a.saveSettings()
	}
	return b.Layout(gtx, a.th)
}
func (a *App) layoutRail(gtx C) D {
	th := a.th
	size := gtx.Constraints.Max
	at := func(y int, w W) {
		g := gtx
		g.Constraints = layout.Constraints{Max: image.Pt(size.X, gtx.Dp(40))}
		d, c := lift(g, w)
		place(gtx, image.Pt((size.X-d.Size.X)/2, y), c)
	}
	at(gtx.Dp(6), func(g C) D { return a.brandMark(g, 40) })
	at(gtx.Dp(48), a.collapseButton)
	bottom := size.Y - gtx.Dp(8)
	draw := func(g C, p pageID) D {
		click := &a.nav.lines[p]
		if click.Clicked(g) {
			a.goTo(p)
		}
		return click.Layout(g, func(g C) D {
			semantic.Button.Add(g.Ops)
			semantic.DescriptionOp(pages[p].name).Add(g.Ops)
			if p == a.page {
				fillCut(g, th, image.Rectangle{Max: g.Constraints.Max}, th.Cut.Small, th.R.Select())
			}
			return layout.Center.Layout(g, func(g C) D {
				ink := th.R.Fg2
				if p == a.page {
					ink = th.R.Sel
				}
				if p == pageTerminal {
					return glyph(g, iTerminal, 20, ink)
				}
				return octicon(g, [pageCount]string{"home", "repo", "file-diff", "history", "git-branch", "git-pull-request", "workflow", "issue-opened", "tag", "code", "", "gear"}[p], 20, ink)
			})
		})
	}
	g := gtx
	top := gtx.Dp(88)
	g.Constraints = layout.Exact(image.Pt(size.X, max(0, bottom-gtx.Dp(84)-top)))
	a.nav.railList.Axis = layout.Vertical
	st := op.Offset(image.Pt(0, top)).Push(gtx.Ops)
	a.nav.railList.Layout(g, int(pageSettings), func(g C, i int) D {
		g.Constraints = layout.Exact(image.Pt(size.X, gtx.Dp(36)))
		return draw(g, pageID(i))
	})
	st.Pop()
	st = op.Offset(image.Pt(0, bottom-gtx.Dp(36))).Push(gtx.Ops)
	g.Constraints = layout.Exact(image.Pt(size.X, gtx.Dp(36)))
	draw(g, pageSettings)
	st.Pop()

	at(bottom-gtx.Dp(78), func(g C) D {
		b := &a.nav.railRepo
		b.Kind, b.Small, b.Icon, b.Description = kit.PlaqueQuiet, true, icon(iFolder), "Choose repository"
		if b.Clicked(g) {
			a.nav.picker.open(a)
		}
		return b.Layout(g, th)
	})
	return D{Size: size}
}
