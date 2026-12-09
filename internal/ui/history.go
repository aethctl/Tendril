package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/widget"

	"github.com/aethctl/tendril/internal/diff"
	"github.com/aethctl/tendril/internal/gh"
	"github.com/aethctl/tendril/internal/gitx"
	"github.com/aethctl/tendril/internal/graph"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
)

// historyPage is the commit graph of the open repository.
type historyPage struct {
	dirty    bool
	repoDir  string
	stream   *gitx.LogStream
	commits  []gitx.Commit
	layout_  *graph.Layout
	ended    bool
	reading  bool
	err      error
	scopeFor string

	sel       int
	detail    *gitx.CommitDetail
	detailFor string
	files     diffView
	filesFor  string

	list    scroller
	rows    map[int]*kit.Click
	search  kit.Search
	query   string
	typedAt time.Time
	scope   kit.Segmented
	parents map[string]*kit.Click
	copyOid kit.IconPlaque
	browse  kit.IconPlaque
}

const historyBatch = 400

func (p *historyPage) reset() {
	if p.stream != nil {
		p.stream.Close()
	}
	*p = historyPage{search: p.search, scope: p.scope}
}

// ensure starts the stream for the open repository, or restarts it when the
// repository moved.
func (p *historyPage) ensure(a *App) {
	if a.repo == nil {
		return
	}
	if p.repoDir != a.repo.repo.Dir || p.layout_ == nil || p.dirty {
		keepOid := ""
		if p.sel < len(p.commits) && p.repoDir == a.repo.repo.Dir {
			keepOid = p.commits[p.sel].Oid
		}
		p.restart(a, keepOid)
	}
}

func (p *historyPage) restart(a *App, keepOid string) {
	if p.stream != nil {
		p.stream.Close()
		p.stream = nil
	}
	a.cancelTask("history-more")
	p.repoDir = a.repo.repo.Dir
	p.commits = nil
	p.layout_ = graph.New()
	p.ended, p.reading, p.err, p.dirty = false, false, nil, false
	p.sel = 0
	p.rows = nil
	opt := gitx.LogOptions{}
	if p.scope.Selected == 1 {
		opt.Revs = []string{"HEAD"}
	}
	q := strings.TrimSpace(p.query)
	if strings.HasPrefix(q, "author:") {
		opt.Author = strings.TrimSpace(strings.TrimPrefix(q, "author:"))
	} else if q != "" {
		opt.Grep = q
	}
	repo := a.repo.repo
	s, err := repo.Log(a.ctx, opt)
	if err != nil {
		p.err = err
		return
	}
	p.stream = s
	p.more(a, keepOid)
}

// more reads the next batch of commits in the background.
func (p *historyPage) more(a *App, keepOid string) {
	if p.reading || p.ended || p.stream == nil {
		return
	}
	p.reading = true
	s := p.stream
	a.task("history-more", func(ctx context.Context) (func(), error) {
		batch, err := s.Next(historyBatch)
		return func() {
			if p.stream != s {
				return
			}
			p.reading = false
			for _, c := range batch {
				p.commits = append(p.commits, c)
				p.layout_.Add(c.Oid, c.Parents)
			}
			if err != nil || len(batch) < historyBatch {
				p.ended = true
				if !errors.Is(err, io.EOF) {
					p.err = err
				}
			}
			if keepOid != "" {
				if i, ok := p.layout_.Find(keepOid); ok {
					p.sel = i
				}
			}
		}, nil
	})
}

