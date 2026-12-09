package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aethctl/tendril/internal/gitx"
)

func TestCatalog(t *testing.T) {
	dir := t.TempDir()
	list, issues := Load(dir)
	if len(issues) != 0 {
		t.Fatalf("catalog validation failed: %v", issues)
	}
	var m Manifest
	for _, candidate := range list {
		if candidate.ID == "rashin" {
			m = candidate
			break
		}
	}
	if m.ID == "" || len(m.Actions) != 3 {
		t.Fatalf("Rashin manifest missing or incomplete: %+v", m)
	}
	builtinCount := len(list)
	if Enabled(m, nil) || !Enabled(m, map[string]string{m.ID: m.Digest}) {
		t.Fatal("approval error")
	}
	if Enabled(m, map[string]string{m.ID: "old-digest"}) {
		t.Fatal("modified plugin retained approval")
	}
	raw, _ := json.Marshal(m)
	if _, err := ValidateInstall(raw, list); err == nil {
		t.Fatal("duplicate ID accepted")
	}
	m.ID = "../escape"
	raw, _ = json.Marshal(m)
	if _, err := Parse(raw); err == nil {
		t.Fatal("invalid ID accepted")
	}
	m.ID = "local-test-plugin"
	for _, p := range list {
		if p.ID == m.ID {
			m.ID = "local-test-plugin-x"
			break
		}
	}
	m.Actions[0].Context = "exec"
	raw, _ = json.Marshal(m)
	if _, err := Parse(raw); err == nil {
		t.Fatal("arbitrary context accepted")
	}
	m.Actions[0].Context = "pull"
	raw, _ = json.Marshal(m)
	if err := os.WriteFile(filepath.Join(dir, m.ID+".json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	list, issues = Load(dir)
	foundLocal := false
	for _, p := range list {
		if p.ID == m.ID && p.Local {
			foundLocal = true
		}
	}
	if len(issues) != 0 || len(list) != builtinCount+1 || !foundLocal {
		t.Fatalf("%+v %v", list, issues)
	}
	if _, err := Parse(append(raw, []byte(" {}")...)); err == nil {
		t.Fatal("trailing object accepted")
	}
}

func TestProvider(t *testing.T) {
	var received int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received++
		if r.Header.Get("Authorization") != "Bearer test-token" || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected request")
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["tools"] != nil || body["model"] != "auto" || body["stream"] != false {
			t.Errorf("unsafe or invalid payload: %v", body)
		}
		if received == 1 {
			fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"summary\":\"Proposed fix\",\"patch\":\"\"}"}}]}`)
		} else {
			fmt.Fprint(w, `{"choices":[{"message":{"content":"ignored","tool_calls":[{"id":"command"}]}}]}`)
		}
	}))
	defer server.Close()
	p := Prowl{base: server.URL, token: "test-token", model: "auto", client: server.Client()}
	action := Action{Result: "patch", Prompt: "Review"}
	got, err := p.Run(context.Background(), action, "context")
	if err != nil || got.Summary != "Proposed fix" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := p.Run(context.Background(), action, "context"); err == nil {
		t.Fatal("tool call accepted")
	}
}

func testRepo(t *testing.T) gitx.Repo {
	t.Helper()
	r := gitx.Repo{Dir: t.TempDir()}
	run := func(args ...string) {
		t.Helper()
		if _, err := r.Run(context.Background(), args...); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-b", "main")
	run("config", "user.email", "test@example.invalid")
	run("config", "user.name", "Tendril Test")
	run("config", "commit.gpgsign", "false")
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(r.Dir, name), []byte("old\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run("add", ".")
	run("commit", "-m", "base")
	return r
}

func TestPatchSafety(t *testing.T) {
	ctx := context.Background()
	r := testRepo(t)
	st, err := r.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s, err := PullSnapshot(ctx, r, st.Oid, []string{"a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	patch := "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-old\n+new\n"
	for _, bad := range []string{strings.ReplaceAll(patch, "a.txt", "b.txt"), strings.ReplaceAll(patch, "a.txt", "../escape"), "diff --git a/a.txt b/a.txt\nold mode 100644\nnew mode 100755\n", patch + "diff --git a/b.txt b/b.txt\n--- a/b.txt\n+++ b/b.txt\n@@ -1 +1 @@\n-old\n+new\n"} {
		if err := s.Validate(ctx, bad); err == nil {
			t.Fatalf("accepted bad patch %q", bad)
		}
	}
	if err := s.Apply(ctx, patch); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(r.Dir, "a.txt"))
	if string(b) != "new\n" {
		t.Fatal(string(b))
	}
	st, err = r.Status(ctx)
	if err != nil || len(st.Changes) != 1 || st.Changes[0].Staged() {
		t.Fatalf("unexpected status %+v %v", st, err)
	}
	if err := s.Apply(ctx, patch); err == nil {
		t.Fatal("stale proposal was accepted")
	}
}

func TestConflictResolution(t *testing.T) {
	ctx := context.Background()
	r := testRepo(t)
	run := func(args ...string) {
		t.Helper()
		if _, err := r.Run(ctx, args...); err != nil {
			t.Fatal(err)
		}
	}
	run("checkout", "-b", "other")
	os.WriteFile(filepath.Join(r.Dir, "a.txt"), []byte("theirs\n"), 0600)
	run("commit", "-am", "theirs")
	run("checkout", "main")
	os.WriteFile(filepath.Join(r.Dir, "a.txt"), []byte("ours\n"), 0600)
	run("commit", "-am", "ours")
	if _, err := r.Run(ctx, "merge", "other"); err == nil {
		t.Fatal("expected conflict")
	}
	s, data, err := ConflictSnapshot(ctx, r, "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(data, "Stage 1:\nold") || !strings.Contains(data, "Stage 2:\nours") || !strings.Contains(data, "Stage 3:\ntheirs") {
		t.Fatal("missing stage data")
	}
	old, err := os.ReadFile(filepath.Join(r.Dir, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(old), "\n"), "\n")
	patch := fmt.Sprintf("diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1,%d +1,2 @@\n", len(lines))
	for _, line := range lines {
		patch += "-" + line + "\n"
	}
	patch += "+ours\n+theirs\n"
	if err := s.Apply(ctx, patch); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(r.Dir, "a.txt"))
	if string(b) != "ours\ntheirs\n" {
		t.Fatal(string(b))
	}
	st, err := r.Status(ctx)
	if err != nil || st.Conflicts() != 1 {
		t.Fatalf("index was modified: %+v %v", st, err)
	}
	if err := s.Validate(ctx, patch); err == nil {
		t.Fatal("stale conflict proposal accepted")
	}
}
