package ui

import (
	"fmt"
	"image"
	"io"
	"strings"
	"unicode/utf8"

	"gioui.org/gesture"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"

	"github.com/aethctl/tendril/internal/diff"
	"github.com/aethctl/tendril/internal/highlight"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

// diffActions are what a page lets the reader do to a diff. A nil function
// hides its control.
type diffActions struct {
	hunkLabel string                                        // "Stage hunk", "Unstage hunk"
	onHunk    func(f diff.File, hunk int)                   // stage or unstage one hunk
	lineLabel string                                        // "Stage lines"
	onLines   func(f diff.File, sel map[int]diff.Selection) // stage or unstage chosen lines
	onDiscard func(f diff.File, hunk int)                   // discard one hunk; the page confirms
	onContext func(full bool)                               // reload with the whole file as context
}

type rowKind uint8

const (
	rowHunk rowKind = iota
	rowLine
	rowPair
	rowFold
	rowNote
)

// diffRow is one drawn row. For rowLine, line indexes the hunk's lines; for
// rowPair, left and right do (-1 for an empty side).
type diffRow struct {
	kind        rowKind
	hunk        int
	line        int
	left, right int
	fold        foldKey
	count       int
	note        string
}

type foldKey struct{ hunk, start int }

// diffView shows one file of a diff at a time, with a file list when there
// are several.
type diffView struct {
	files    []diff.File
	gen      int
	sel      int
	split    bool
	full     bool
	expanded map[foldKey]bool
	chosen   map[int]diff.Selection // lines chosen for partial staging, per hunk

	rows    []diffRow
	rowsFor [4]int // gen, sel, split, folds version
	foldVer int
	hl      map[[2]int][]highlight.Span // (hunk, line) to spans
	hlFor   [2]int

	list     scroller
	fileList scroller
	fileRows []kit.Click
	rowClick map[int]*kit.Click
	hunkAct  map[int]*kit.Plaque
	discard  map[int]*kit.Plaque
	copyHunk map[int]*kit.IconPlaque
	mode     kit.Segmented
	fullTg   kit.Toggle
	linesAct kit.Plaque
	clearSel kit.Plaque
	copyFile kit.IconPlaque
	prev     kit.IconPlaque
	next     kit.IconPlaque
	hscroll  gesture.Scroll
	xoff     int
	maxCols  int
}

// setFiles replaces the diff, keeping the open file when it is still there.
func (v *diffView) setFiles(files []diff.File) {
	path := ""
	if v.sel < len(v.files) {
		path = v.files[v.sel].Path()
	}
	v.files = files
	v.gen++
	v.sel = 0
	for i, f := range files {
		if f.Path() == path {
			v.sel = i
		}
	}
	v.chosen = nil
	v.expanded = nil
}

// selectPath opens the file with path, if the diff has it.
func (v *diffView) selectPath(path string) {
	for i, f := range v.files {
		if f.Path() == path && i != v.sel {
			v.sel = i
			v.chosen = nil
			v.xoff = 0
			v.list.Position = layout.Position{}
		}
	}
}

func (v *diffView) current() (diff.File, bool) {
	if v.sel < len(v.files) {
		return v.files[v.sel], true
	}
	return diff.File{}, false
}

// build flattens the open file into rows, folding long unchanged runs.
func (v *diffView) build() {
	key := [4]int{v.gen, v.sel, b2i(v.split), v.foldVer}
	if key == v.rowsFor && v.rows != nil {
		return
	}
	v.rowsFor = key
	v.rows = v.rows[:0]
	v.rowClick = nil
	f, ok := v.current()
	if !ok {
		return
	}
	switch {
	case f.Binary:
		v.rows = append(v.rows, diffRow{kind: rowNote, note: "Binary file. Its contents are not shown."})
		return
	case len(f.Hunks) == 0:
		note := "No changes to the contents."
		if f.Mode != "" {
			note = sentence(f.Mode)
		} else if f.OldPath != f.NewPath && f.OldPath != "" && f.NewPath != "" {
			note = "Renamed without changes."
		}
		v.rows = append(v.rows, diffRow{kind: rowNote, note: note})
		return
	}
	const keep, minFold = 3, 8
	for h, hunk := range f.Hunks {
		v.rows = append(v.rows, diffRow{kind: rowHunk, hunk: h})
		lines := hunk.Lines
		i := 0
		for i < len(lines) {
			// a run of context lines
			if lines[i].Kind == diff.Context {
				j := i
				for j < len(lines) && lines[j].Kind == diff.Context {
					j++
				}
				head, tail := keep, keep
				if i == 0 {
					head = 0
				}
				if j == len(lines) {
					tail = 0
				}
				fk := foldKey{h, i}
				if !v.full && j-i-head-tail >= minFold && !v.expanded[fk] {
					for k := i; k < i+head; k++ {
						v.addLine(h, k)
					}
					v.rows = append(v.rows, diffRow{kind: rowFold, hunk: h, fold: fk, count: j - i - head - tail})
					for k := j - tail; k < j; k++ {
						v.addLine(h, k)
					}
				} else {
					for k := i; k < j; k++ {
						v.addLine(h, k)
					}
				}
				i = j
				continue
			}
			if !v.split {
				v.addLine(h, i)
				i++
				continue
			}
			// side by side: pair a run of deletions with the additions after it
			j := i
			for j < len(lines) && (lines[j].Kind == diff.Deleted || lines[j].Kind == diff.NoNewline && j > i && lines[j-1].Kind == diff.Deleted) {
				j++
			}
			k := j
			for k < len(lines) && (lines[k].Kind == diff.Added || lines[k].Kind == diff.NoNewline && k > j && lines[k-1].Kind == diff.Added) {
				k++
			}
			if j == i && k == j {
				v.addLine(h, i) // a lone marker
				i++
				continue
			}
			dels, adds := j-i, k-j
			for n := 0; n < max(dels, adds); n++ {
				r := diffRow{kind: rowPair, hunk: h, left: -1, right: -1}
				if n < dels {
					r.left = i + n
				}
				if n < adds {
					r.right = j + n
				}
				v.rows = append(v.rows, r)
			}
			i = k
		}
	}
	if f.Truncated {
		v.rows = append(v.rows, diffRow{kind: rowNote, note: fmt.Sprintf("This diff is longer than %s lines; the rest is not shown. Open the file in your editor to see it whole.", thousands(diff.MaxLines))})
	}
}

func (v *diffView) addLine(h, i int) {
	if v.split {
		v.rows = append(v.rows, diffRow{kind: rowPair, hunk: h, left: i, right: i, line: i})
		return
	}
	v.rows = append(v.rows, diffRow{kind: rowLine, hunk: h, line: i})
}

// highlightFile classes each line on its own side, each side read as one
// text per hunk so multi-line constructs colour correctly.
func (v *diffView) highlightFile() {
	key := [2]int{v.gen, v.sel}
	if v.hl != nil && key == v.hlFor {
		return
	}
	v.hlFor = key
	v.hl = map[[2]int][]highlight.Span{}
	f, ok := v.current()
	if !ok || f.Binary || !highlight.Supported(f.Path()) {
		return
	}
	for h, hunk := range f.Hunks {
		var oldText, newText []string
		var oldIdx, newIdx []int
		for i, l := range hunk.Lines {
			switch l.Kind {
			case diff.Deleted:
				oldText, oldIdx = append(oldText, l.Text), append(oldIdx, i)
			case diff.Added:
				newText, newIdx = append(newText, l.Text), append(newIdx, i)
			case diff.Context:
				oldText, oldIdx = append(oldText, l.Text), append(oldIdx, -1)
				newText, newIdx = append(newText, l.Text), append(newIdx, i)
			}
		}
		for n, spans := range highlight.Lines(f.Path(), oldText) {
			if oldIdx[n] >= 0 && len(spans) > 0 {
				v.hl[[2]int{h, oldIdx[n]}] = spans
			}
		}
		for n, spans := range highlight.Lines(f.Path(), newText) {
			if len(spans) > 0 {
				v.hl[[2]int{h, newIdx[n]}] = spans
			}
		}
	}
}

func (v *diffView) click(m *map[int]*kit.Click, k int) *kit.Click {
	if *m == nil {
		*m = map[int]*kit.Click{}
	}
	c, ok := (*m)[k]
	if !ok {
		c = &kit.Click{}
		(*m)[k] = c
	}
	return c
}

func plaqueFor(m *map[int]*kit.Plaque, k int) *kit.Plaque {
	if *m == nil {
		*m = map[int]*kit.Plaque{}
	}
	p, ok := (*m)[k]
	if !ok {
		p = &kit.Plaque{}
		(*m)[k] = p
	}
	return p
}

// chosenCount is how many lines are chosen for partial staging.
func (v *diffView) chosenCount() int {
	n := 0
	for _, s := range v.chosen {
		for _, on := range s {
			if on {
				n++
			}
		}
	}
	return n
}

// layout draws the file list (with several files), the toolbar and the
// rows.
func (v *diffView) layout(gtx C, a *App, act diffActions, emptyText string) D {
	th := a.th
	if len(v.files) == 0 {
		return layout.Center.Layout(gtx, func(gtx C) D { return emptyNote(gtx, th, emptyText) })
	}
	if v.sel >= len(v.files) {
		v.sel = 0
	}
	showList := len(v.files) > 1 && gtx.Constraints.Max.X > gtx.Dp(720)
	if !showList {
		return v.layoutFile(gtx, a, act)
	}
	listW := min(gtx.Dp(260), gtx.Constraints.Max.X/4)
	return layout.Flex{}.Layout(gtx,
		rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(listW, gtx.Constraints.Max.Y))
			return v.layoutFileList(gtx, a)
		}),
		rigid(func(gtx C) D {
			vline(gtx, 0, 0, gtx.Constraints.Max.Y, th.R.Vein)
			return D{Size: image.Pt(gtx.Dp(1), gtx.Constraints.Max.Y)}
		}),
		flexed(func(gtx C) D { return v.layoutFile(gtx, a, act) }),
	)
}