func (p *historyPage) layout(gtx C, a *App) D {
	th := a.th
	if a.repo == nil {
		return a.changes.noRepo(gtx, a)
	}
	p.ensure(a)
	p.scope.Labels = []string{"All branches", "Current branch"}
	if _, ok := p.scope.Changed(); ok {
		p.restart(a, "")
	}
	p.search.Placeholder = "Search messages, or author:name"
	if debounced(gtx, &p.search.Editor, &p.typedAt) {
		if q := p.search.Text(); q != p.query {
			p.query = q
			p.restart(a, "")
		}
	}
	listW := gtx.Constraints.Max.X * 56 / 100
	return layout.Flex{}.Layout(gtx,
		rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(listW, gtx.Constraints.Max.Y))
			return col(gtx,
				rigid(func(gtx C) D {
					return layout.Inset{Left: 20, Right: 13, Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							flexed(func(gtx C) D { return p.search.Layout(gtx, th) }),
							hgap(8),
							rigid(func(gtx C) D { return p.scope.Layout(gtx, th) }),
						)
					})
				}),
				flexed(func(gtx C) D { return p.graphList(gtx, a) }),
				rigid(func(gtx C) D { return p.foot(gtx, a) }),
			)
		}),
		rigid(func(gtx C) D {
			vline(gtx, 0, 0, gtx.Constraints.Max.Y, th.R.Vein)
			return D{Size: image.Pt(gtx.Dp(1), gtx.Constraints.Max.Y)}
		}),
		flexed(func(gtx C) D { return p.detailPane(gtx, a) }),
	)
}

func (p *historyPage) foot(gtx C, a *App) D {
	th := a.th
	s := fmt.Sprintf("%s commits", thousands(len(p.commits)))
	if !p.ended {
		s += " read so far"
	}
	if p.layout_ != nil {
		s += fmt.Sprintf(" · %d lanes", p.layout_.MaxWidth())
	}
	return layout.Inset{Left: 20, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
		return caps(gtx, th, th.T.MonoSm, th.R.Fg3, 0.8, s)
	})
}

// laneInk is a lane's colour: the accent first, then the minerals and
// blends of them, so neighbouring lanes differ.
func laneInk(a *App, i int) color4 {
	th := a.th
	inks := []color4{th.R.Sel, th.R.Lapis, th.R.Jade, th.R.Amber, th.R.Jasper,
		palette.Mix(th.R.Sel, th.R.Lapis, 0.5), palette.Mix(th.R.Jade, th.R.Lapis, 0.5), palette.Mix(th.R.Amber, th.R.Jasper, 0.5)}
	return inks[(i%len(inks)+len(inks))%len(inks)]
}

func (p *historyPage) graphList(gtx C, a *App) D {
	th := a.th
	if p.err != nil && len(p.commits) == 0 {
		return layout.Inset{Left: 20, Top: 21}.Layout(gtx, func(gtx C) D { return para(gtx, th, th.T.Body, th.R.Fg2, 0, sentence(p.err.Error())) })
	}
	if len(p.commits) == 0 {
		if p.ended {
			msg := "This repository has no commits yet."
			if p.query != "" {
				msg = "No commit matches the search."
			}
			return layout.Inset{Left: 20, Top: 21}.Layout(gtx, func(gtx C) D { return emptyNote(gtx, th, msg) })
		}
		return a.layoutWaiting(gtx, "Reading history")
	}
	n := len(p.commits)
	// read ahead when the end of what is read comes into view
	if !p.ended && !p.reading && p.list.Position.First+p.list.Position.Count > n-80 {
		p.more(a, "")
	}
	lane := gtx.Dp(14)
	graphW := min(gtx.Dp(14)*(p.layout_.MaxWidth()+1), gtx.Constraints.Max.X/3)
	return p.list.layout(gtx, th, n, func(gtx C, i int) D {
		return p.commitRow(gtx, a, i, lane, graphW)
	})
}

