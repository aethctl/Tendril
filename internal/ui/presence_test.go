package ui

import (
	"strings"
	"testing"
)

func TestPresencePages(t *testing.T) {
	seen := map[string]bool{}
	for page := pageHome; page < pageCount; page++ {
		p := presenceActivity(page, true)
		if p.Details == "" || p.State == "" || p.SmallAsset == "" || p.SmallText == "" {
			t.Fatalf("incomplete page %d: %+v", page, p)
		}
		if seen[p.SmallAsset] {
			t.Fatalf("duplicate asset for page %d", page)
		}
		seen[p.SmallAsset] = true
	}
	editor := presenceActivity(pageEditor, true)
	if !strings.Contains(editor.Details, "Neovim") || editor.SmallText != "Neovim" || editor == presenceActivity(pageEditor, false) {
		t.Fatalf("incorrect Neovim presence: %+v", editor)
	}
}
