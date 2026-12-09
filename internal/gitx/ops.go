package gitx

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Stage adds paths to the index.
func (r Repo) Stage(ctx context.Context, paths ...string) error {
	if len(paths) == 0 {
		return nil
	}
	_, err := r.Run(ctx, append([]string{"add", "--all", "--"}, paths...)...)
	return err
}

// StageAll adds every change, including untracked files.
func (r Repo) StageAll(ctx context.Context) error {
	_, err := r.Run(ctx, "add", "--all")
	return err
}

// Unstage removes paths from the index, keeping the working tree. It works
// before the first commit too.
func (r Repo) Unstage(ctx context.Context, paths ...string) error {
	if len(paths) == 0 {
		return nil
	}
	if _, err := r.Run(ctx, "rev-parse", "--verify", "-q", "HEAD"); err != nil {
		_, err := r.Run(ctx, append([]string{"rm", "--cached", "-r", "-q", "--"}, paths...)...)
		return err
	}
	_, err := r.Run(ctx, append([]string{"restore", "--staged", "--"}, paths...)...)
	return err
}

// UnstageAll empties the index back to HEAD, keeping the working tree.
func (r Repo) UnstageAll(ctx context.Context) error {
	if _, err := r.Run(ctx, "rev-parse", "--verify", "-q", "HEAD"); err != nil {
		_, err := r.Run(ctx, "rm", "--cached", "-r", "-q", ".")
		return err
	}
	_, err := r.Run(ctx, "restore", "--staged", ".")
	return err
}

// ApplyToIndex applies a patch to the index only, for staging or (with
// reverse) unstaging selected hunks. The working tree is not touched.
func (r Repo) ApplyToIndex(ctx context.Context, patch []byte, reverse bool) error {
	args := []string{"apply", "--cached", "--whitespace=nowarn"}
	if reverse {
		args = append(args, "--reverse")
	}
	_, err := r.RunInput(ctx, bytes.NewReader(patch), append(args, "-")...)
	return err
}

// DiscardPatch reverses a patch in the working tree, discarding the hunks
// it carries. This loses work, so the interface asks first. The index is not
// touched.
func (r Repo) DiscardPatch(ctx context.Context, patch []byte) error {
	_, err := r.RunInput(ctx, bytes.NewReader(patch), "apply", "--reverse", "--whitespace=nowarn", "-")
	return err
}

// DiscardChanges restores tracked paths to their staged content. This loses
// work, so the interface asks first, naming each path. Untracked files are
// never deleted here.
func (r Repo) DiscardChanges(ctx context.Context, paths ...string) error {
	if len(paths) == 0 {
		return nil
	}
	_, err := r.Run(ctx, append([]string{"restore", "--worktree", "--"}, paths...)...)
	return err
}

// CommitOptions shape a commit.
type CommitOptions struct {
	Amend    bool
	SignOff  bool
	NoVerify bool
}

// Commit records the index with message, read from stdin so it may hold any
// text. It returns the new commit's id.
func (r Repo) Commit(ctx context.Context, message string, opt CommitOptions) (string, error) {
	if strings.TrimSpace(message) == "" {
		return "", errors.New("write a commit message first")
	}
	args := []string{"commit", "--cleanup=strip", "-F", "-"}
	if opt.Amend {
		args = append(args, "--amend")
	}
	if opt.SignOff {
		args = append(args, "--signoff")
	}
	if opt.NoVerify {
		args = append(args, "--no-verify")
	}
	if _, err := r.RunInput(ctx, strings.NewReader(message), args...); err != nil {
		return "", err
	}
	out, err := r.Run(ctx, "rev-parse", "HEAD")
	return strings.TrimSpace(string(out)), err
}

// HeadMessage returns the message of HEAD, for amending.
func (r Repo) HeadMessage(ctx context.Context) (string, error) {
	out, err := r.Run(ctx, "log", "-1", "--format=%B")
	return strings.TrimSpace(string(out)), err
}

// Progress reports a network operation's phase and fraction (negative when
// git gives no percentage).
type Progress func(phase string, fraction float64)

var progressLine = regexp.MustCompile(`^(?:remote: )?([A-Za-z][A-Za-z ]+):\s+(\d+)%`)

// runProgress runs a network command with --progress and reports each phase.
func (r Repo) runProgress(ctx context.Context, progress Progress, args ...string) (string, error) {
	cmd := r.command(ctx, args...)
	cmd.Env = append(cmd.Env, credentialEnv()...)
	return streamProgress(ctx, cmd, progress, args)
}

