package ui

import "testing"

func TestParseMarkdown(t *testing.T) {
	src := "# Title\n\nSome **bold** and [a link](https://x) and `code`.\n\n" +
		"- one\n- [x] done\n  - nested\n1. first\n\n" +
		"```go\nfunc main() {}\n```\n\n> quoted\n\n---\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\nSetext\n======\n<!-- hidden -->\n"
	blocks := parseMarkdown(src)
	var kinds []mdKind
	for _, b := range blocks {
		kinds = append(kinds, b.kind)
	}
	want := []mdKind{mdHeading, mdPara, mdItem, mdItem, mdItem, mdItem, mdCode, mdQuote, mdRule, mdTable, mdHeading}
	if len(kinds) != len(want) {
		t.Fatalf("kinds %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("block %d is %v, want %v (all %v)", i, kinds[i], want[i], kinds)
		}
	}
	if blocks[1].text != "Some bold and a link and code." {
		t.Errorf("inline flattened to %q", blocks[1].text)
	}
	if blocks[4].level <= blocks[3].level {
		t.Errorf("nested item not deeper: %d vs %d", blocks[4].level, blocks[3].level)
	}
	if blocks[6].lang != "go" || len(blocks[6].lines) != 1 {
		t.Errorf("code block %+v", blocks[6])
	}
	if blocks[10].text != "Setext" || blocks[10].level != 1 {
		t.Errorf("setext heading %+v", blocks[10])
	}
}