func (p *historyPage) commitRow(gtx C, a *App, i, lane, graphW int) D {
	th := a.th
	c := p.commits[i]
	row := p.layout_.Row(i)
	h := gtx.Dp(32)
	w := gtx.Constraints.Max.X
	if p.rows == nil {
		p.rows = map[int]*kit.Click{}
	}
	click, ok := p.rows[i]
	if !ok {
		click = &kit.Click{}
		p.rows[i] = click
	}
	if click.Clicked(gtx) {
		p.sel = i
	}
	return click.Layout(gtx, func(gtx C) D {
		r := image.Rect(0, 0, w, h)
		if p.sel == i {
			fillRect(gtx, r, th.R.Select())
			fillRect(gtx, image.Rect(0, 0, gtx.Dp(3), h), th.R.Sel)
		} else {
			hoverWash(gtx, th, r, click)
		}
		x0 := gtx.Dp(20)
		// lanes
		gs := clipRect(gtx, image.Rect(x0-lane/2, 0, x0+graphW, h))
		laneX := func(col int) float32 { return float32(x0 + col*lane + lane/2) }
		mid := float32(h) / 2
		stroke := float32(gtx.Dp(2))
		for _, s := range row.Segments {
			var y0, y1 float32 = 0, mid
			if s.Bottom {
				y0, y1 = mid, float32(h)
			}
			edge(gtx, f32.Pt(laneX(s.From), y0), f32.Pt(laneX(s.To), y1), stroke, laneInk(a, s.Color))
		}
		// the commit's mark
		cx, cy := int(laneX(row.Column)), h/2
		ink := laneInk(a, row.Color)
		isHead := false
		for _, ref := range c.Refs {
			if ref.Kind == gitx.RefHead || ref.Head {
				isHead = true
			}
		}
		switch {
		case isHead:
			dot(gtx, image.Pt(cx, cy), gtx.Dp(6), ink)
			dot(gtx, image.Pt(cx, cy), gtx.Dp(3), th.R.Ground)
		case row.Merge:
			diamond(gtx, image.Pt(cx, cy), gtx.Dp(5), ink)
		default:
			dot(gtx, image.Pt(cx, cy), gtx.Dp(4), ink)
		}
		gs.Pop()

		// refs, subject, author, date
		tx := x0 + graphW + gtx.Dp(8)
		g := gtx
		g.Constraints = layout.Exact(image.Pt(max(0, w-tx-gtx.Dp(13)), h))
		st := opOffset(gtx, image.Pt(tx, 0))
		layout.Flex{Alignment: layout.Middle}.Layout(g,
			rigid(func(gtx C) D { return refChips(gtx, a, c.Refs, 3) }),
			flexed(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, c.Subject) }),
			hgap(13),
			rigid(func(gtx C) D {
				return fixedWidth(gtx, gtx.Dp(110), func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg2, c.Author) })
			}),
			hgap(8),
			rigid(func(gtx C) D {
				return fixedWidth(gtx, gtx.Dp(44), func(gtx C) D {
					return txtAlignEnd(gtx, th, monoStyle(th, 10, 15), th.R.Fg3, gh.Since(c.Date, gtx.Now))
				})
			}),
			hgap(8),
			rigid(func(gtx C) D { return txt(gtx, th, monoStyle(th, 10, 15), th.R.Fg3, short(c.Oid)) }),
		)
		st.Pop()
		return D{Size: r.Size()}
	})
}

// edge draws one lane segment: straight when it stays in its lane, an
// S-curve when it changes lanes.
func edge(gtx C, from, to f32.Point, width float32, ink color4) {
	var path clip.Path
	path.Begin(gtx.Ops)
	path.MoveTo(from)
	if from.X == to.X {
		path.LineTo(to)
	} else {
		my := (from.Y + to.Y) / 2
		path.CubeTo(f32.Pt(from.X, my), f32.Pt(to.X, my), to)
	}
	paint.FillShape(gtx.Ops, ink, clip.Stroke{Path: path.End(), Width: width}.Op())
}

func dot(gtx C, c image.Point, r int, ink color4) {
	paint.FillShape(gtx.Ops, ink, clip.Ellipse(image.Rect(c.X-r, c.Y-r, c.X+r, c.Y+r)).Op(gtx.Ops))
}

