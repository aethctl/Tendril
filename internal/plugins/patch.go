package plugins

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/aethctl/tendril/internal/gitx"
)

type Snapshot struct {
	Repo      gitx.Repo
	Head      string
	Conflict  string
	allowed   map[string]bool
	hash      [32]byte
	files     map[string][32]byte
	operation gitx.Operation
}

func validPath(path string) bool {
	return path != "" && filepath.IsLocal(path) && filepath.Clean(path) == path && !strings.ContainsAny(path, "\x00\n\r\t\\") && path != ".git" && !strings.HasPrefix(path, ".git/") && !strings.Contains(path, "/.git/")
}

func readText(repo gitx.Repo, path string) ([]byte, error) {
	if !validPath(path) {
		return nil, errors.New("invalid repository path")
	}
	root, err := os.OpenRoot(repo.Dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxContext {
		return nil, errors.New("only small regular text files are supported")
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxContext+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxContext || !utf8.Valid(b) || bytes.ContainsRune(b, 0) {
		return nil, errors.New("file is too large or not UTF-8 text")
	}
	return b, nil
}

func PullSnapshot(ctx context.Context, repo gitx.Repo, head string, paths []string) (Snapshot, error) {
	s := Snapshot{Repo: repo, Head: head, allowed: map[string]bool{}, files: map[string][32]byte{}}
	if err := s.check(ctx); err != nil {
		return s, err
	}
	for _, path := range paths {
		if !validPath(path) {
			continue
		}
		data, err := readText(repo, path)
		if err != nil {
			continue
		}
		s.allowed[path] = true
		s.files[path] = sha256.Sum256(data)
	}
	if len(s.allowed) == 0 {
		return s, errors.New("no supported changed text files")
	}
	return s, s.check(ctx)
}

func (s Snapshot) AllowedPaths() []string {
	out := make([]string, 0, len(s.allowed))
	for path := range s.allowed {
		out = append(out, path)
	}
	sort.Strings(out)
	return out
}

// Source adds full local file context when it fits the request budget.
func (s Snapshot) Source(ctx context.Context, budget int) (map[string]string, error) {
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, path := range s.AllowedPaths() {
		if budget <= 0 {
			break
		}
		b, err := readText(s.Repo, path)
		if err != nil {
			return nil, err
		}
		encoded, _ := json.Marshal(map[string]string{path: string(b)})
		if len(encoded)+2 > budget {
			continue
		}
		out[path] = string(b)
		budget -= len(encoded) + 2
	}
	return out, nil
}

func ConflictSnapshot(ctx context.Context, repo gitx.Repo, path string) (Snapshot, string, error) {
	s := Snapshot{Repo: repo, Conflict: path, allowed: map[string]bool{path: true}}
	st, err := repo.Status(ctx)
	if err != nil {
		return s, "", err
	}
	s.Head = st.Oid
	s.operation = st.Operation
	found := false
	for _, c := range st.Changes {
		if c.Path == path && c.Conflict && !c.Submodule {
			found = true
		}
	}
	if !found {
		return s, "", errors.New("selected file is not conflicted")
	}
	b, err := readText(repo, path)
	if err != nil {
		return s, "", err
	}
	stages, err := repo.Run(ctx, "--literal-pathspecs", "ls-files", "-u", "--", path)
	if err != nil {
		return s, "", err
	}
	s.hash = sha256.Sum256(append(append([]byte{}, stages...), b...))
	var data strings.Builder
	fmt.Fprintf(&data, "Path: %s\nOperation: %s\nCurrent working tree:\n%s\n", path, st.Operation, b)
	for i := 1; i <= 3; i++ {
		spec := fmt.Sprintf(":%d:%s", i, path)
		size, err := repo.Run(ctx, "cat-file", "-s", spec)
		if err != nil {
			fmt.Fprintf(&data, "\nStage %d is unavailable.\n", i)
			continue
		}
		var n int
		if _, err := fmt.Sscanf(string(size), "%d", &n); err != nil || n > MaxContext || n < 0 {
			return s, "", errors.New("conflict stage too large")
		}
		content, err := repo.Run(ctx, "show", spec)
		if err != nil {
			return s, "", err
		}
		if !utf8.Valid(content) || bytes.ContainsRune(content, 0) {
			return s, "", errors.New("binary conflict is unsupported")
		}
		fmt.Fprintf(&data, "\nStage %d:\n%s\n", i, content)
	}
	if data.Len() > MaxContext {
		return s, "", errors.New("conflict context is too large")
	}
	return s, data.String(), nil
}

func (s Snapshot) check(ctx context.Context) error {
	st, err := s.Repo.Status(ctx)
	if err != nil {
		return err
	}
	if s.Head == "" || st.Oid != s.Head {
		return errors.New("repository HEAD changed; generate a new proposal")
	}
	if s.Conflict == "" {
		if st.Dirty() || st.Operation != gitx.OpNone {
			return errors.New("PR fixes require a clean checkout of the exact PR head")
		}
		for path, hash := range s.files {
			b, err := readText(s.Repo, path)
			if err != nil {
				return err
			}
			if sha256.Sum256(b) != hash {
				return errors.New("local file changed; generate a new proposal")
			}
		}
		return nil
	}
	if st.Operation != s.operation {
		return errors.New("git operation changed; generate a new proposal")
	}
	found := false
	for _, c := range st.Changes {
		if c.Path == s.Conflict && c.Conflict && !c.Submodule {
			found = true
		}
	}
	if !found {
		return errors.New("conflict no longer exists")
	}
	b, err := readText(s.Repo, s.Conflict)
	if err != nil {
		return err
	}
	stages, err := s.Repo.Run(ctx, "--literal-pathspecs", "ls-files", "-u", "--", s.Conflict)
	if err != nil {
		return err
	}
	if sha256.Sum256(append(append([]byte{}, stages...), b...)) != s.hash {
		return errors.New("conflict changed; generate a new proposal")
	}
	return nil
}

func (s Snapshot) Validate(ctx context.Context, patch string) error {
	if err := s.check(ctx); err != nil {
		return err
	}
	if len(patch) == 0 || len(patch) > MaxPatch || !strings.HasPrefix(patch, "diff --git ") || strings.ContainsRune(patch, 0) {
		return errors.New("expected a bounded unified Git diff")
	}
	for _, line := range strings.Split(patch, "\n") {
		for _, prefix := range []string{"new file mode ", "deleted file mode ", "old mode ", "new mode ", "rename ", "copy ", "similarity index ", "dissimilarity index ", "GIT binary patch", "Binary files ", "Submodule "} {
			if strings.HasPrefix(line, prefix) {
				return errors.New("patch contains an unsupported file operation")
			}
		}
		if strings.HasPrefix(line, "--- /dev/null") || strings.HasPrefix(line, "+++ /dev/null") {
			return errors.New("file creation and deletion are not supported")
		}
	}
	raw, err := s.Repo.RunInput(ctx, strings.NewReader(patch), "apply", "--numstat", "-z", "-")
	if err != nil {
		return err
	}
	n := 0
	for _, record := range bytes.Split(raw, []byte{0}) {
		if len(record) == 0 {
			continue
		}
		fields := bytes.SplitN(record, []byte{'\t'}, 3)
		if len(fields) != 3 || string(fields[0]) == "-" || string(fields[1]) == "-" {
			return errors.New("unsupported patch record")
		}
		path := string(fields[2])
		if !validPath(path) || !s.allowed[path] {
			return fmt.Errorf("patch targets an unapproved path: %q", path)
		}
		if _, err := readText(s.Repo, path); err != nil {
			return err
		}
		n++
	}
	if n == 0 {
		return errors.New("patch contains no text changes")
	}
	_, err = s.Repo.RunInput(ctx, strings.NewReader(patch), "apply", "--check", "--whitespace=nowarn", "-")
	return err
}

func (s Snapshot) Apply(ctx context.Context, patch string) error {
	if err := s.Validate(ctx, patch); err != nil {
		return err
	}
	if err := s.check(ctx); err != nil {
		return err
	}
	_, err := s.Repo.RunInput(ctx, strings.NewReader(patch), "apply", "--whitespace=nowarn", "-")
	return err
}
