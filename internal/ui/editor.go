package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"os/exec"
	"strings"
	"sync"
	"unicode/utf8"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"github.com/neovim/go-client/nvim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
)

type editorCell struct {
	text string
	attr int
}
type editorAttr struct {
	fg, bg                   int
	reverse, bold, underline bool
}
type editorScreen struct {
	cols, rows, row, col int
	cells                []editorCell
	attrs                map[int]editorAttr
	fg, bg               int
}
type editorSession struct {
	mu       sync.Mutex
	screen   editorScreen
	commands chan func(*nvim.Nvim)
	done     chan struct{}
	err      string
	dir      string
	ready    bool
}
type editorPage struct {
	session           *editorSession
	start, save, quit kit.Plaque
	cols, rows        int
	focus             bool
}

func intValue(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case uint64:
		return int(n)
	case int32:
		return int(n)
	case int8:
		return int(n)
	case int16:
		return int(n)
	case uint8:
		return int(n)
	case uint16:
		return int(n)
	case uint32:
		return int(n)
	case uint:
		return int(n)
	}
	return 0
}
func arrayValue(v any) []any   { a, _ := v.([]any); return a }
func stringValue(v any) string { s, _ := v.(string); return s }
func mapValue(v any, k string) any {
	switch m := v.(type) {
	case map[string]any:
		return m[k]
	case map[any]any:
		return m[k]
	}
	return nil
}
func boolValue(v any) bool { b, _ := v.(bool); return b }
func attrColor(v any) int {
	if v == nil {
		return -1
	}
	return intValue(v)
}

func (s *editorScreen) redraw(updates ...[]any) {
	if s.attrs == nil {
		s.attrs = map[int]editorAttr{}
		s.fg, s.bg = -1, -1
	}
	for _, u := range updates {
		if len(u) == 0 {
			continue
		}
		name := stringValue(u[0])
		for _, payload := range u[1:] {
			p := arrayValue(payload)
			switch name {
			case "grid_resize":
				if len(p) < 3 || intValue(p[0]) != 1 {
					continue
				}
				w, h := intValue(p[1]), intValue(p[2])
				if w < 1 || h < 1 || w > 600 || h > 300 {
					continue
				}
				s.cols, s.rows = w, h
				s.cells = make([]editorCell, w*h)
				for i := range s.cells {
					s.cells[i].text = " "
				}
			case "grid_clear":
				if len(p) > 0 && intValue(p[0]) == 1 {
					for i := range s.cells {
						s.cells[i] = editorCell{text: " "}
					}
				}
			case "default_colors_set":
				if len(p) >= 2 {
					s.fg, s.bg = intValue(p[0]), intValue(p[1])
				}
			case "hl_attr_define":
				if len(p) < 2 {
					continue
				}
				v := p[1]
				s.attrs[intValue(p[0])] = editorAttr{fg: attrColor(mapValue(v, "foreground")), bg: attrColor(mapValue(v, "background")), reverse: boolValue(mapValue(v, "reverse")), bold: boolValue(mapValue(v, "bold")), underline: boolValue(mapValue(v, "underline"))}
			case "grid_cursor_goto":
				if len(p) >= 3 && intValue(p[0]) == 1 {
					s.row, s.col = intValue(p[1]), intValue(p[2])
				}
			case "grid_line":
				if len(p) < 4 || intValue(p[0]) != 1 {
					continue
				}
				row, col := intValue(p[1]), intValue(p[2])
				if row < 0 || row >= s.rows || col < 0 || col >= s.cols {
					continue
				}
				attr := 0
				for _, raw := range arrayValue(p[3]) {
					cell := arrayValue(raw)
					if len(cell) == 0 {
						continue
					}
					if len(cell) > 1 {
						attr = intValue(cell[1])
					}
					repeat := 1
					if len(cell) > 2 {
						repeat = intValue(cell[2])
					}
					for j := 0; j < repeat && col < s.cols; j++ {
						s.cells[row*s.cols+col] = editorCell{stringValue(cell[0]), attr}
						col++
					}
				}
			case "grid_scroll":
				if len(p) < 7 || intValue(p[0]) != 1 {
					continue
				}
				top, bottom, left, right := intValue(p[1]), intValue(p[2]), intValue(p[3]), intValue(p[4])
				dr, dc := intValue(p[5]), intValue(p[6])
				top, bottom = max(0, top), min(s.rows, bottom)
				left, right = max(0, left), min(s.cols, right)
				old := append([]editorCell(nil), s.cells...)
				for r := top; r < bottom; r++ {
					for c := left; c < right; c++ {
						rr, cc := r+dr, c+dc
						v := editorCell{text: " "}
						if rr >= top && rr < bottom && cc >= left && cc < right {
							v = old[rr*s.cols+cc]
						}
						s.cells[r*s.cols+c] = v
					}
				}
			}
		}
	}
}

