package gitx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aethctl/tendril/internal/diff"
	"github.com/aethctl/tendril/internal/graph"
)

// isolate gives every test its own HOME and global git config, so nothing
// reads or writes the developer's real configuration or repositories.
func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	cfg := "[user]\n\tname = Tendril Test\n\temail = test@tendril.invalid\n[init]\n\tdefaultBranch = main\n[commit]\n\tgpgsign = false\n"
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

func newRepo(t *testing.T) Repo {
	t.Helper()
	isolate(t)
	r, err := Init(context.Background(), filepath.Join(t.TempDir(), "repo"), "main")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func write(t *testing.T, r Repo, path, content string) {
	t.Helper()
	full := filepath.Join(r.Dir, path)
	os.MkdirAll(filepath.Dir(full), 0o755)
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commit(t *testing.T, r Repo, msg string) string {
	t.Helper()
	ctx := context.Background()
	if err := r.StageAll(ctx); err != nil {
		t.Fatal(err)
	}
	oid, err := r.Commit(ctx, msg, CommitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return oid
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestStatusStageCommit(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	s, err := r.Status(ctx)
	must(t, err)
	if s.Oid != "" || s.Head != "main" {
		t.Fatalf("unborn: %+v", s)
	}
	write(t, r, "a.txt", "one\n")
	write(t, r, "dir/b.txt", "two\n")
	s, _ = r.Status(ctx)
	if len(s.Changes) != 2 || !s.Changes[0].Untracked {
		t.Fatalf("untracked: %+v", s.Changes)
	}
	must(t, r.Stage(ctx, "a.txt"))
	must(t, r.Unstage(ctx, "a.txt")) // before the first commit
	must(t, r.Stage(ctx, "a.txt"))
	s, _ = r.Status(ctx)
	var staged int
	for _, c := range s.Changes {
		if c.Staged() {
			staged++
		}
	}
	if staged != 1 {
		t.Fatalf("staged %d: %+v", staged, s.Changes)
	}
	oid := commit(t, r, "first\n\nbody text")
	if len(oid) != 40 {
		t.Fatal(oid)
	}
	msg, _ := r.HeadMessage(ctx)
	if msg != "first\n\nbody text" {
		t.Fatalf("message %q", msg)
	}
	write(t, r, "a.txt", "one\nchanged\n")
	s, _ = r.Status(ctx)
	if !s.Dirty() || s.Changes[0].Work != 'M' {
		t.Fatalf("modified: %+v", s.Changes)
	}
	if _, err := r.Commit(ctx, "  ", CommitOptions{}); err == nil {
		t.Fatal("empty message must be refused")
	}
}

func TestRenameInStatus(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	write(t, r, "old.txt", strings.Repeat("line\n", 20))
	commit(t, r, "init")
	must(t, os.Rename(filepath.Join(r.Dir, "old.txt"), filepath.Join(r.Dir, "new.txt")))
	must(t, r.StageAll(ctx))
	s, _ := r.Status(ctx)
	if len(s.Changes) != 1 || s.Changes[0].Index != 'R' || s.Changes[0].OrigPath != "old.txt" || s.Changes[0].Path != "new.txt" {
		t.Fatalf("rename: %+v", s.Changes)
	}
}

func TestBranchesAndSwitch(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	write(t, r, "a", "a\n")
	commit(t, r, "a")
	must(t, r.CreateBranch(ctx, "feature/x", "", true))
	if err := r.CreateBranch(ctx, "bad..name", "", false); err == nil {
		t.Fatal("invalid name accepted")
	}
	write(t, r, "b", "b\n")
	commit(t, r, "b")
	must(t, r.RenameBranch(ctx, "feature/x", "feature/y"))
	bs, err := r.Branches(ctx)
	must(t, err)
	var head string
	for _, b := range bs {
		if b.Head {
			head = b.Name
		}
	}
	if head != "feature/y" || len(bs) != 2 {
		t.Fatalf("branches %+v", bs)
	}
	must(t, r.Switch(ctx, Branch{Name: "main"}))
	// unmerged branches are never deleted
	if err := r.DeleteBranch(ctx, "feature/y"); err == nil {
		t.Fatal("deleted an unmerged branch")
	}
}

func TestSwitchRefusesToOverwrite(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	write(t, r, "f", "main\n")
	commit(t, r, "a")
	must(t, r.CreateBranch(ctx, "other", "", true))
	write(t, r, "f", "other\n")
	commit(t, r, "b")
	must(t, r.Switch(ctx, Branch{Name: "main"}))
	write(t, r, "f", "uncommitted\n")
	if err := r.Switch(ctx, Branch{Name: "other"}); err == nil {
		t.Fatal("switch overwrote local changes")
	}
	data, _ := os.ReadFile(filepath.Join(r.Dir, "f"))
	if string(data) != "uncommitted\n" {
		t.Fatal("local change lost")
	}
}

func TestLogStreamAndGraph(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	write(t, r, "a", "1\n")
	commit(t, r, "one")
	must(t, r.CreateBranch(ctx, "side", "", true))
	write(t, r, "b", "1\n")
	commit(t, r, "side work")
	must(t, r.Switch(ctx, Branch{Name: "main"}))
	write(t, r, "c", "1\n")
	commit(t, r, "main work")
	_, err := r.Run(ctx, "merge", "--no-ff", "-m", "merge side", "side")
	must(t, err)
	must(t, r.CreateTag(ctx, "v1.0", "", "release"))

	stream, err := r.Log(ctx, LogOptions{})
	must(t, err)
	defer stream.Close()
	var all []Commit
	for {
		batch, err := stream.Next(2)
		all = append(all, batch...)
		if err == io.EOF {
			break
		}
		must(t, err)
	}
	if len(all) != 4 {
		t.Fatalf("commits %d", len(all))
	}
	top := all[0]
	if len(top.Parents) != 2 || top.Subject != "merge side" {
		t.Fatalf("merge commit %+v", top)
	}
	var sawTag, sawHead bool
	for _, ref := range top.Refs {
		sawTag = sawTag || (ref.Kind == RefTag && ref.Name == "v1.0")
		sawHead = sawHead || (ref.Kind == RefLocal && ref.Head && ref.Name == "main")
	}
	if !sawTag || !sawHead {
		t.Fatalf("refs %+v", top.Refs)
	}
	l := graph.New()
	for _, c := range all {
		l.Add(c.Oid, c.Parents)
	}
	if l.MaxWidth() != 2 {
		t.Fatalf("graph width %d", l.MaxWidth())
	}

	d, err := r.Show(ctx, all[len(all)-1].Oid)
	must(t, err)
	if len(d.Files) != 1 || d.Files[0].Path != "a" || d.Files[0].Status != 'A' || d.Files[0].Added != 1 {
		t.Fatalf("root commit files %+v", d.Files)
	}
}

func TestPartialStaging(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	var base strings.Builder
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&base, "line %d\n", i)
	}
	write(t, r, "f.txt", base.String())
	commit(t, r, "base")
	changed := strings.Replace(base.String(), "line 2\n", "line 2 edited\n", 1)
	changed = strings.Replace(changed, "line 28\n", "line 28 edited\n", 1)
	write(t, r, "f.txt", changed)

	files, _, err := r.Diff(ctx, DiffTarget{})
	must(t, err)
	if len(files) != 1 || len(files[0].Hunks) != 2 {
		t.Fatalf("want two hunks: %+v", files)
	}
	// stage only the second hunk
	patch, err := diff.BuildPatch(files[0], map[int]diff.Selection{1: nil}, false)
	must(t, err)
	must(t, r.ApplyToIndex(ctx, patch, false))
	cached, _, _ := r.Diff(ctx, DiffTarget{Cached: true})
	if len(cached) != 1 || len(cached[0].Hunks) != 1 || cached[0].Hunks[0].Lines[3].Text != "line 28" {
		t.Fatalf("cached after hunk stage: %+v", cached)
	}
	// stage one line of the first hunk: just the deletion of "line 2"
	files, _, _ = r.Diff(ctx, DiffTarget{})
	h := files[0].Hunks[0]
	del := -1
	for i, l := range h.Lines {
		if l.Kind == diff.Deleted {
			del = i
		}
	}
	patch, err = diff.BuildPatch(files[0], map[int]diff.Selection{0: {del: true}}, false)
	must(t, err)
	must(t, r.ApplyToIndex(ctx, patch, false))
	idx, _ := r.Run(ctx, "show", ":f.txt")
	if strings.Contains(string(idx), "line 2\n") || strings.Contains(string(idx), "line 2 edited") {
		t.Fatalf("index should have dropped line 2 only:\n%s", idx)
	}
	// unstage that hunk again with a reverse patch
	cached, _, _ = r.Diff(ctx, DiffTarget{Cached: true})
	patch, err = diff.BuildPatch(cached[0], map[int]diff.Selection{0: nil}, true)
	must(t, err)
	must(t, r.ApplyToIndex(ctx, patch, true))
	idx, _ = r.Run(ctx, "show", ":f.txt")
	if !strings.Contains(string(idx), "line 2\n") || !strings.Contains(string(idx), "line 28 edited") {
		t.Fatalf("reverse apply:\n%s", idx)
	}
	// the working tree was never touched
	data, _ := os.ReadFile(filepath.Join(r.Dir, "f.txt"))
	if string(data) != changed {
		t.Fatal("working tree changed by staging")
	}

	// discard the first unstaged hunk in the working tree only
	files, _, _ = r.Diff(ctx, DiffTarget{})
	patch, err = diff.BuildPatch(files[0], map[int]diff.Selection{0: nil}, false)
	must(t, err)
	must(t, r.DiscardPatch(ctx, patch))
	data, _ = os.ReadFile(filepath.Join(r.Dir, "f.txt"))
	if strings.Contains(string(data), "line 2 edited") || !strings.Contains(string(data), "line 28 edited") {
		t.Fatalf("discard hunk:\n%s", data)
	}
}

func TestStashAndWorktrees(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	write(t, r, "a", "1\n")
	commit(t, r, "init")
	write(t, r, "a", "2\n")
	write(t, r, "new", "x\n")
	must(t, r.StashPush(ctx, "wip", true))
	s, _ := r.Status(ctx)
	if s.Dirty() {
		t.Fatal("stash left changes")
	}
	st, err := r.Stashes(ctx)
	must(t, err)
	if len(st) != 1 || !strings.Contains(st[0].Message, "wip") {
		t.Fatalf("stashes %+v", st)
	}
	must(t, r.StashApply(ctx, st[0].Ref))
	st, _ = r.Stashes(ctx)
	if len(st) != 1 {
		t.Fatal("apply must keep the stash")
	}
	s, _ = r.Status(ctx)
	if s.Stashes != 1 || len(s.Changes) != 2 {
		t.Fatalf("after apply %+v", s)
	}

	wt := filepath.Join(t.TempDir(), "wt")
	must(t, r.AddWorktree(ctx, wt, "wt-branch", true))
	list, err := r.Worktrees(ctx)
	must(t, err)
	if len(list) != 2 || list[1].Branch != "wt-branch" {
		t.Fatalf("worktrees %+v", list)
	}
	os.WriteFile(filepath.Join(wt, "dirty"), []byte("x"), 0o644)
	if err := r.RemoveWorktree(ctx, wt); err == nil {
		t.Fatal("removed a dirty worktree")
	}
}

func TestConflictDetection(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	write(t, r, "f", "base\n")
	commit(t, r, "base")
	must(t, r.CreateBranch(ctx, "b", "", true))
	write(t, r, "f", "theirs\n")
	commit(t, r, "theirs")
	must(t, r.Switch(ctx, Branch{Name: "main"}))
	write(t, r, "f", "ours\n")
	commit(t, r, "ours")
	r.Run(ctx, "merge", "b") // fails with a conflict
	s, err := r.Status(ctx)
	must(t, err)
	if s.Operation != OpMerge || s.Conflicts() != 1 {
		t.Fatalf("conflict: op=%q %+v", s.Operation, s.Changes)
	}
	must(t, r.Abort(ctx, OpMerge))
	s, _ = r.Status(ctx)
	if s.Operation != OpNone || s.Dirty() {
		t.Fatalf("after abort %+v", s)
	}
}

func TestRemotesAndSlug(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	must(t, r.AddRemote(ctx, "upstream", "git@github.com:octo/hello.git"))
	must(t, r.AddRemote(ctx, "origin", "https://github.com/me/hello"))
	if slug := r.GitHubSlug(ctx); slug != "me/hello" {
		t.Fatalf("slug %q", slug)
	}
	must(t, r.RenameRemote(ctx, "upstream", "up"))
	rs, _ := r.Remotes(ctx)
	if len(rs) != 2 {
		t.Fatalf("remotes %+v", rs)
	}
	for _, u := range []string{"https://gitlab.com/a/b", "https://github.com/a", ""} {
		if SlugFromURL(u) != "" {
			t.Fatalf("%q is not a github repo", u)
		}
	}
}

func TestFetchPushPullWithLocalRemote(t *testing.T) {
	ctx := context.Background()
	isolate(t)
	bare := filepath.Join(t.TempDir(), "remote.git")
	_, err := Repo{Dir: t.TempDir()}.Run(ctx, "init", "--bare", "-b", "main", bare)
	must(t, err)
	a, err := Clone(ctx, bare, filepath.Join(t.TempDir(), "a"), nil)
	must(t, err)
	write(t, a, "x", "1\n")
	commit(t, a, "x")
	must(t, a.Push(ctx, "origin", "main", true, nil))
	b, err := Clone(ctx, bare, filepath.Join(t.TempDir(), "b"), nil)
	must(t, err)
	write(t, a, "x", "2\n")
	commit(t, a, "x2")
	must(t, a.Push(ctx, "", "", false, nil))
	must(t, b.Fetch(ctx, nil))
	s, _ := b.Status(ctx)
	if s.Behind != 1 {
		t.Fatalf("behind %d", s.Behind)
	}
	must(t, b.Pull(ctx, nil))
	// diverge and check push refuses rather than forcing
	write(t, a, "x", "3\n")
	commit(t, a, "x3")
	must(t, a.Push(ctx, "", "", false, nil))
	write(t, b, "y", "1\n")
	commit(t, b, "y")
	if err := b.Push(ctx, "", "", false, nil); err == nil || !strings.Contains(err.Error(), "never force") {
		t.Fatalf("push of a diverged branch: %v", err)
	}
	if err := b.Pull(ctx, nil); err == nil || !strings.Contains(err.Error(), "diverged") {
		t.Fatalf("pull of a diverged branch: %v", err)
	}
}

func TestTreeAndBlob(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	write(t, r, "README.md", "# hi\n")
	write(t, r, "src/main.go", "package main\n")
	commit(t, r, "init")
	entries, err := r.Tree(ctx, "HEAD", "")
	must(t, err)
	if len(entries) != 2 || !entries[0].Dir || entries[0].Name != "src" {
		t.Fatalf("tree %+v", entries)
	}
	data, trunc, err := r.ReadBlob(ctx, "HEAD", "README.md", 3)
	must(t, err)
	if string(data) != "# h" || !trunc {
		t.Fatalf("blob %q %v", data, trunc)
	}
}

func TestLargeHistoryStreams(t *testing.T) {
	if testing.Short() {
		t.Skip("large history")
	}
	ctx := context.Background()
	r := newRepo(t)
	// build 3000 commits quickly with fast-import
	var b strings.Builder
	for i := 1; i <= 3000; i++ {
		fmt.Fprintf(&b, "commit refs/heads/main\nmark :%d\ncommitter T <t@t> %d +0000\ndata %d\n%s\n", i, 1700000000+i, len(fmt.Sprint("c", i)), fmt.Sprint("c", i))
		if i > 1 {
			fmt.Fprintf(&b, "from :%d\n", i-1)
		}
		fmt.Fprintf(&b, "M 644 inline f\ndata %d\n%d\n\n", len(fmt.Sprint(i))+1, i)
	}
	_, err := r.RunInput(ctx, strings.NewReader(b.String()), "fast-import", "--quiet")
	must(t, err)
	stream, err := r.Log(ctx, LogOptions{})
	must(t, err)
	first, err := stream.Next(100)
	must(t, err)
	stream.Close() // the rest is never read
	if len(first) != 100 || first[0].Subject != "c3000" {
		t.Fatalf("first page %d %q", len(first), first[0].Subject)
	}
}

// TestLogUnknownRevision makes sure git's failure reaches the caller rather
// than reading as an empty history.
func TestLogUnknownRevision(t *testing.T) {
	r := newRepo(t)
	write(t, r, "a", "1\n")
	commit(t, r, "one")
	s, err := r.Log(context.Background(), LogOptions{Revs: []string{"no-such-branch"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, err = s.Next(10)
	var gerr *Error
	if !errors.As(err, &gerr) || !strings.Contains(gerr.Error(), "no-such-branch") {
		t.Fatalf("got %v, want a git error naming the revision", err)
	}
}
