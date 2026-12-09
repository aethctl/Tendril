package ui

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/aethctl/tendril/internal/desktop"
	"github.com/aethctl/tendril/internal/store"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
)

// confirmation is the one protected question on screen. Everything that
// loses work, publishes, deletes or cannot be undone passes through it.
type confirmation struct {
	box    kit.Confirm
	title  string
	body   string
	action string
	typed  string // a name to type before the action is enabled
	onYes  func()
}

// ask raises a confirmation. danger paints the action as destructive.
func (a *App) ask(title, body, action string, danger bool, typed string, onYes func()) {
	a.confirm = confirmation{title: title, body: body, action: action, typed: typed, onYes: onYes}
	a.confirm.box.Danger = danger
	a.confirm.box.Dialog.Open = true
	a.confirm.box.Dialog.Width = 520
	a.confirm.box.SetConfirmationText("")
}

// modal is a dialog a page opens over everything.
type modal interface {
	layout(gtx C, a *App) (open bool)
}

var current modal

func (a *App) openModal(m modal) { current = m }

func (a *App) layoutOverlays(gtx C) {
	th := a.th
	if current != nil {
		if !current.layout(gtx, a) {
			current = nil
		}
	}
	if a.nav.picker.dialog.Open || a.nav.picker.closing {
		a.nav.picker.layout(gtx, a)
	}
	if a.confirm.box.Dialog.Open || a.confirm.onYes != nil {
		if a.confirm.box.Layout(gtx, th, a.confirm.title, a.confirm.body, a.confirm.action, a.confirm.typed) {
			fn := a.confirm.onYes
			a.confirm.onYes = nil
			if fn != nil {
				fn()
			}
		}
		if a.confirm.box.Closed() {
			a.confirm.onYes = nil
		}
	}
	// placards at the foot of the pane
	g := gtx
	side := gtx.Dp(sideWidth)
	if a.settings.SidebarCollapsed {
		side = gtx.Dp(56)
	}
	if a.opts.Monitor {
		side = 0
	}
	g.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X-side-gtx.Dp(16), gtx.Constraints.Max.Y-gtx.Dp(16)))
	st := placeOffset(g, image.Pt(side+gtx.Dp(8), gtx.Dp(8)))
	a.placard.Layout(g, th)
	if id, ok := a.placard.Action(g); ok {
		if fn := a.undo[id]; fn != nil {
			fn()
		}
		delete(a.undo, id)
		a.placard.Dismiss(id)
	}
	st.Pop()
}

// formField is one labelled field of a form dialog.
type formField struct {
	kit.TextField
	multi *widget.Editor // a multi-line editor instead of the single line
	lines int
}

// repoPicker chooses the open repository: recent ones, a folder, or clone.
type repoPicker struct {
	dialog   kit.Dialog
	closing  bool
	search   kit.Search
	path     kit.TextField
	openPath kit.Plaque
	browse   kit.Plaque
	clone    kit.Plaque
	cancel   kit.Plaque
	list     scroller
	rows     []kit.Click
	repos    []store.LocalRepo
	loadedAt time.Time
}

func (p *repoPicker) open(a *App) {
	p.dialog.Open = true
	p.dialog.Width = 560
	p.search.Placeholder = "Find a repository"
	p.path.Label = "Folder"
	p.path.Placeholder = "~/Projects/something"
	p.path.Mono = true
	a.task("picker", func(ctx context.Context) (func(), error) {
		list, err := a.store.LocalRepos(ctx)
		return func() { p.repos, p.loadedAt = list, time.Now() }, err
	})
}