func (v *diffView) layoutFileList(gtx C, a *App) D {
	th := a.th
	if len(v.fileRows) < len(v.files) {
		v.fileRows = make([]kit.Click, len(v.files)+16)
	}
	return v.fileList.layout(gtx, th, len(v.files), func(gtx C, i int) D {
		f := v.files[i]
		c := &v.fileRows[i]
		if c.Clicked(gtx) {
			v.selectPath(f.Path())
		}
		return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D {
			return listRow(gtx, th, c, i == v.sel, func(gtx C) D {
				return fileLine(gtx, a, f.Path(), statusLetter(f), f.Added, f.Deleted)
			})
		})
	})
}

func statusLetter(f diff.File) byte {
	if f.Status != 0 {
		return f.Status
	}
	return 'M'
}

// fileLine is a path with its status letter and line counts: the folder
// quiet, the name strong.
func fileLine(gtx C, a *App, path string, status byte, added, deleted int) D {
	th := a.th
	dir, name := "", path
	if i := strings.LastIndex(path, "/"); i >= 0 {
		dir, name = path[:i+1], path[i+1:]
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		rigid(func(gtx C) D { return statusMark(gtx, a, status) }),
		hgap(8),
		flexed(func(gtx C) D {
			return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
				rigid(func(gtx C) D { return txt(gtx, th, th.T.Label, th.R.Fg, name) }),
				hgap(6),
				flexed(func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg3, strings.TrimSuffix(dir, "/")) }),
			)
		}),
		rigid(func(gtx C) D {
			if added == 0 && deleted == 0 {
				return D{}
			}
			return layout.Flex{}.Layout(gtx,
				rigid(func(gtx C) D { return txt(gtx, th, monoStyle(th, 10, 14), th.R.Jade, fmt.Sprintf("+%d", added)) }),
				hgap(4),
				rigid(func(gtx C) D { return txt(gtx, th, monoStyle(th, 10, 14), th.R.Jasper, fmt.Sprintf("−%d", deleted)) }),
			)
		}),
	)
}