func (s *editorSession) send(fn func(*nvim.Nvim)) {
	select {
	case <-s.done:
		return
	case s.commands <- fn:
	default:
	}
}

func (e *editorPage) launch(a *App, dir string) {
	if e.session != nil {
		return
	}
	s := &editorSession{commands: make(chan func(*nvim.Nvim), 256), done: make(chan struct{}), dir: dir}
	e.session = s
	e.cols, e.rows = 0, 0
	e.focus = true
	go func() {
		defer func() {
			close(s.done)
			if a.win != nil {
				a.win.Invalidate()
			}
		}()
		fail := func(err error) {
			s.mu.Lock()
			if err != nil {
				s.err = err.Error()
			}
			s.ready = false
			s.mu.Unlock()
			if a.win != nil {
				a.win.Invalidate()
			}
		}
		binary, err := exec.LookPath("nvim")
		if err != nil {
			fail(fmt.Errorf("Neovim is not installed"))
			return
		}
		v, err := nvim.NewChildProcess(nvim.ChildProcessCommand(binary), nvim.ChildProcessArgs("--embed"), nvim.ChildProcessDir(dir), nvim.ChildProcessContext(a.ctx), nvim.ChildProcessServe(false))
		if err != nil {
			fail(err)
			return
		}
		defer v.Close()
		err = v.RegisterHandler("redraw", func(updates ...[]any) {
			s.mu.Lock()
			s.screen.redraw(updates...)
			s.mu.Unlock()
			if a.win != nil {
				a.win.Invalidate()
			}
		})
		if err != nil {
			fail(err)
			return
		}
		served := make(chan error, 1)
		go func() { served <- v.Serve() }()
		if err = v.AttachUI(100, 32, map[string]any{"rgb": true, "ext_linegrid": true}); err != nil {
			fail(err)
			return
		}
		s.mu.Lock()
		s.ready = true
		s.mu.Unlock()
		if a.win != nil {
			a.win.Invalidate()
		}
		for {
			select {
			case <-a.ctx.Done():
				return
			case <-served:
				fail(nil)
				return
			case fn := <-s.commands:
				fn(v)
			}
		}
	}()
}

func nvimKey(k key.Event) string {
	if k.State != key.Press {
		return ""
	}
	special := map[key.Name]string{key.NameEscape: "Esc", key.NameReturn: "CR", key.NameEnter: "CR", key.NameTab: "Tab", key.NameDeleteBackward: "BS", key.NameDeleteForward: "Del", key.NameLeftArrow: "Left", key.NameRightArrow: "Right", key.NameUpArrow: "Up", key.NameDownArrow: "Down", key.NameHome: "Home", key.NameEnd: "End", key.NamePageUp: "PageUp", key.NamePageDown: "PageDown"}
	name, ok := special[k.Name]
	mods := ""
	if k.Modifiers.Contain(key.ModCtrl) {
		mods += "C-"
	}
	if k.Modifiers.Contain(key.ModAlt) {
		mods += "M-"
	}
	if k.Modifiers.Contain(key.ModShift) && (ok || mods != "") {
		mods += "S-"
	}
	if !ok {
		if strings.HasPrefix(string(k.Name), "F") && len(k.Name) > 1 && len(k.Name) <= 3 {
			name = string(k.Name)
			ok = true
		}
		if !ok && mods != "" && utf8.RuneCountInString(string(k.Name)) == 1 {
			name = strings.ToLower(string(k.Name))
			ok = true
		}
		if k.Name == key.NameSpace && mods != "" {
			name = "Space"
			ok = true
		}
	}
	if !ok {
		return ""
	}
	return "<" + mods + name + ">"
}

