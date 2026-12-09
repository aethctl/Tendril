package ui

import (
	"bufio"
	"context"
	"image"
	"image/color"
	"math"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"github.com/creack/pty"
	"github.com/hinshun/vt10x"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
)

type terminalSession struct {
	term  vt10x.Terminal
	file  *os.File
	cmd   *exec.Cmd
	dir   string
	done  chan struct{}
	once  sync.Once
	input chan string
}

func startTerminal(ctx context.Context, dir, shell string, wake func()) (*terminalSession, error) {
	if shell == "" {
		var err error
		shell, err = exec.LookPath("sh")
		if err != nil {
			return nil, err
		}
	}
	cmd := exec.CommandContext(ctx, shell)
	cmd.Dir = dir
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "TERM=") && !strings.HasPrefix(v, "COLORTERM=") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "TERM=xterm-256color")
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 80, Rows: 24})
	if err != nil {
		return nil, err
	}
	s := &terminalSession{file: f, cmd: cmd, dir: dir, done: make(chan struct{}), input: make(chan string, 128)}
	s.term = vt10x.New(vt10x.WithSize(80, 24), vt10x.WithWriter(f))
	go func() {
		defer wake()
		defer close(s.done)
		defer f.Close()
		r := bufio.NewReader(f)
		for s.term.Parse(r) == nil {
			wake()
		}
		_ = cmd.Wait()
	}()
	go func() {
		for {
			select {
			case <-s.done:
				return
			case v := <-s.input:
				if _, err := f.WriteString(v); err != nil {
					return
				}
			}
		}
	}()
	return s, nil
}
func (s *terminalSession) close() {
	s.once.Do(func() {
		select {
		case <-s.done:
			return
		default:
		}
		_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGHUP)
		_ = s.file.Close()
	})
}
func (s *terminalSession) send(v string) {
	select {
	case <-s.done:
	case s.input <- v:
	default:
	}
}

type terminalPage struct {
	session     *terminalSession
	start, stop kit.Plaque
	cols, rows  int
	focus       bool
}

