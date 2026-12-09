package logview

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const sample = "\xef\xbb\xbf2026-12-08T06:00:00.0000000Z ##[group]Run actions/checkout@v4\n" +
	"2026-12-08T06:00:00.1000000Z with:\n" +
	"2026-12-08T06:00:00.2000000Z ##[endgroup]\n" +
	"2026-12-08T06:00:05.0000000Z \x1b[36;1mgo build ./...\x1b[0m\n" +
	"2026-12-08T06:00:09.0000000Z ##[group]Run go test\n" +
	"2026-12-08T06:00:10.0000000Z --- FAIL: TestThing\n" +
	"2026-12-08T06:00:10.5000000Z ##[error]Process completed with exit code 1.\n" +
	"2026-12-08T06:00:11.0000000Z ##[endgroup]\n" +
	"no timestamp here"

func write(t *testing.T, s string) string {
	p := filepath.Join(t.TempDir(), "job.log")
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestIndex(t *testing.T) {
	l, err := Open(context.Background(), write(t, sample))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if l.Len() != 9 {
		t.Fatalf("lines: %d", l.Len())
	}
	if l.Kind(0) != Group || l.Line(0) != "Run actions/checkout@v4" {
		t.Errorf("line 0: %v %q", l.Kind(0), l.Line(0))
	}
	if k, got := l.Kind(1), l.Line(1); k != Plain || got != "with:" {
		t.Errorf("line 1: %v %q", k, got)
	}
	if got := l.Line(3); got != "go build ./..." {
		t.Errorf("ansi not stripped: %q", got)
	}
	if l.Line(8) != "no timestamp here" || !l.Time(8).IsZero() {
		t.Errorf("last line: %q", l.Line(8))
	}
	folds := l.Folds()
	if len(folds) != 2 || folds[0].End != 2 || folds[1].Start != 4 || folds[1].End != 7 || !folds[1].HasError || folds[0].HasError {
		t.Errorf("folds: %+v", folds)
	}
	if e := l.Errors(); len(e) != 1 || e[0] != 6 {
		t.Errorf("errors: %v", e)
	}
	got, _ := l.Search(context.Background(), "fail", 10)
	if len(got) != 1 || got[0] != 5 {
		t.Errorf("search: %v", got)
	}
	steps := l.StepLines([]time.Time{time.Date(2026, 12, 8, 6, 0, 0, 0, time.UTC), time.Date(2026, 12, 8, 6, 0, 9, 0, time.UTC), {}})
	if steps[0] != 0 || steps[1] != 4 || steps[2] != -1 {
		t.Errorf("steps: %v", steps)
	}
}

func TestLargeLogStaysOnDisk(t *testing.T) {
	var b strings.Builder
	for i := range 200000 {
		fmt.Fprintf(&b, "2026-12-08T06:00:00.0000000Z line %d\n", i)
	}
	b.WriteString("2026-12-08T06:00:00.0000000Z " + strings.Repeat("x", 3<<20) + "\n")
	b.WriteString("2026-12-08T06:00:00.0000000Z after the long line\n")
	l, err := Open(context.Background(), write(t, b.String()))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if l.Len() != 200002 {
		t.Fatalf("lines: %d", l.Len())
	}
	if l.Line(123456) != "line 123456" {
		t.Errorf("random access: %q", l.Line(123456))
	}
	if n := len(l.Line(200000)); n > MaxLineBytes {
		t.Errorf("long line kept %d bytes", n)
	}
	if l.Line(200001) != "after the long line" {
		t.Errorf("after long line: %q", l.Line(200001))
	}
}