func rgbOr(v int, fallback color.NRGBA) color.NRGBA {
	if v < 0 || v > 0xffffff {
		return fallback
	}
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}
}

func (e *editorPage) layout(gtx C, a *App) D {
	th := a.th
	if e.session != nil {
		select {
		case <-e.session.done:
			e.session.mu.Lock()
			err := e.session.err
			e.session.mu.Unlock()
			e.session = nil
			if err != "" {
				a.fail(fmt.Errorf("Neovim: %s", err))
			}
		default:
		}
	}
	if e.session == nil {
		e.start.Kind, e.start.Label = kit.PlaqueGold, "Open Neovim"
		if e.start.Clicked(gtx) && a.repo != nil {
			e.launch(a, a.repo.repo.Dir)
		}
		return layout.Center.Layout(gtx, func(gtx C) D {
			return col(gtx, rigid(func(gtx C) D { return glyph(gtx, iCode, 42, th.R.Sel) }), vgap(16),
				rigid(func(gtx C) D { return txt(gtx, th, th.T.Section, th.R.Fg, "Neovim workspace") }), vgap(8),
				rigid(func(gtx C) D {
					msg := "Open a local repository first."
					if a.repo != nil {
						msg = "Uses your installed Neovim and personal configuration."
					}
					return para(gtx, th, th.T.Body, th.R.Fg2, 2, msg)
				}), vgap(18),
				rigid(func(gtx C) D {
					if a.repo == nil {
						return D{}
					}
					return e.start.Layout(gtx, th)
				}))
		})
	}
	s := e.session
	e.save.Kind, e.save.Label = kit.PlaqueQuiet, "Save all"
	e.quit.Kind, e.quit.Label = kit.PlaqueQuiet, "Quit Neovim"
	if e.save.Clicked(gtx) {
		s.send(func(v *nvim.Nvim) { _, _ = v.Input("<Esc>:wall<CR>") })
	}
	if e.quit.Clicked(gtx) {
		s.send(func(v *nvim.Nvim) { _, _ = v.Input("<Esc>:confirm qa<CR>") })
	}
	return layout.Inset{Left: 16, Right: 16, Bottom: 12}.Layout(gtx, func(gtx C) D {
		return col(gtx,
			rigid(func(gtx C) D {
				return row(gtx, flexed(func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg2, s.dir) }), rigid(func(gtx C) D { return e.save.Layout(gtx, th) }), rigid(func(gtx C) D { return e.quit.Layout(gtx, th) }))
			}), vgap(8),
			flexed(func(gtx C) D { return e.grid(gtx, a, s) }))
	})
}