func streamProgress(ctx context.Context, cmd *exec.Cmd, progress Progress, args []string) (string, error) {
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		return "", err
	}
	var tail []string
	scanner := bufio.NewScanner(stderr)
	scanner.Split(splitCR)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if m := progressLine.FindStringSubmatch(line); m != nil {
			if progress != nil {
				pct, _ := strconv.Atoi(m[2])
				progress(m[1], float64(pct)/100)
			}
			continue
		}
		tail = append(tail, line)
		if len(tail) > 40 {
			tail = tail[1:]
		}
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		var exit *exec.ExitError
		code := -1
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		}
		return "", &Error{Args: args, Code: code, Stderr: strings.Join(tail, "\n")}
	}
	return strings.Join(tail, "\n"), nil
}

// splitCR splits on both \n and \r, since git redraws progress with \r.
func splitCR(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// Fetch fetches every remote and prunes deleted remote branches.
func (r Repo) Fetch(ctx context.Context, progress Progress) error {
	_, err := r.runProgress(ctx, progress, "fetch", "--all", "--prune", "--progress")
	return err
}

// Pull fast-forwards the current branch. It never creates a merge or
// rebases on the user's behalf: a diverged branch is reported instead.
func (r Repo) Pull(ctx context.Context, progress Progress) error {
	_, err := r.runProgress(ctx, progress, "pull", "--ff-only", "--progress")
	if err != nil && strings.Contains(err.Error(), "Not possible to fast-forward") {
		return fmt.Errorf("the branch has diverged from its upstream; merge or rebase it yourself, Tendril will not choose for you")
	}
	return err
}

// Push pushes the current branch, setting its upstream on first push. It
// never forces.
func (r Repo) Push(ctx context.Context, remote, branch string, setUpstream bool, progress Progress) error {
	args := []string{"push", "--progress"}
	if setUpstream {
		args = append(args, "--set-upstream")
	}
	if remote != "" {
		args = append(args, remote)
		if branch != "" {
			args = append(args, "HEAD:refs/heads/"+branch)
		}
	}
	_, err := r.runProgress(ctx, progress, args...)
	if err != nil && strings.Contains(err.Error(), "rejected") {
		return fmt.Errorf("the remote has commits you do not have; pull first. Tendril never force-pushes")
	}
	return err
}

// Clone clones url into dir, reporting progress.
func Clone(ctx context.Context, url, dir string, progress Progress) (Repo, error) {
	args := []string{"clone", "--progress", "--", url, dir}
	cmd := exec.CommandContext(ctx, Binary, args...)
	cmd.Env = append(env(), credentialEnv()...)
	if _, err := streamProgress(ctx, cmd, progress, args); err != nil {
		return Repo{}, err
	}
	return Repo{Dir: dir}, nil
}

// Stash is one stash entry.
type Stash struct {
	Index   int
	Ref     string // stash@{n}
	Oid     string
	Message string
	Date    time.Time
}

// Stashes lists stash entries, newest first.
func (r Repo) Stashes(ctx context.Context) ([]Stash, error) {
	out, err := r.Run(ctx, "stash", "list", "--format=%gd"+sep+"%H"+sep+"%ct"+sep+"%gs")
	if err != nil {
		return nil, err
	}
	var stashes []Stash
	for i, line := range lines(out) {
		f := strings.Split(line, sep)
		if len(f) != 4 {
			continue
		}
		s := Stash{Index: i, Ref: f[0], Oid: f[1], Message: f[3]}
		if unix, err := strconv.ParseInt(f[2], 10, 64); err == nil {
			s.Date = time.Unix(unix, 0)
		}
		stashes = append(stashes, s)
	}
	return stashes, nil
}

// StashPush stashes local changes, including untracked files when asked.
func (r Repo) StashPush(ctx context.Context, message string, untracked bool) error {
	args := []string{"stash", "push"}
	if untracked {
		args = append(args, "--include-untracked")
	}
	if message != "" {
		args = append(args, "-m", message)
	}
	_, err := r.Run(ctx, args...)
	return err
}

// StashApply applies a stash, keeping it in the list.
func (r Repo) StashApply(ctx context.Context, ref string) error {
	_, err := r.Run(ctx, "stash", "apply", ref)
	return err
}

// StashPop applies a stash and removes it when it applied cleanly.
func (r Repo) StashPop(ctx context.Context, ref string) error {
	_, err := r.Run(ctx, "stash", "pop", ref)
	return err
}

// StashDrop deletes a stash. The interface asks first.
func (r Repo) StashDrop(ctx context.Context, ref string) error {
	_, err := r.Run(ctx, "stash", "drop", ref)
	return err
}

// Worktree is one linked or main working tree.
type Worktree struct {
	Path     string
	Head     string
	Branch   string
	Bare     bool
	Detached bool
	Locked   bool
	Prunable bool
}

// Worktrees lists working trees, the main one first.
func (r Repo) Worktrees(ctx context.Context) ([]Worktree, error) {
	out, err := r.Run(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	return ParseWorktrees(out), nil
}

// ParseWorktrees parses `git worktree list --porcelain`.
func ParseWorktrees(out []byte) []Worktree {
	var list []Worktree
	var cur *Worktree
	for _, line := range strings.Split(string(out), "\n") {
		key, value, _ := strings.Cut(line, " ")
		switch key {
		case "worktree":
			list = append(list, Worktree{Path: value})
			cur = &list[len(list)-1]
		case "HEAD":
			if cur != nil {
				cur.Head = value
			}
		case "branch":
			if cur != nil {
				cur.Branch = strings.TrimPrefix(value, "refs/heads/")
			}
		case "bare":
			if cur != nil {
				cur.Bare = true
			}
		case "detached":
			if cur != nil {
				cur.Detached = true
			}
		case "locked":
			if cur != nil {
				cur.Locked = true
			}
		case "prunable":
			if cur != nil {
				cur.Prunable = true
			}
		}
	}
	return list
}

// AddWorktree checks out branch (creating it from HEAD when create is set)
// in a new working tree at path.
func (r Repo) AddWorktree(ctx context.Context, path, branch string, create bool) error {
	args := []string{"worktree", "add"}
	if create {
		args = append(args, "-b", branch, path)
	} else {
		args = append(args, path, branch)
	}
	_, err := r.Run(ctx, args...)
	return err
}

// RemoveWorktree removes a clean linked working tree. Git refuses one with
// changes; Tendril never passes --force.
func (r Repo) RemoveWorktree(ctx context.Context, path string) error {
	_, err := r.Run(ctx, "worktree", "remove", path)
	return err
}

// PruneWorktrees forgets working trees whose folders are gone.
func (r Repo) PruneWorktrees(ctx context.Context) error {
	_, err := r.Run(ctx, "worktree", "prune")
	return err
}

// TreeEntry is one entry of a tree at a revision.
type TreeEntry struct {
	Name string
	Path string
	Dir  bool
	Size int64
}

// Tree lists the entries of dir at rev, folders first.
func (r Repo) Tree(ctx context.Context, rev, dir string) ([]TreeEntry, error) {
	if rev == "" {
		rev = "HEAD"
	}
	spec := rev + ":" + strings.Trim(dir, "/")
	out, err := r.Run(ctx, "ls-tree", "-z", "--long", spec)
	if err != nil {
		return nil, err
	}
	var dirs, files []TreeEntry
	for _, rec := range strings.Split(string(out), "\x00") {
		meta, name, ok := strings.Cut(rec, "\t")
		if !ok {
			continue
		}
		f := strings.Fields(meta)
		if len(f) < 4 {
			continue
		}
		path := name
		if d := strings.Trim(dir, "/"); d != "" {
			path = d + "/" + name
		}
		e := TreeEntry{Name: name, Path: path, Dir: f[1] == "tree"}
		e.Size, _ = strconv.ParseInt(f[3], 10, 64)
		if e.Dir {
			dirs = append(dirs, e)
		} else {
			files = append(files, e)
		}
	}
	return append(dirs, files...), nil
}

// ReadBlob reads at most limit bytes of path at rev; truncated reports a cut.
func (r Repo) ReadBlob(ctx context.Context, rev, path string, limit int64) (data []byte, truncated bool, err error) {
	if rev == "" {
		rev = "HEAD"
	}
	cmd := r.command(ctx, "cat-file", "blob", rev+":"+path)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	if err := cmd.Start(); err != nil {
		return nil, false, err
	}
	data, err = io.ReadAll(io.LimitReader(stdout, limit+1))
	truncated = int64(len(data)) > limit
	if truncated {
		data = data[:limit]
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if err == nil && !truncated && waitErr != nil {
		err = fmt.Errorf("%s is not in %s", path, rev)
	}
	return data, truncated, err
}