// refChips draws a commit's decorations: the checked-out branch in the
// accent, local branches lined, remote branches quiet, tags with a mark.
func refChips(gtx C, a *App, refs []gitx.Ref, limit int) D {
	th := a.th
	var children []layout.FlexChild
	shown := 0
	for _, r := range refs {
		if r.Kind == gitx.RefHead && r.Name == "HEAD" {
			continue
		}
		if shown == limit {
			rest := len(refs) - shown
			children = append(children, rigid(func(gtx C) D {
				return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D {
					return txt(gtx, th, monoStyle(th, 10, 14), th.R.Fg3, fmt.Sprintf("+%d", rest))
				})
			}))
			break
		}
		shown++
		r := r
		children = append(children, rigid(func(gtx C) D {
			return layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D { return refChip(gtx, a, r) })
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

func refChip(gtx C, a *App, r gitx.Ref) D {
	th := a.th
	ink, fill, line := th.R.Fg2, color4{}, th.R.Edge
	name := r.Name
	switch {
	case r.Head:
		ink, fill, line = th.R.OnSel, th.R.Sel, th.R.Sel
	case r.Kind == gitx.RefLocal:
		ink, line = th.R.Fg, th.R.Fg3
	case r.Kind == gitx.RefTag:
		ink, line = th.R.Amber, palette.WithAlpha(th.R.Amber, 0.6)
	}
	d, c := lift(gtx, func(gtx C) D {
		return layout.Inset{Left: 6, Right: 6, Top: 1, Bottom: 1}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(func(gtx C) D {
					if r.Kind != gitx.RefTag {
						return D{}
					}
					return layout.Inset{Right: 4}.Layout(gtx, func(gtx C) D { return glyph(gtx, iTag, 11, ink) })
				}),
				rigid(func(gtx C) D { return txt(gtx, th, monoStyle(th, 10, 15), ink, truncateRunes(name, 28)) }),
			)
		})
	})
	rr := image.Rectangle{Max: d.Size}
	if fill.A > 0 {
		fillCut(gtx, th, rr, th.Cut.Token, fill)
	}
	strokeCut(gtx, th, rr, th.Cut.Token, line)
	c.Add(gtx.Ops)
	return d
}

// detailPane is the chosen commit: its message, people, parents and files,
// with the diff of the chosen file.
func (p *historyPage) detailPane(gtx C, a *App) D {
	if p.sel >= len(p.commits) {
		return D{}
	}
	c := p.commits[p.sel]
	if p.detailFor != c.Oid {
		p.detailFor = c.Oid
		p.detail = nil
		repo := a.repo.repo
		oid := c.Oid
		a.task("commit-detail", func(ctx context.Context) (func(), error) {
			d, err := repo.Show(ctx, oid)
			if err != nil {
				return nil, err
			}
			return func() {
				if p.detailFor == oid {
					p.detail = &d
				}
			}, nil
		})
	}
	if p.filesFor != c.Oid {
		p.filesFor = c.Oid
		p.files.setFiles(nil)
		repo := a.repo.repo
		oid := c.Oid
		base := gitx.EmptyTree
		if len(c.Parents) > 0 {
			base = c.Parents[0]
		}
		a.task("commit-diff", func(ctx context.Context) (func(), error) {
			files, _, err := repo.Diff(ctx, gitx.DiffTarget{From: base, To: oid})
			if err != nil {
				return nil, err
			}
			return func() {
				if p.filesFor == oid {
					if files == nil {
						files = []diff.File{}
					}
					p.files.setFiles(files)
				}
			}, nil
		})
	}
	p.copyOid.Kind, p.copyOid.Small, p.copyOid.Icon, p.copyOid.Description = kit.PlaqueQuiet, true, icon(iCopy), "Copy the commit id"
	if p.copyOid.Clicked(gtx) {
		copyText(gtx, c.Oid)
		a.notify("Commit id copied", "", nil)
	}
	p.browse.Kind, p.browse.Small, p.browse.Icon, p.browse.Description = kit.PlaqueQuiet, true, icon(iOpen), "Open on GitHub"
	if p.browse.Clicked(gtx) && a.repo.slug != "" {
		openURL(a, "https://github.com/"+a.repo.slug+"/commit/"+c.Oid)
	}
	return col(gtx,
		rigid(func(gtx C) D {
			return layout.Inset{Left: 21, Right: 13, Top: 13, Bottom: 8}.Layout(gtx, func(gtx C) D {
				return p.message(gtx, a, c)
			})
		}),
		flexed(func(gtx C) D {
			return p.files.layout(gtx, a, diffActions{}, "Reading the changes.")
		}),
	)
}