func (e *editorPage) grid(gtx C, a *App, s *editorSession) D {
	th := a.th
	size := gtx.Constraints.Max
	style := monoStyle(th, 13, 19)
	sample, _ := lift(gtx, func(gtx C) D { return txt(gtx, th, style, th.R.Fg, "MMMMMMMMMM") })
	cw, ch := max(1, int(math.Ceil(float64(sample.Size.X)/10))), max(1, sample.Size.Y)
	cols, rows := min(600, max(1, size.X/cw)), min(300, max(1, size.Y/ch))
	s.mu.Lock()
	ready := s.ready
	screen := s.screen
	screen.cells = append([]editorCell(nil), screen.cells...)
	screen.attrs = map[int]editorAttr{}
	for id, at := range s.screen.attrs {
		screen.attrs[id] = at
	}
	s.mu.Unlock()
	if !ready {
		return a.layoutWaiting(gtx, "Starting Neovim")
	}
	if cols != e.cols || rows != e.rows {
		e.cols, e.rows = cols, rows
		s.send(func(v *nvim.Nvim) { _ = v.TryResizeUI(cols, rows) })
	}
	defer clipRect(gtx, image.Rectangle{Max: size}).Pop()
	fillRect(gtx, image.Rectangle{Max: size}, rgbOr(screen.bg, th.R.Ground))
	event.Op(gtx.Ops, e)
	if e.focus {
		gtx.Execute(key.FocusCmd{Tag: e})
		e.focus = false
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: e, Kinds: pointer.Press | pointer.Release | pointer.Scroll, ScrollY: pointer.ScrollRange{Min: -1000, Max: 1000}})
		if !ok {
			break
		}
		if p, ok := ev.(pointer.Event); ok {
			r, c := int(p.Position.Y)/ch, int(p.Position.X)/cw
			if p.Kind == pointer.Press {
				gtx.Execute(key.FocusCmd{Tag: e})
				s.send(func(v *nvim.Nvim) { _ = v.InputMouse("left", "press", "", 1, r, c) })
			}
			if p.Kind == pointer.Release {
				s.send(func(v *nvim.Nvim) { _ = v.InputMouse("left", "release", "", 1, r, c) })
			}
			if p.Kind == pointer.Scroll {
				dir := "down"
				if p.Scroll.Y < 0 {
					dir = "up"
				}
				s.send(func(v *nvim.Nvim) { _ = v.InputMouse("wheel", dir, "", 1, r, c) })
			}
		}
	}
	filters := []event.Filter{key.FocusFilter{Target: e}, key.Filter{Focus: e, Optional: key.ModCtrl | key.ModShift | key.ModAlt}}
	for _, name := range []key.Name{key.NameTab, key.NameReturn, key.NameEnter, key.NameEscape, key.NameLeftArrow, key.NameRightArrow, key.NameUpArrow, key.NameDownArrow, key.NameDeleteBackward, key.NameDeleteForward, key.NameHome, key.NameEnd, key.NamePageUp, key.NamePageDown} {
		filters = append(filters, key.Filter{Focus: e, Name: name, Optional: key.ModCtrl | key.ModShift | key.ModAlt})
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		var input string
		switch v := ev.(type) {
		case key.Event:
			input = nvimKey(v)
		case key.EditEvent:
			input = strings.ReplaceAll(v.Text, "<", "<LT>")
		}
		if input != "" {
			s.send(func(v *nvim.Nvim) { _, _ = v.Input(input) })
		}
	}
	for r := 0; r < min(rows, screen.rows); r++ {
		for c := 0; c < min(cols, screen.cols); {
			start := c
			at := screen.cells[r*screen.cols+c].attr
			var text strings.Builder
			for c < min(cols, screen.cols) && screen.cells[r*screen.cols+c].attr == at {
				cell := screen.cells[r*screen.cols+c]
				if cell.text == "" {
					if c == start || text.Len() == 0 {
						text.WriteByte(' ')
					}
				} else {
					text.WriteString(cell.text)
				}
				c++
			}
			attr, ok := screen.attrs[at]
			if !ok {
				attr = editorAttr{fg: -1, bg: -1}
			}
			fg, bg := rgbOr(attr.fg, rgbOr(screen.fg, th.R.Fg)), rgbOr(attr.bg, rgbOr(screen.bg, th.R.Ground))
			if attr.reverse {
				fg, bg = bg, fg
			}
			rect := image.Rect(start*cw, r*ch, c*cw, (r+1)*ch)
			fillRect(gtx, rect, bg)
			if strings.TrimSpace(text.String()) != "" {
				g := gtx
				g.Constraints = layout.Constraints{Max: rect.Size()}
				st := op.Offset(rect.Min).Push(gtx.Ops)
				cl := clipRect(g, image.Rectangle{Max: rect.Size()})
				font := style
				if attr.bold {
					font = semibold(font)
				}
				txt(g, th, font, fg, text.String())
				cl.Pop()
				st.Pop()
			}
			if attr.underline {
				hairline(gtx, rect.Min.X, rect.Max.X, rect.Max.Y-2, fg)
			}
		}
	}
	if screen.row >= 0 && screen.row < rows && screen.col >= 0 && screen.col < cols {
		strokeCut(gtx, th, image.Rect(screen.col*cw, screen.row*ch, (screen.col+1)*cw, (screen.row+1)*ch), 0, rgbOr(screen.fg, th.R.Sel))
	}
	return D{Size: size}
}
