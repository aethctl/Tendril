package ui

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"github.com/hinshun/vt10x"
)

func TestTerminalPTY(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("shell unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dir := t.TempDir()
	s, err := startTerminal(ctx, dir, shell, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	s.send("printf '\\033[31mTENDRIL_PTY_OK\\033[0m\\n'; pwd\r")
	for {
		s.term.Lock()
		cols, rows := s.term.Size()
		var screen strings.Builder
		red := false
		for y := 0; y < rows; y++ {
			for x := 0; x < cols; x++ {
				cell := s.term.Cell(x, y)
				screen.WriteRune(cell.Char)
				if cell.Char == 'T' && cell.FG == vt10x.Red {
					red = true
				}
			}
			screen.WriteByte('\n')
		}
		s.term.Unlock()
		if strings.Contains(screen.String(), dir) && red {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("PTY output not rendered: %q", screen.String())
		case <-time.After(20 * time.Millisecond):
		}
	}
	s.send("exit\r")
	select {
	case <-s.done:
	case <-ctx.Done():
		t.Fatal("shell did not exit")
	}
}

func TestTerminalKeys(t *testing.T) {
	for _, tc := range []struct {
		k    key.Event
		app  bool
		want string
	}{
		{key.Event{Name: "C", Modifiers: key.ModCtrl, State: key.Press}, false, "\x03"},
		{key.Event{Name: key.NameUpArrow, State: key.Press}, false, "\x1b[A"},
		{key.Event{Name: key.NameUpArrow, State: key.Press}, true, "\x1bOA"},
		{key.Event{Name: key.NameReturn, State: key.Press}, false, "\r"},
	} {
		if got := terminalKey(tc.k, tc.app); got != tc.want {
			t.Errorf("%v: %q want %q", tc.k, got, tc.want)
		}
	}
}