// statusMark is a status letter in a small cut token, toned by what
// happened to the file.
func statusMark(gtx C, a *App, status byte) D {
	th := a.th
	ink := th.R.Amber
	switch status {
	case 'A', '?':
		ink = th.R.Jade
	case 'D':
		ink = th.R.Jasper
	case 'R', 'C':
		ink = th.R.Lapis
	case 'U':
		ink = th.R.Jasper
	}
	letter := string(status)
	if status == '?' {
		letter = "N"
	}
	s := gtx.Dp(16)
	r := image.Rect(0, 0, s, s)
	fillCut(gtx, th, r, th.Cut.Token, palette.WithAlpha(ink, 0.18))
	d, c := lift(gtx, func(gtx C) D { return txt(gtx, th, monoStyle(th, 10, 14), ink, letter) })
	place(gtx, image.Pt((s-d.Size.X)/2, (s-d.Size.Y)/2), c)
	return D{Size: r.Size()}
}

func (v *diffView) layoutFile(gtx C, a *App, act diffActions) D {
	th := a.th
	v.build()
	v.highlightFile()
	f, _ := v.current()
	return col(gtx,
		rigid(func(gtx C) D { return v.toolbar(gtx, a, f, act) }),
		rigid(func(gtx C) D {
			hairline(gtx, 0, gtx.Constraints.Max.X, 0, th.R.Vein)
			return D{Size: image.Pt(gtx.Constraints.Max.X, gtx.Dp(1))}
		}),
		flexed(func(gtx C) D { return v.layoutRows(gtx, a, f, act) }),
	)
}