func (p *repoPicker) layout(gtx C, a *App) {
	th := a.th
	p.openPath.Kind, p.openPath.Label, p.openPath.Small = kit.PlaqueLine, "Open folder", true
	p.browse.Kind, p.browse.Label, p.browse.Small = kit.PlaqueQuiet, "Browse", true
	p.clone.Kind, p.clone.Label = kit.PlaqueQuiet, "Clone a repository"
	p.cancel.Kind, p.cancel.Label = kit.PlaqueQuiet, "Close"
	if p.cancel.Clicked(gtx) {
		p.dialog.Dismiss(gtx)
	}
	if p.clone.Clicked(gtx) {
		p.dialog.Dismiss(gtx)
		a.goTo(pageRepos)
	}
	if p.browse.Clicked(gtx) {
		go func() {
			if dir, err := pickFolder(a.ctx, "Open a repository"); err == nil && dir != "" {
				a.post(func() { p.path.SetText(dir) })
			}
		}()
	}
	if p.openPath.Clicked(gtx) {
		dir := expandHome(strings.TrimSpace(p.path.Text()))
		if dir != "" {
			if _, err := os.Stat(dir); err != nil {
				p.path.Error = "That folder does not exist."
			} else {
				p.path.Error = ""
				a.openRepo(dir)
				p.dialog.Dismiss(gtx)
			}
		}
	}
	query := strings.ToLower(strings.TrimSpace(p.search.Text()))
	var shown []store.LocalRepo
	for _, r := range p.repos {
		if query == "" || strings.Contains(strings.ToLower(r.Path), query) || strings.Contains(strings.ToLower(r.Slug), query) {
			shown = append(shown, r)
		}
	}
	if len(p.rows) < len(shown) {
		p.rows = make([]kit.Click, len(shown)+8)
	}
	body := func(gtx C) D {
		return col(gtx,
			rigid(func(gtx C) D { return p.search.Layout(gtx, th) }),
			vgap(13),
			rigid(func(gtx C) D {
				gtx.Constraints.Max.Y = gtx.Dp(300)
				if len(shown) == 0 {
					return emptyNote(gtx, th, "Repositories you open or clone appear here.")
				}
				return p.list.layout(gtx, th, len(shown), func(gtx C, i int) D {
					r := shown[i]
					click := &p.rows[i]
					if click.Clicked(gtx) {
						a.openRepo(r.Path)
						p.dialog.Dismiss(gtx)
					}
					return listRow(gtx, th, click, a.repo != nil && a.repo.repo.Dir == r.Path, func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							rigid(func(gtx C) D { return caps(gtx, th, th.T.MonoSm, th.R.Fg3, 0.8, pad2(i+1)) }),
							hgap(13),
							flexed(func(gtx C) D {
								return col(gtx,
									rigid(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, filepath.Base(r.Path)) }),
									rigid(func(gtx C) D { return txt(gtx, th, monoStyle(th, 10, 15), th.R.Fg3, tildePath(r.Path)) }),
								)
							}),
							rigid(func(gtx C) D {
								if r.Slug == "" {
									return D{}
								}
								return txt(gtx, th, th.T.Caption, th.R.Fg3, r.Slug)
							}),
						)
					})
				})
			}),
			vgap(21),
			rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.End}.Layout(gtx,
					flexed(func(gtx C) D { return p.path.Layout(gtx, th) }),
					hgap(8),
					rigid(func(gtx C) D { return p.browse.Layout(gtx, th) }),
					hgap(4),
					rigid(func(gtx C) D { return p.openPath.Layout(gtx, th) }),
				)
			}),
		)
	}
	p.dialog.Layout(gtx, th, "Open a repository", body,
		func(gtx C) D { return p.clone.Layout(gtx, th) },
		func(gtx C) D { return p.cancel.Layout(gtx, th) },
	)
	p.closing = p.dialog.Open
}

// listRow draws a clickable row with the hover wash and, when chosen, the
// selection wash.
func listRow(gtx C, th themeT, click *kit.Click, selected bool, w W) D {
	return click.Layout(gtx, func(gtx C) D {
		d, c := lift(gtx, func(gtx C) D {
			return layout.Inset{Left: 10, Right: 10, Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return w(gtx)
			})
		})
		r := image.Rect(0, 0, gtx.Constraints.Max.X, d.Size.Y)
		if selected {
			fillCut(gtx, th, r, th.Cut.Small, th.R.Select())
		} else {
			hoverWash(gtx, th, r, click)
		}
		c.Add(gtx.Ops)
		return D{Size: r.Size()}
	})
}

// scroller is a vertical list with Lithic's scroll rail; both keep their
// state between frames.
type scroller struct {
	layout.List
	rail kit.ScrollRail
}

// layout lays n items and the rail over them.
func (s *scroller) layout(gtx C, th themeT, n int, item func(C, int) D) D {
	s.Axis = layout.Vertical
	d := s.List.Layout(gtx, n, item)
	s.rail.Layout(gtx, th, &s.List, n)
	return d
}

// placeOffset pushes an offset; pop it when done.
func placeOffset(gtx C, p image.Point) interface{ Pop() } {
	return opOffset(gtx, p)
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") || p == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

func tildePath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, home) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}

var _ = unit.Dp(0)

func pickFolder(ctx context.Context, title string) (string, error) {
	return desktop.PickFolder(ctx, title)
}
