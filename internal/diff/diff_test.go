package diff

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const sample = `diff --git a/greet.go b/greet.go
index 1111111..2222222 100644
--- a/greet.go
+++ b/greet.go
@@ -1,5 +1,6 @@ package main
 package main
 
-func hello() string { return "hi" }
+func hello() string { return "hello" }
+func bye() string { return "bye" }
 
 // end
diff --git a/new.txt b/new.txt
new file mode 100644
index 0000000..3333333
--- /dev/null
+++ b/new.txt
@@ -0,0 +1,2 @@
+one
+two
diff --git a/logo.png b/logo.png
index 4444444..5555555 100644
Binary files a/logo.png and b/logo.png differ
diff --git a/old name.txt b/new name.txt
similarity 100%
rename from old name.txt
rename to new name.txt
`

func TestParse(t *testing.T) {
	files := Parse([]byte(sample))
	if len(files) != 4 {
		t.Fatalf("got %d files, want 4", len(files))
	}
	g := files[0]
	if g.Path() != "greet.go" || g.Added != 2 || g.Deleted != 1 || len(g.Hunks) != 1 {
		t.Fatalf("greet.go parsed as %+v", g)
	}
	h := g.Hunks[0]
	if h.OldStart != 1 || h.NewLines != 6 || h.Section != "package main" {
		t.Errorf("hunk header %+v", h)
	}
	// numbering: the added lines take new numbers 3 and 4, the deleted old 3
	var del, add []Line
	for _, l := range h.Lines {
		switch l.Kind {
		case Deleted:
			del = append(del, l)
		case Added:
			add = append(add, l)
		}
	}
	if len(del) != 1 || del[0].Old != 3 || del[0].New != 0 {
		t.Errorf("deleted lines %+v", del)
	}
	if len(add) != 2 || add[0].New != 3 || add[1].New != 4 {
		t.Errorf("added lines %+v", add)
	}
	if n := files[1]; n.Status != 'A' || n.Added != 2 {
		t.Errorf("new file %+v", n)
	}
	if !files[2].Binary {
		t.Errorf("logo.png should be binary")
	}
	if r := files[3]; r.Status != 'R' || r.OldPath != "old name.txt" || r.NewPath != "new name.txt" {
		t.Errorf("rename %+v", r)
	}
}

func TestParsePatch(t *testing.T) {
	f := ParsePatch("a.txt", "@@ -1,2 +1,2 @@\n keep\n-old\n+new\n\\ No newline at end of file")
	if len(f.Hunks) != 1 || f.Added != 1 || f.Deleted != 1 {
		t.Fatalf("parsed %+v", f)
	}
	last := f.Hunks[0].Lines[len(f.Hunks[0].Lines)-1]
	if last.Kind != NoNewline {
		t.Errorf("last line kind %v, want NoNewline", last.Kind)
	}
	if f := ParsePatch("x", ""); len(f.Hunks) != 0 {
		t.Errorf("empty patch gave hunks")
	}
}

func TestMaxLines(t *testing.T) {
	var b strings.Builder
	b.WriteString("@@ -0,0 +1,30000 @@\n")
	for range MaxLines + 10 {
		b.WriteString("+x\n")
	}
	f := ParsePatch("big", b.String())
	if !f.Truncated || f.Added != MaxLines {
		t.Errorf("truncated=%v added=%d", f.Truncated, f.Added)
	}
}

// git runs git in an isolated throwaway repository.
func git(t *testing.T, dir string, stdin []byte, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// TestBuildPatchApplies checks partial patches against real git: staging
// one added line, then unstaging it again with the reverse patch.
func TestBuildPatchApplies(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	git(t, dir, nil, "init", "-q")
	path := filepath.Join(dir, "f.txt")
	os.WriteFile(path, []byte("a\nb\nc\n"), 0o644)
	git(t, dir, nil, "add", "f.txt")
	git(t, dir, nil, "commit", "-qm", "base")
	os.WriteFile(path, []byte("a\nB1\nB2\nc\n"), 0o644) // -b +B1 +B2

	files := Parse([]byte(git(t, dir, nil, "diff")))
	if len(files) != 1 {
		t.Fatalf("diff gave %d files", len(files))
	}
	f := files[0]
	sel := Selection{}
	for i, l := range f.Hunks[0].Lines {
		if l.Kind == Added && l.Text == "B1" || l.Kind == Deleted {
			sel[i] = true
		}
	}
	patch, err := BuildPatch(f, map[int]Selection{0: sel}, false)
	if err != nil {
		t.Fatal(err)
	}
	git(t, dir, patch, "apply", "--cached", "-")
	if got := git(t, dir, nil, "show", ":f.txt"); got != "a\nB1\nc\n" {
		t.Fatalf("index after staging B1: %q", got)
	}

	// unstage B1 again from the staged diff
	staged := Parse([]byte(git(t, dir, nil, "diff", "--cached")))[0]
	sel = Selection{}
	for i, l := range staged.Hunks[0].Lines {
		if l.Kind == Added {
			sel[i] = true
		}
	}
	patch, err = BuildPatch(staged, map[int]Selection{0: sel}, true)
	if err != nil {
		t.Fatal(err)
	}
	git(t, dir, patch, "apply", "--cached", "--reverse", "-")
	if got := git(t, dir, nil, "show", ":f.txt"); got != "a\nc\n" {
		t.Fatalf("index after unstaging B1: %q", got)
	}
	if got, _ := os.ReadFile(path); string(got) != "a\nB1\nB2\nc\n" {
		t.Fatalf("working tree changed: %q", got)
	}
}

func TestBuildPatchRefusesBinary(t *testing.T) {
	if _, err := BuildPatch(File{NewPath: "x", Binary: true}, nil, false); err == nil {
		t.Error("binary patch built")
	}
}