func (v *diffView) toolbar(gtx C, a *App, f diff.File, act diffActions) D {
	th := a.th
	v.mode.Labels = []string{"Unified", "Split"}
	if i, ok := v.mode.Changed(); ok {
		v.split = i == 1
		v.xoff = 0
	}
	v.mode.Selected = b2i(v.split)
	if v.fullTg.Changed() && act.onContext != nil {
		v.full = v.fullTg.Value
		v.foldVer++
		act.onContext(v.full)
	}
	v.fullTg.Value = v.full
	v.copyFile.Kind, v.copyFile.Small, v.copyFile.Icon, v.copyFile.Description = kit.PlaqueQuiet, true, icon(iCopy), "Copy the file's diff"
	if v.copyFile.Clicked(gtx) {
		copyText(gtx, fileText(f))
		a.notify("Diff copied", "", nil)
	}
	v.prev.Kind, v.prev.Small, v.prev.Icon, v.prev.Description = kit.PlaqueQuiet, true, icon(iUp), "Previous file"
	v.next.Kind, v.next.Small, v.next.Icon, v.next.Description = kit.PlaqueQuiet, true, icon(iDown), "Next file"
	if v.prev.Clicked(gtx) && v.sel > 0 {
		v.selectPath(v.files[v.sel-1].Path())
	}
	if v.next.Clicked(gtx) && v.sel < len(v.files)-1 {
		v.selectPath(v.files[v.sel+1].Path())
	}
	n := v.chosenCount()
	v.linesAct.Kind, v.linesAct.Small, v.linesAct.Label = kit.PlaqueLine, true, fmt.Sprintf("%s · %d", act.lineLabel, n)
	v.clearSel.Kind, v.clearSel.Small, v.clearSel.Label = kit.PlaqueQuiet, true, "Clear"
	if n > 0 && act.onLines != nil && v.linesAct.Clicked(gtx) {
		sel := v.chosen
		v.chosen = nil
		act.onLines(f, sel)
	}
	if v.clearSel.Clicked(gtx) {
		v.chosen = nil
	}
	return layout.Inset{Left: 13, Right: 8, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			flexed(func(gtx C) D { return fileLine(gtx, a, f.Path(), statusLetter(f), f.Added, f.Deleted) }),
			hgap(13),
			rigid(func(gtx C) D {
				if n == 0 || act.onLines == nil {
					return D{}
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					rigid(func(gtx C) D { return v.clearSel.Layout(gtx, th) }),
					hgap(4),
					rigid(func(gtx C) D { return v.linesAct.Layout(gtx, th) }),
					hgap(13),
				)
			}),
			rigid(func(gtx C) D {
				if act.onContext == nil {
					return D{}
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					rigid(func(gtx C) D { return caps(gtx, th, th.T.MonoSm, th.R.Fg3, 0.8, "Full file") }),
					hgap(6),
					rigid(func(gtx C) D { return v.fullTg.Layout(gtx, th) }),
					hgap(13),
				)
			}),
			rigid(func(gtx C) D { return v.mode.Layout(gtx, th) }),
			hgap(8),
			rigid(func(gtx C) D { return v.copyFile.Layout(gtx, th) }),
			rigid(func(gtx C) D {
				if len(v.files) < 2 {
					return D{}
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					rigid(func(gtx C) D { return v.prev.Layout(gtx, th) }),
					rigid(func(gtx C) D { return v.next.Layout(gtx, th) }),
					hgap(4),
					rigid(func(gtx C) D {
						return caps(gtx, th, th.T.MonoSm, th.R.Fg3, 0.8, fmt.Sprintf("%s / %s", pad2(v.sel+1), pad2(len(v.files))))
					}),
				)
			}),
		)
	})
}

