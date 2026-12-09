package gitx

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Change is one path in the working tree status.
type Change struct {
	Path      string
	OrigPath  string // the source of a rename or copy
	Index     byte   // staged state: ' ', M, A, D, R, C, T, U
	Work      byte   // unstaged state: ' ', M, D, T, U, '?'
	Conflict  bool
	Untracked bool
	Submodule bool
}

// Staged reports whether the path has changes in the index.
func (c Change) Staged() bool {
	return c.Index != ' ' && c.Index != '.' && c.Index != '?' && !c.Conflict
}

// Unstaged reports whether the path has changes in the working tree.
func (c Change) Unstaged() bool { return c.Untracked || (c.Work != ' ' && c.Work != '.') || c.Conflict }

// Operation is an unfinished multi-step git operation.
type Operation string

const (
	OpNone       Operation = ""
	OpMerge      Operation = "merge"
	OpRebase     Operation = "rebase"
	OpCherryPick Operation = "cherry-pick"
	OpRevert     Operation = "revert"
	OpBisect     Operation = "bisect"
	OpApplyMail  Operation = "am"
)

// Status is the working tree at one moment.
type Status struct {
	Head      string // branch name; empty when detached
	Oid       string // HEAD commit; empty in an unborn repository
	Upstream  string
	Ahead     int
	Behind    int
	Stashes   int
	Changes   []Change
	Operation Operation
}

// Detached reports whether HEAD is detached.
func (s Status) Detached() bool { return s.Head == "" && s.Oid != "" }

// Conflicts counts conflicted paths.
func (s Status) Conflicts() int {
	n := 0
	for _, c := range s.Changes {
		if c.Conflict {
			n++
		}
	}
	return n
}

// Dirty reports whether anything differs from HEAD.
func (s Status) Dirty() bool { return len(s.Changes) > 0 }

// Status reads the working tree status. It takes no optional locks, so it
// never blocks a git command the user is running in a terminal.
func (r Repo) Status(ctx context.Context) (Status, error) {
	cmd := r.command(ctx, "--no-optional-locks", "status", "--porcelain=v2", "--branch", "--show-stash", "-z", "--untracked-files=all")
	out, err := run(ctx, cmd, nil, cmd.Args[1:])
	if err != nil {
		return Status{}, err
	}
	s := ParseStatus(out)
	s.Operation = r.operation(ctx)
	return s, nil
}

// ParseStatus parses `git status --porcelain=v2 --branch -z` output.
func ParseStatus(out []byte) Status {
	var s Status
	fields := bytes.Split(out, []byte{0})
	for i := 0; i < len(fields); i++ {
		f := string(fields[i])
		if f == "" {
			continue
		}
		switch f[0] {
		case '#':
			parts := strings.Fields(f)
			if len(parts) < 3 {
				continue
			}
			switch parts[1] {
			case "branch.oid":
				if parts[2] != "(initial)" {
					s.Oid = parts[2]
				}
			case "branch.head":
				if parts[2] != "(detached)" {
					s.Head = parts[2]
				}
			case "branch.upstream":
				s.Upstream = parts[2]
			case "branch.ab":
				if len(parts) >= 4 {
					s.Ahead, _ = strconv.Atoi(strings.TrimPrefix(parts[2], "+"))
					s.Behind, _ = strconv.Atoi(strings.TrimPrefix(parts[3], "-"))
				}
			case "stash":
				s.Stashes, _ = strconv.Atoi(parts[2])
			}
		case '1':
			p := strings.SplitN(f, " ", 9)
			if len(p) == 9 {
				s.Changes = append(s.Changes, Change{Index: p[1][0], Work: p[1][1], Submodule: p[2][0] == 'S', Path: p[8]})
			}
		case '2':
			p := strings.SplitN(f, " ", 10)
			if len(p) == 10 {
				c := Change{Index: p[1][0], Work: p[1][1], Submodule: p[2][0] == 'S', Path: p[9]}
				if i+1 < len(fields) {
					i++
					c.OrigPath = string(fields[i])
				}
				s.Changes = append(s.Changes, c)
			}
		case 'u':
			p := strings.SplitN(f, " ", 11)
			if len(p) == 11 {
				s.Changes = append(s.Changes, Change{Index: 'U', Work: 'U', Conflict: true, Path: p[10]})
			}
		case '?':
			s.Changes = append(s.Changes, Change{Index: ' ', Work: '?', Untracked: true, Path: f[2:]})
		}
	}
	return s
}

// GitDir returns the repository's private directory, resolving worktrees.
func (r Repo) GitDir(ctx context.Context) string {
	out, err := r.Run(ctx, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return filepath.Join(r.Dir, ".git")
	}
	return strings.TrimSpace(string(out))
}

func (r Repo) operation(ctx context.Context) Operation {
	dir := r.GitDir(ctx)
	exists := func(name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }
	switch {
	case exists("rebase-merge"), exists("rebase-apply/rebasing"):
		return OpRebase
	case exists("rebase-apply/applying"):
		return OpApplyMail
	case exists("MERGE_HEAD"):
		return OpMerge
	case exists("CHERRY_PICK_HEAD"):
		return OpCherryPick
	case exists("REVERT_HEAD"):
		return OpRevert
	case exists("BISECT_LOG"):
		return OpBisect
	}
	return OpNone
}

// Continue resumes the unfinished operation after conflicts are resolved.
func (r Repo) Continue(ctx context.Context, op Operation) error {
	switch op {
	case OpMerge:
		_, err := r.Run(ctx, "commit", "--no-edit")
		return err
	case OpRebase, OpCherryPick, OpRevert, OpApplyMail:
		_, err := r.Run(ctx, string(op), "--continue")
		return err
	}
	return nil
}

// Abort abandons the unfinished operation and returns to where it started.
// The interface asks before calling it.
func (r Repo) Abort(ctx context.Context, op Operation) error {
	switch op {
	case OpMerge, OpRebase, OpCherryPick, OpRevert, OpApplyMail:
		_, err := r.Run(ctx, string(op), "--abort")
		return err
	case OpBisect:
		_, err := r.Run(ctx, "bisect", "reset")
		return err
	}
	return nil
}