func (p *terminalPage) close() {
	if p.session != nil {
		p.session.close()
	}
}
func (p *terminalPage) layout(gtx C, a *App) D {
	th := a.th
	dir, _ := os.UserHomeDir()
	if a.repo != nil {
		dir = a.repo.repo.Dir
	}
	p.start.Kind, p.start.Label = kit.PlaqueGold, "Open shell"
	p.stop.Kind, p.stop.Label = kit.PlaqueQuiet, "Close shell"
	if p.session != nil {
		select {
		case <-p.session.done:
			p.session = nil
		default:
		}
	}
	if p.session == nil {
		if p.start.Clicked(gtx) {
			s, err := startTerminal(a.ctx, dir, os.Getenv("SHELL"), func() {
				if a.win != nil {
					a.win.Invalidate()
				}
			})
			if err != nil {
				a.fail(err)
			} else {
				p.session = s
				p.focus = true
				p.cols, p.rows = 0, 0
			}
		}
		return layout.Center.Layout(gtx, func(g C) D {
			return col(g, rigid(func(g C) D { return txt(g, th, th.T.Section, th.R.Fg, "Integrated terminal") }), vgap(10), rigid(func(g C) D { return txt(g, th, th.T.Detail, th.R.Fg2, dir) }), vgap(14), rigid(func(g C) D { return p.start.Layout(g, th) }))
		})
	}
	s := p.session
	if p.stop.Clicked(gtx) {
		a.ask("Close terminal?", "The running shell and its foreground jobs will be interrupted.", "Close terminal", true, "", func() {
			s.close()
			if p.session == s {
				p.session = nil
			}
		})
	}
	return layout.Inset{Left: 16, Right: 16, Bottom: 12}.Layout(gtx, func(g C) D {
		return col(g, rigid(func(g C) D {
			return row(g, flexed(func(g C) D { return txt(g, th, th.T.Caption, th.R.Fg2, s.dir) }), rigid(func(g C) D { return p.stop.Layout(g, th) }))
		}), vgap(8), flexed(func(g C) D { return p.grid(g, a, s) }))
	})
}
func terminalKey(k key.Event, appCursor bool) string {
	if k.State != key.Press {
		return ""
	}
	name := string(k.Name)
	if k.Modifiers.Contain(key.ModCtrl) {
		if len(name) == 1 {
			b := name[0]
			if b >= 'a' && b <= 'z' {
				b -= 32
			}
			if b >= '@' && b <= '_' {
				return string(rune(b & 31))
			}
		}
		if k.Name == key.NameSpace {
			return "\x00"
		}
	}
	arrows := map[key.Name]string{key.NameUpArrow: "A", key.NameDownArrow: "B", key.NameRightArrow: "C", key.NameLeftArrow: "D"}
	if v := arrows[k.Name]; v != "" {
		prefix := "\x1b["
		if appCursor {
			prefix = "\x1bO"
		}
		return prefix + v
	}
	special := map[key.Name]string{key.NameReturn: "\r", key.NameEnter: "\r", key.NameEscape: "\x1b", key.NameTab: "\t", key.NameDeleteBackward: "\x7f", key.NameDeleteForward: "\x1b[3~", key.NameHome: "\x1b[H", key.NameEnd: "\x1b[F", key.NamePageUp: "\x1b[5~", key.NamePageDown: "\x1b[6~", key.NameF1: "\x1bOP", key.NameF2: "\x1bOQ", key.NameF3: "\x1bOR", key.NameF4: "\x1bOS", key.NameF5: "\x1b[15~", key.NameF6: "\x1b[17~", key.NameF7: "\x1b[18~", key.NameF8: "\x1b[19~", key.NameF9: "\x1b[20~", key.NameF10: "\x1b[21~", key.NameF11: "\x1b[23~", key.NameF12: "\x1b[24~"}
	if v := special[k.Name]; v != "" {
		return v
	}
	if k.Modifiers.Contain(key.ModAlt) && len(name) == 1 {
		return "\x1b" + strings.ToLower(name)
	}
	return ""
}
func terminalColor(v vt10x.Color, fallback color.NRGBA) color.NRGBA {
	if v >= vt10x.DefaultFG {
		return fallback
	}
	n := int(v)
	base := [16]uint32{0x000000, 0xcd3131, 0x0dbc79, 0xe5e510, 0x2472c8, 0xbc3fbc, 0x11a8cd, 0xe5e5e5, 0x666666, 0xf14c4c, 0x23d18b, 0xf5f543, 0x3b8eea, 0xd670d6, 0x29b8db, 0xffffff}
	if n < 16 {
		return rgbOr(int(base[n]), fallback)
	}
	if n < 232 {
		n -= 16
		levels := [6]uint8{0, 95, 135, 175, 215, 255}
		return color.NRGBA{R: levels[n/36], G: levels[n/6%6], B: levels[n%6], A: 255}
	}
	if n < 256 {
		c := uint8(8 + (n-232)*10)
		return color.NRGBA{R: c, G: c, B: c, A: 255}
	}
	return rgbOr(n, fallback)
}
func (p *terminalPage) grid(gtx C, a *App, s *terminalSession) D {
	th := a.th
	size := gtx.Constraints.Max
	style := monoStyle(th, 13, 19)
	sample, _ := lift(gtx, func(g C) D { return txt(g, th, style, th.R.Fg, "MMMMMMMMMM") })
	cw, ch := max(1, int(math.Ceil(float64(sample.Size.X)/10))), max(1, sample.Size.Y)
	cols, rows := min(500, max(1, size.X/cw)), min(200, max(1, size.Y/ch))
	if cols != p.cols || rows != p.rows {
		p.cols, p.rows = cols, rows
		s.term.Resize(cols, rows)
		_ = pty.Setsize(s.file, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	}
	s.term.Lock()
	sc, sr := s.term.Size()
	cursor := s.term.Cursor()
	visible := s.term.CursorVisible()
	mode := s.term.Mode()
	cells := make([]vt10x.Glyph, sc*sr)
	for y := 0; y < sr; y++ {
		for x := 0; x < sc; x++ {
			cells[y*sc+x] = s.term.Cell(x, y)
		}
	}
	s.term.Unlock()
	defer clipRect(gtx, image.Rectangle{Max: size}).Pop()
	fillRect(gtx, image.Rectangle{Max: size}, th.R.Ground)
	event.Op(gtx.Ops, p)
	if p.focus {
		gtx.Execute(key.FocusCmd{Tag: p})
		p.focus = false
	}
	for {
		_, ok := gtx.Event(pointer.Filter{Target: p, Kinds: pointer.Press})
		if !ok {
			break
		}
		gtx.Execute(key.FocusCmd{Tag: p})
	}
	filters := []event.Filter{key.FocusFilter{Target: p}, key.Filter{Focus: p, Optional: key.ModCtrl | key.ModShift | key.ModAlt}}
	for _, n := range []key.Name{key.NameReturn, key.NameEnter, key.NameEscape, key.NameTab, key.NameDeleteBackward, key.NameDeleteForward, key.NameUpArrow, key.NameDownArrow, key.NameLeftArrow, key.NameRightArrow, key.NameHome, key.NameEnd, key.NamePageUp, key.NamePageDown, key.NameF1, key.NameF2, key.NameF3, key.NameF4, key.NameF5, key.NameF6, key.NameF7, key.NameF8, key.NameF9, key.NameF10, key.NameF11, key.NameF12} {
		filters = append(filters, key.Filter{Focus: p, Name: n, Optional: key.ModCtrl | key.ModShift | key.ModAlt})
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		switch v := ev.(type) {
		case key.Event:
			if k := terminalKey(v, mode&vt10x.ModeAppCursor != 0); k != "" {
				s.send(k)
			}
		case key.EditEvent:
			s.send(v.Text)
		}
	}
	for y := 0; y < min(sr, rows); y++ {
		for x := 0; x < min(sc, cols); {
			first := x
			cell := cells[y*sc+x]
			var text strings.Builder
			for x < min(sc, cols) {
				c := cells[y*sc+x]
				if c.FG != cell.FG || c.BG != cell.BG || c.Mode != cell.Mode {
					break
				}
				if c.Char == 0 {
					text.WriteByte(' ')
				} else {
					text.WriteRune(c.Char)
				}
				x++
			}
			rect := image.Rect(first*cw, y*ch, x*cw, (y+1)*ch)
			fg, bg := terminalColor(cell.FG, th.R.Fg), terminalColor(cell.BG, th.R.Ground)
			fillRect(gtx, rect, bg)
			if strings.TrimSpace(text.String()) != "" {
				g := gtx
				g.Constraints = layout.Constraints{Max: rect.Size()}
				st := op.Offset(rect.Min).Push(gtx.Ops)
				cl := clipRect(g, image.Rectangle{Max: rect.Size()})
				txt(g, th, style, fg, text.String())
				cl.Pop()
				st.Pop()
			}
		}
	}
	if visible && cursor.X < cols && cursor.Y < rows {
		strokeCut(gtx, th, image.Rect(cursor.X*cw, cursor.Y*ch, (cursor.X+1)*cw, (cursor.Y+1)*ch), 0, th.R.Fg)
	}
	return D{Size: size}
}