// codeMetrics are the fixed measures of one code row.
type codeMetrics struct {
	rowH, advance, gutter, numW, marker int // advance in hundredths of a pixel
}

func (v *diffView) metrics(gtx C, a *App) codeMetrics {
	th := a.th
	d, _ := lift(gtx, func(gtx C) D {
		gtx.Constraints.Max.X = 1 << 20
		return kit.Label{Style: codeStyle(th), Color: th.R.Fg, MaxLines: 1}.Layout(gtx, th, strings.Repeat("0", 100))
	})
	adv := max(100, d.Size.X) // hundredths of a pixel per column
	numW := adv*5/100 + gtx.Dp(8)
	return codeMetrics{rowH: gtx.Dp(20), advance: adv, numW: numW, marker: gtx.Dp(18), gutter: numW*2 + gtx.Dp(18)}
}

func (v *diffView) layoutRows(gtx C, a *App, f diff.File, act diffActions) D {
	th := a.th
	m := v.metrics(gtx, a)
	size := gtx.Constraints.Max

	// horizontal scrolling of the code, from a trackpad or shift-wheel
	area := clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops)
	v.hscroll.Add(gtx.Ops)
	event.Op(gtx.Ops, &v.hscroll)
	area.Pop()
	dx := v.hscroll.Update(gtx.Metric, gtx.Source, gtx.Now, gesture.Horizontal, pointer.ScrollRange{Min: -v.xoff, Max: 1 << 20}, pointer.ScrollRange{})
	codeW := size.X - m.gutter
	if v.split {
		codeW = size.X/2 - m.numW - m.marker
	}
	maxOff := max(0, (v.maxCols+4)*m.advance/100-codeW)
	v.xoff = min(max(0, v.xoff+dx), maxOff)

	v.maxCols = 0
	return v.list.layout(gtx, th, len(v.rows), func(gtx C, i int) D {
		r := v.rows[i]
		gtx.Constraints.Min.X = size.X
		switch r.kind {
		case rowNote:
			return layout.Inset{Left: 21, Top: 34, Right: 21}.Layout(gtx, func(gtx C) D {
				return para(gtx, th, th.T.Body, th.R.Fg2, 0, r.note)
			})
		case rowHunk:
			return v.hunkRow(gtx, a, f, r.hunk, act)
		case rowFold:
			c := v.click(&v.rowClick, -1-i)
			if c.Clicked(gtx) {
				if v.expanded == nil {
					v.expanded = map[foldKey]bool{}
				}
				v.expanded[r.fold] = true
				v.foldVer++
			}
			return c.Layout(gtx, func(gtx C) D {
				h := m.rowH + gtx.Dp(4)
				rr := image.Rect(0, 0, size.X, h)
				fillRect(gtx, rr, th.R.Stone1)
				hoverWash(gtx, th, rr, c)
				hairline(gtx, 0, size.X, 0, th.R.Line())
				hairline(gtx, 0, size.X, h-1, th.R.Line())
				dd, cc := lift(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						rigid(func(gtx C) D { return glyph(gtx, iUnfold, 14, th.R.Fg3) }),
						hgap(8),
						rigid(func(gtx C) D {
							return txt(gtx, th, th.T.Caption, th.R.Fg2, fmt.Sprintf("%s unchanged lines", thousands(r.count)))
						}),
					)
				})
				place(gtx, image.Pt(m.gutter-gtx.Dp(14), (h-dd.Size.Y)/2), cc)
				return D{Size: rr.Size()}
			})
		case rowPair:
			return v.pairRow(gtx, a, f, r, m, size.X)
		}
		return v.lineRow(gtx, a, f, r, m, size.X, act)
	})
}

