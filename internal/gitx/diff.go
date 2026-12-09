package gitx

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/aethctl/tendril/internal/diff"
)

// MaxDiffBytes caps how much diff text one request reads; the rest of a huge
// diff is marked truncated rather than read into memory.
const MaxDiffBytes = 16 << 20

// DiffTarget says which two states to compare.
type DiffTarget struct {
	From, To string // revisions; empty To is the working tree
	Cached   bool   // index against From (HEAD when empty)
	Paths    []string
	Context  int // lines of context; 0 means 3
}

// Diff reads a parsed diff. Untracked files are not part of git diff; use
// UntrackedDiff for those.
func (r Repo) Diff(ctx context.Context, t DiffTarget) ([]diff.File, bool, error) {
	ctxLines := t.Context
	if ctxLines <= 0 {
		ctxLines = 3
	}
	args := []string{"diff", "--no-color", "--no-ext-diff", "-M", "--src-prefix=a/", "--dst-prefix=b/", "-U" + itoa(ctxLines)}
	if t.Cached {
		args = append(args, "--cached")
	}
	if t.From != "" {
		args = append(args, t.From)
	}
	if t.To != "" {
		args = append(args, t.To)
	}
	args = append(args, "--")
	args = append(args, t.Paths...)
	return r.readDiff(ctx, args...)
}

func (r Repo) readDiff(ctx context.Context, args ...string) ([]diff.File, bool, error) {
	cmd := r.command(ctx, args...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	if err := cmd.Start(); err != nil {
		return nil, false, err
	}
	data, err := io.ReadAll(io.LimitReader(out, MaxDiffBytes+1))
	truncated := len(data) > MaxDiffBytes
	if truncated {
		data = data[:MaxDiffBytes]
		_ = cmd.Process.Kill()
	}
	werr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	if err != nil {
		return nil, false, err
	}
	if werr != nil && !truncated {
		var exit interface{ ExitCode() int }
		if errors.As(werr, &exit) && exit.ExitCode() == 1 && strings.Contains(strings.Join(args, " "), "--no-index") {
			werr = nil // --no-index exits 1 when the files differ
		}
		if werr != nil {
			return nil, false, werr
		}
	}
	return diff.Parse(data), truncated, nil
}

// UntrackedDiff shows an untracked file as wholly added.
func (r Repo) UntrackedDiff(ctx context.Context, path string) (diff.File, error) {
	info, err := os.Stat(filepath.Join(r.Dir, path))
	if err != nil {
		return diff.File{}, err
	}
	if info.IsDir() {
		return diff.File{NewPath: path, OldPath: path, Status: 'A'}, nil
	}
	files, _, err := r.readDiff(ctx, "diff", "--no-color", "--no-index", "--src-prefix=a/", "--dst-prefix=b/", "--", "/dev/null", path)
	if err != nil {
		return diff.File{}, err
	}
	if len(files) == 0 {
		return diff.File{NewPath: path, OldPath: path, Status: 'A'}, nil
	}
	f := files[0]
	f.Status, f.OldPath, f.NewPath = 'A', path, path
	return f, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
