package highlight

import "testing"

func TestGoLines(t *testing.T) {
	lines := []string{"package main", "", "/* a", "b */", `func f() string { return "x" }`}
	spans := Lines("main.go", lines)
	if spans == nil {
		t.Fatal("go not highlighted")
	}
	has := func(line int, c Class, text string) bool {
		for _, s := range spans[line] {
			if s.Class == c && lines[line][s.Start:s.End] == text {
				return true
			}
		}
		return false
	}
	if !has(0, Keyword, "package") {
		t.Errorf("line 0: %+v", spans[0])
	}
	if !has(2, Comment, "/* a") || !has(3, Comment, "b */") {
		t.Errorf("block comment across lines: %+v %+v", spans[2], spans[3])
	}
	if !has(4, String, `"x"`) || !has(4, Function, "f") {
		t.Errorf("line 4: %+v", spans[4])
	}
	for i, l := range spans {
		for _, s := range l {
			if s.Start < 0 || s.End > len(lines[i]) || s.Start >= s.End {
				t.Fatalf("bad span %+v on line %d", s, i)
			}
		}
	}
}

func TestUnknownAndHuge(t *testing.T) {
	if Lines("notes.unknownext", []string{"x"}) != nil {
		t.Error("unknown language highlighted")
	}
	big := make([]string, 0, 20000)
	for range 20000 {
		big = append(big, "var x = 1234567890123456789012345678901234567890")
	}
	if Lines("a.go", big) != nil {
		t.Error("oversized text highlighted")
	}
}