func (v *diffView) hunkRow(gtx C, a *App, f diff.File, h int, act diffActions) D {
	th := a.th
	hunk := f.Hunks[h]
	stage := plaqueFor(&v.hunkAct, h)
	stage.Kind, stage.Small, stage.Label = kit.PlaqueLine, true, act.hunkLabel
	if act.onHunk != nil && stage.Clicked(gtx) {
		act.onHunk(f, h)
	}
	disc := plaqueFor(&v.discard, h)
	disc.Kind, disc.Small, disc.Label = kit.PlaqueQuiet, true, "Discard"
	if act.onDiscard != nil && disc.Clicked(gtx) {
		act.onDiscard(f, h)
	}
	if v.copyHunk == nil {
		v.copyHunk = map[int]*kit.IconPlaque{}
	}
	cp, ok := v.copyHunk[h]
	if !ok {
		cp = &kit.IconPlaque{}
		v.copyHunk[h] = cp
	}
	cp.Kind, cp.Small, cp.Icon, cp.Description = kit.PlaqueQuiet, true, icon(iCopy), "Copy the hunk"
	if cp.Clicked(gtx) {
		copyText(gtx, hunkText(hunk))
		a.notify("Hunk copied", "", nil)
	}
	width := gtx.Constraints.Max.X
	d, c := lift(gtx, func(gtx C) D {
		return layout.Inset{Left: 13, Right: 8, Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(func(gtx C) D {
					return txt(gtx, th, monoStyle(th, 11, 16), th.R.Lapis, fmt.Sprintf("@@ −%d,%d +%d,%d @@", hunk.OldStart, hunk.OldLines, hunk.NewStart, hunk.NewLines))
				}),
				hgap(13),
				flexed(func(gtx C) D { return txt(gtx, th, monoStyle(th, 11, 16), th.R.Fg2, strings.TrimSpace(hunk.Section)) }),
				rigid(func(gtx C) D { return cp.Layout(gtx, th) }),
				rigid(func(gtx C) D {
					if act.onDiscard == nil {
						return D{}
					}
					return layout.Inset{Left: 4}.Layout(gtx, func(gtx C) D { return disc.Layout(gtx, th) })
				}),
				rigid(func(gtx C) D {
					if act.onHunk == nil {
						return D{}
					}
					return layout.Inset{Left: 4}.Layout(gtx, func(gtx C) D { return stage.Layout(gtx, th) })
				}),
			)
		})
	})
	r := image.Rect(0, 0, width, d.Size.Y)
	fillRect(gtx, r, palette.WithAlpha(th.R.Lapis, 0.08))
	hairline(gtx, 0, width, 0, th.R.Line())
	c.Add(gtx.Ops)
	if h > 0 {
		// a little air above each hunk after the first
	}
	return D{Size: r.Size()}
}

// lineInk gives a line's wash, marker and marker ink.
func lineInk(a *App, k diff.Kind) (wash color4, mark string, markInk color4) {
	th := a.th
	switch k {
	case diff.Added:
		return palette.WithAlpha(th.R.Jade, 0.13), "+", th.R.Jade
	case diff.Deleted:
		return palette.WithAlpha(th.R.Jasper, 0.13), "−", th.R.Jasper
	case diff.NoNewline:
		return color4{}, "", th.R.Fg3
	}
	return color4{}, "", th.R.Fg3
}

