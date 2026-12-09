package ui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/neovim/go-client/nvim"
)

func TestRichReadme(t *testing.T) {
	src := "<div align=\"center\">\n\n<img src=\"assets/logo.png\" alt=\"Logo\" />\n\n# Title\n\n[![Build](https://example.org/badge.svg)](https://example.org/build)\n\nHello &middot; world\n\n</div>\n\n<table><tr><td><img src=\"one.webp\"></td><td><img src=\"two.png\"></td></tr></table>\n\n<script>untrusted()</script>"
	blocks := parseRichReadme(src)
	var images []string
	var content strings.Builder
	for _, b := range blocks {
		content.WriteString(b.text)
		for _, i := range b.images {
			images = append(images, i.source)
		}
	}
	if len(images) != 4 || images[0] != "assets/logo.png" || images[1] != "https://example.org/badge.svg" {
		t.Fatalf("unexpected images: %v", images)
	}
	if !strings.Contains(content.String(), "Hello · world") || strings.Contains(content.String(), "untrusted()") {
		t.Fatalf("unexpected text: %q", content.String())
	}
}
func TestReadmeAssetResolution(t *testing.T) {
	for _, tc := range []struct {
		src, file, want string
		relative        bool
	}{
		{"../images/hello%20world.png", "docs/README.md", "images/hello world.png", true},
		{"/assets/logo.svg", "docs/README.md", "assets/logo.svg", true},
		{"https://example.org/a.svg", "README.md", "https://example.org/a.svg", false},
	} {
		got, relative, err := resolveReadmeImage(tc.src, tc.file)
		if err != nil || got != tc.want || relative != tc.relative {
			t.Fatalf("%+v got %q %t %v", tc, got, relative, err)
		}
	}
	for _, u := range []string{"file:///etc/passwd", "http://localhost/a", "//localhost/a", "../../secret", "javascript:alert(1)"} {
		if _, _, err := resolveReadmeImage(u, "README.md"); err == nil {
			t.Fatalf("accepted %s", u)
		}
	}
}
func TestSVGDimensions(t *testing.T) {
	w, h := svgDimensions([]byte("<svg width=\"120\" height=\"20\"></svg>"))
	if w != 120 || h != 20 {
		t.Fatalf("%d x %d", w, h)
	}
}
func TestEmbeddedNeovimRPC(t *testing.T) {
	binary, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("Neovim not installed")
	}
	dir := t.TempDir()
	config := filepath.Join(dir, "init.vim")
	if err := os.WriteFile(config, []byte("let g:tendril_test_config = 42\nset number\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	v, err := nvim.NewChildProcess(nvim.ChildProcessCommand(binary), nvim.ChildProcessArgs("--embed", "-u", config, "-i", "NONE", "-n"), nvim.ChildProcessDir(dir), nvim.ChildProcessContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	var mu sync.Mutex
	var screen editorScreen
	err = v.RegisterHandler("redraw", func(updates ...[]any) { mu.Lock(); screen.redraw(updates...); mu.Unlock() })
	if err != nil {
		t.Fatal(err)
	}
	if err = v.AttachUI(80, 24, map[string]any{"rgb": true, "ext_linegrid": true}); err != nil {
		t.Fatal(err)
	}
	var value int
	if err = v.Eval("g:tendril_test_config", &value); err != nil || value != 42 {
		t.Fatalf("config not loaded: %d %v", value, err)
	}
	if _, err = v.Input("iTendril RPC test<Esc>"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		var contents strings.Builder
		for _, c := range screen.cells {
			contents.WriteString(c.text)
		}
		w, h := screen.cols, screen.rows
		mu.Unlock()
		if w == 80 && h == 24 && strings.Contains(contents.String(), "Tendril RPC test") {
			if err := v.Command("w " + filepath.Join(dir, "scratch.txt")); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(dir, "scratch.txt"))
			if err != nil || !strings.Contains(string(data), "Tendril RPC test") {
				t.Fatalf("file write: %q %v", data, err)
			}
			_ = v.Command("qa!")
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("embedded screen did not receive edited text")
}