func (p *historyPage) message(gtx C, a *App, c gitx.Commit) D {
	th := a.th
	d := p.detail
	body := ""
	committer := ""
	if d != nil {
		body = d.Body
		if d.Committer != "" && d.Committer != c.Author {
			committer = "committed by " + d.Committer
		}
	}
	return col(gtx,
		rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Start}.Layout(gtx,
				flexed(func(gtx C) D { return para(gtx, th, th.T.Section, th.R.Fg, 2, c.Subject) }),
				rigid(func(gtx C) D { return p.copyOid.Layout(gtx, th) }),
				rigid(func(gtx C) D {
					if a.repo.slug == "" {
						return D{}
					}
					return p.browse.Layout(gtx, th)
				}),
			)
		}),
		vgap(6),
		rigid(func(gtx C) D {
			facts := []spec{
				{Label: "Commit", Value: short(c.Oid)},
				{Label: "Author", Value: c.Author},
				{Label: "Date", Value: c.Date.Format("2 Jan 2006")},
			}
			return specStrip(gtx, th, facts)
		}),
		rigid(func(gtx C) D {
			if committer == "" {
				return D{}
			}
			return layout.Inset{Top: 4}.Layout(gtx, func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg3, committer) })
		}),
		rigid(func(gtx C) D {
			if body == "" {
				return D{}
			}
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Max.Y = gtx.Dp(160)
				return para(gtx, th, th.T.Detail, th.R.Fg2, 8, body)
			})
		}),
		rigid(func(gtx C) D { return p.parentLinks(gtx, a, c) }),
		rigid(func(gtx C) D { return refChipsBlock(gtx, a, c.Refs) }),
	)
}

// parentLinks lists the commit's parents; a click moves the selection.
func (p *historyPage) parentLinks(gtx C, a *App, c gitx.Commit) D {
	th := a.th
	if len(c.Parents) == 0 {
		return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg3, "Root commit") })
	}
	children := []layout.FlexChild{rigid(func(gtx C) D { return caps(gtx, th, th.T.MonoSm, th.R.Fg3, 0.8, "Parents") }), hgap(8)}
	for _, par := range c.Parents {
		par := par
		if p.parents == nil {
			p.parents = map[string]*kit.Click{}
		}
		cl, ok := p.parents[par]
		if !ok {
			cl = &kit.Click{}
			p.parents[par] = cl
		}
		if cl.Clicked(gtx) {
			if i, ok := p.layout_.Find(par); ok {
				p.sel = i
				p.list.ScrollTo(max(0, i-4))
			}
		}
		children = append(children, rigid(func(gtx C) D {
			return cl.Layout(gtx, func(gtx C) D {
				ink := th.R.Lapis
				if cl.Hovered() {
					ink = th.R.Fg
				}
				return txt(gtx, th, monoStyle(th, 11, 16), ink, short(par))
			})
		}), hgap(8))
	}
	return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D { return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...) })
}

func refChipsBlock(gtx C, a *App, refs []gitx.Ref) D {
	if len(refs) == 0 {
		return D{}
	}
	return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D { return refChips(gtx, a, refs, 8) })
}

// txtAlignEnd draws one line against the right edge.
func txtAlignEnd(gtx C, th themeT, style theme.TextStyle, ink color4, s string) D {
	return txtAlign(gtx, th, style, ink, text.End, s)
}

// debounced reports, once, that an editor's text settled: a pause after
// typing, or Enter.
func debounced(gtx C, ed *widget.Editor, typedAt *time.Time) bool {
	submitted := false
	for {
		ev, ok := ed.Update(gtx)
		if !ok {
			break
		}
		switch ev.(type) {
		case widget.ChangeEvent:
			*typedAt = gtx.Now
		case widget.SubmitEvent:
			submitted = true
		}
	}
	if submitted {
		*typedAt = time.Time{}
		return true
	}
	if typedAt.IsZero() {
		return false
	}
	const pause = 350 * time.Millisecond
	if gtx.Now.Sub(*typedAt) >= pause {
		*typedAt = time.Time{}
		return true
	}
	gtx.Execute(op.InvalidateCmd{At: typedAt.Add(pause)})
	return false
}

var _ = time.Second