func (v *diffView) lineRow(gtx C, a *App, f diff.File, r diffRow, m codeMetrics, width int, act diffActions) D {
	th := a.th
	l := f.Hunks[r.hunk].Lines[r.line]
	h := m.rowH
	wash, mark, markInk := lineInk(a, l.Kind)
	row := image.Rect(0, 0, width, h)
	chosen := v.chosen[r.hunk][r.line]
	changed := l.Kind == diff.Added || l.Kind == diff.Deleted
	if wash.A > 0 {
		fillRect(gtx, row, wash)
	}
	// numbers: old, new
	nums := func(n, x int) {
		if n == 0 {
			return
		}
		s := fmt.Sprint(n)
		dd, cc := lift(gtx, func(gtx C) D { return txt(gtx, th, codeStyle(th), th.R.Fg3, s) })
		place(gtx, image.Pt(x+m.numW-gtx.Dp(6)-dd.Size.X, (h-dd.Size.Y)/2), cc)
	}
	nums(l.Old, 0)
	nums(l.New, m.numW)
	// the gutter chooses lines for partial staging
	if changed && act.onLines != nil {
		c := v.click(&v.rowClick, r.hunk<<20|r.line)
		if c.Clicked(gtx) {
			if v.chosen == nil {
				v.chosen = map[int]diff.Selection{}
			}
			if v.chosen[r.hunk] == nil {
				v.chosen[r.hunk] = diff.Selection{}
			}
			v.chosen[r.hunk][r.line] = !chosen
			chosen = !chosen
		}
		g := gtx
		g.Constraints = layout.Exact(image.Pt(m.gutter, h))
		c.Layout(g, func(gtx C) D {
			if c.Hovered() {
				fillRect(gtx, image.Rect(0, 0, m.gutter, h), th.R.Hover())
			}
			pointer.CursorPointer.Add(gtx.Ops)
			return D{Size: gtx.Constraints.Min}
		})
	}
	if chosen {
		fillRect(gtx, image.Rect(0, 0, gtx.Dp(3), h), th.R.Sel)
		fillRect(gtx, image.Rect(0, 0, m.gutter, h), palette.WithAlpha(th.R.Sel, 0.22))
	}
	vline(gtx, m.numW*2+gtx.Dp(2), 0, h, th.R.Line())
	if mark != "" {
		dd, cc := lift(gtx, func(gtx C) D { return txt(gtx, th, codeStyle(th), markInk, mark) })
		place(gtx, image.Pt(m.numW*2+gtx.Dp(6), (h-dd.Size.Y)/2), cc)
	}
	x0 := m.gutter
	cs := clipRect(gtx, image.Rect(x0, 0, width, h))
	if l.Kind == diff.NoNewline {
		v.code(gtx, a, x0+gtx.Dp(4), h, m, "No newline at end of file", nil, th.R.Fg3)
	} else {
		v.code(gtx, a, x0+gtx.Dp(4)-v.xoff, h, m, l.Text, v.hl[[2]int{r.hunk, r.line}], th.R.Fg)
	}
	cs.Pop()
	return D{Size: row.Size()}
}

// pairRow draws one row of the side-by-side view.
func (v *diffView) pairRow(gtx C, a *App, f diff.File, r diffRow, m codeMetrics, width int) D {
	th := a.th
	h := m.rowH
	half := width / 2
	lines := f.Hunks[r.hunk].Lines
	side := func(x0, w, idx int, old bool) {
		if idx < 0 {
			fillRect(gtx, image.Rect(x0, 0, x0+w, h), th.R.Stone1)
			return
		}
		l := lines[idx]
		wash, mark, markInk := lineInk(a, l.Kind)
		if wash.A > 0 {
			fillRect(gtx, image.Rect(x0, 0, x0+w, h), wash)
		}
		n := l.New
		if old {
			n = l.Old
		}
		if n > 0 {
			s := fmt.Sprint(n)
			dd, cc := lift(gtx, func(gtx C) D { return txt(gtx, th, codeStyle(th), th.R.Fg3, s) })
			place(gtx, image.Pt(x0+m.numW-gtx.Dp(6)-dd.Size.X, (h-dd.Size.Y)/2), cc)
		}
		if mark != "" {
			dd, cc := lift(gtx, func(gtx C) D { return txt(gtx, th, codeStyle(th), markInk, mark) })
			place(gtx, image.Pt(x0+m.numW+gtx.Dp(2), (h-dd.Size.Y)/2), cc)
		}
		cx := x0 + m.numW + m.marker
		cs := clipRect(gtx, image.Rect(cx, 0, x0+w, h))
		if l.Kind == diff.NoNewline {
			v.code(gtx, a, cx, h, m, "No newline at end of file", nil, th.R.Fg3)
		} else {
			v.code(gtx, a, cx-v.xoff, h, m, l.Text, v.hl[[2]int{r.hunk, idx}], th.R.Fg)
		}
		cs.Pop()
	}
	side(0, half, r.left, true)
	side(half, width-half, r.right, false)
	vline(gtx, half, 0, h, th.R.Vein)
	return D{Size: image.Pt(width, h)}
}

// code draws one line of code from x, tabs expanded to four columns, in
// runs of one class each placed on the monospace grid.
func (v *diffView) code(gtx C, a *App, x, h int, m codeMetrics, text string, spans []highlight.Span, base color4) {
	th := a.th
	style := codeStyle(th)
	col := 0
	cols := func(s string) string {
		// expand tabs relative to the current column
		if !strings.Contains(s, "\t") {
			return s
		}
		var b strings.Builder
		c := col
		for _, r := range s {
			if r == '\t' {
				n := 4 - c%4
				b.WriteString(strings.Repeat(" ", n))
				c += n
				continue
			}
			b.WriteRune(r)
			c++
		}
		return b.String()
	}
	right := gtx.Constraints.Max.X + v.xoff
	draw := func(s string, ink color4) {
		s = cols(s)
		n := utf8.RuneCountInString(s)
		px := x + col*m.advance/100
		if trimmed := strings.TrimLeft(s, " "); trimmed != "" && px < right && px+n*m.advance/100 > 0 {
			lead := n - utf8.RuneCountInString(trimmed)
			_, cc := lift(gtx, func(gtx C) D {
				gtx.Constraints.Max.X = 1 << 20
				return kit.Label{Style: style, Color: ink, MaxLines: 1}.Layout(gtx, th, trimmed)
			})
			place(gtx, image.Pt(x+(col+lead)*m.advance/100, (h-gtx.Sp(style.Line))/2), cc)
		}
		col += n
	}
	pos := 0
	for _, s := range spans {
		if s.Start > pos {
			draw(text[pos:s.Start], base)
		}
		draw(text[s.Start:s.End], classInk(a, s.Class, base))
		pos = s.End
	}
	if pos < len(text) {
		draw(text[pos:], base)
	}
	v.maxCols = max(v.maxCols, col)
}

// classInk maps a syntax class to the theme. Colour is kept to a few
// mineral inks so code stays readable on the stone.
func classInk(a *App, c highlight.Class, base color4) color4 {
	th := a.th
	switch c {
	case highlight.Keyword:
		return th.R.Sel
	case highlight.String:
		return th.R.Jade
	case highlight.Comment:
		return th.R.Fg3
	case highlight.Number:
		return th.R.Amber
	case highlight.Function:
		return th.R.Lapis
	case highlight.Type:
		return palette.Mix(th.R.Lapis, th.R.Fg, 0.45)
	case highlight.Operator:
		return th.R.Fg2
	case highlight.Meta:
		return palette.Mix(th.R.Amber, th.R.Fg, 0.4)
	}
	return base
}

func fileText(f diff.File) string {
	var b strings.Builder
	fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", f.OldPath, f.NewPath)
	for _, h := range f.Hunks {
		b.WriteString(hunkText(h))
	}
	return b.String()
}

func hunkText(h diff.Hunk) string {
	var b strings.Builder
	fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@%s\n", h.OldStart, h.OldLines, h.NewStart, h.NewLines, h.Section)
	for _, l := range h.Lines {
		switch l.Kind {
		case diff.Added:
			b.WriteByte('+')
		case diff.Deleted:
			b.WriteByte('-')
		case diff.NoNewline:
			b.WriteString("\\ ")
		default:
			b.WriteByte(' ')
		}
		b.WriteString(l.Text)
		b.WriteByte('\n')
	}
	return b.String()
}

// copyText puts s on the clipboard.
func copyText(gtx C, s string) {
	gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(s))})
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
