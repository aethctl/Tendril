package gitx

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Commit is one commit as the history lists it.
type Commit struct {
	Oid     string
	Parents []string
	Author  string
	Email   string
	Date    time.Time
	Subject string
	Refs    []Ref
}

// RefKind says what a decoration is.
type RefKind uint8

const (
	RefHead RefKind = iota // HEAD itself, or the branch HEAD points at
	RefLocal
	RefRemote
	RefTag
)

// Ref is one decoration on a commit.
type Ref struct {
	Name string
	Kind RefKind
	Head bool // HEAD -> this branch
}

const logFormat = "%H%x1f%P%x1f%an%x1f%ae%x1f%at%x1f%s%x1f%D%x1e"

// LogOptions narrows the history.
type LogOptions struct {
	Revs   []string // empty: every ref (--all)
	Paths  []string
	Author string
	Grep   string
}

// LogStream reads history lazily from one git log process in topological
// order (children before parents), so a graph can be laid out as rows
// arrive and a huge history is never read past what is shown.
type LogStream struct {
	cmd    *exec.Cmd
	reader *bufio.Reader
	ctx    context.Context
	cancel context.CancelFunc
	stderr *bytes.Buffer // read only after Wait
	mu     sync.Mutex
	done   bool
	err    error
}

// Log starts a history stream. Close it when the view goes away.
func (r Repo) Log(ctx context.Context, opt LogOptions) (*LogStream, error) {
	ctx, cancel := context.WithCancel(ctx)
	args := []string{"log", "--topo-order", "--no-color", "--decorate=full", "--format=" + logFormat}
	if opt.Author != "" {
		args = append(args, "--author="+opt.Author, "-i")
	}
	if opt.Grep != "" {
		args = append(args, "--grep="+opt.Grep, "-i", "--fixed-strings")
	}
	if len(opt.Revs) == 0 {
		args = append(args, "--all")
	} else {
		args = append(args, opt.Revs...)
	}
	args = append(args, "--")
	args = append(args, opt.Paths...)
	cmd := r.command(ctx, args...)
	stderr := new(bytes.Buffer)
	cmd.Stderr = stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	s := &LogStream{cmd: cmd, reader: bufio.NewReaderSize(out, 256<<10), ctx: ctx, cancel: cancel, stderr: stderr}
	go func() {
		<-ctx.Done()
		_ = out.Close()
	}()
	return s, nil
}

// Next reads up to n more commits. It returns io.EOF after the last one.
func (s *LogStream) Next(n int) ([]Commit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return nil, s.err
	}
	commits := make([]Commit, 0, n)
	for len(commits) < n {
		rec, err := s.reader.ReadString('\x1e')
		if rec = strings.TrimLeft(rec, "\n"); strings.HasSuffix(rec, "\x1e") {
			if c, ok := parseCommit(strings.TrimSuffix(rec, "\x1e")); ok {
				commits = append(commits, c)
			}
		}
		if err != nil {
			s.done = true
			s.err = io.EOF
			// git's failure (an unknown revision, say) also ends in EOF, so
			// its exit status decides; a cancelled stream is not a failure.
			if werr := s.cmd.Wait(); werr != nil && s.ctx.Err() == nil {
				code := -1
				var exit *exec.ExitError
				if errors.As(werr, &exit) {
					code = exit.ExitCode()
				}
				s.err = &Error{Args: []string{"log"}, Code: code, Stderr: s.stderr.String()}
			}
			s.cancel()
			if len(commits) > 0 {
				return commits, nil
			}
			return nil, s.err
		}
	}
	return commits, nil
}

// Close stops the git process.
func (s *LogStream) Close() {
	s.cancel()
	s.mu.Lock()
	if !s.done {
		s.done = true
		s.err = io.EOF
		_ = s.cmd.Wait()
	}
	s.mu.Unlock()
}

func parseCommit(rec string) (Commit, bool) {
	f := strings.Split(rec, "\x1f")
	if len(f) != 7 || len(f[0]) < 7 {
		return Commit{}, false
	}
	c := Commit{Oid: f[0], Author: f[2], Email: f[3], Subject: f[5]}
	if f[1] != "" {
		c.Parents = strings.Fields(f[1])
	}
	if unix, err := strconv.ParseInt(f[4], 10, 64); err == nil {
		c.Date = time.Unix(unix, 0)
	}
	c.Refs = ParseDecorations(f[6])
	return c, true
}

// ParseDecorations reads %D with --decorate=full.
func ParseDecorations(d string) []Ref {
	if strings.TrimSpace(d) == "" {
		return nil
	}
	var refs []Ref
	for _, part := range strings.Split(d, ", ") {
		part = strings.TrimSpace(part)
		head := false
		if strings.HasPrefix(part, "HEAD -> ") {
			head = true
			part = strings.TrimPrefix(part, "HEAD -> ")
		}
		switch {
		case part == "HEAD":
			refs = append(refs, Ref{Name: "HEAD", Kind: RefHead, Head: true})
		case strings.HasPrefix(part, "tag: refs/tags/"):
			refs = append(refs, Ref{Name: strings.TrimPrefix(part, "tag: refs/tags/"), Kind: RefTag})
		case strings.HasPrefix(part, "refs/heads/"):
			refs = append(refs, Ref{Name: strings.TrimPrefix(part, "refs/heads/"), Kind: RefLocal, Head: head})
		case strings.HasPrefix(part, "refs/remotes/"):
			name := strings.TrimPrefix(part, "refs/remotes/")
			if strings.HasSuffix(name, "/HEAD") {
				continue
			}
			refs = append(refs, Ref{Name: name, Kind: RefRemote})
		case strings.HasPrefix(part, "refs/stash"):
			// the stash is listed on its own page
		}
	}
	return refs
}

// CommitDetail is a commit with its full message and changed files.
type CommitDetail struct {
	Commit
	Body           string
	Committer      string
	CommitterEmail string
	CommitDate     time.Time
	Files          []FileStat
}

// FileStat is one changed path with its line counts.
type FileStat struct {
	Path    string
	OldPath string
	Status  byte // A, M, D, R, C, T
	Added   int
	Deleted int
	Binary  bool
}

// Show reads one commit and the files it changed against its first parent.
func (r Repo) Show(ctx context.Context, oid string) (CommitDetail, error) {
	out, err := r.Run(ctx, "show", "-s", "--no-color", "--decorate=full",
		"--format=%H%x1f%P%x1f%an%x1f%ae%x1f%at%x1f%s%x1f%D%x1f%cn%x1f%ce%x1f%ct%x1f%b", oid)
	if err != nil {
		return CommitDetail{}, err
	}
	f := strings.SplitN(strings.TrimRight(string(out), "\n"), "\x1f", 11)
	if len(f) != 11 {
		return CommitDetail{}, errors.New("unexpected git show output")
	}
	c, _ := parseCommit(strings.Join(f[:7], "\x1f"))
	d := CommitDetail{Commit: c, Body: strings.TrimSpace(f[10]), Committer: f[7], CommitterEmail: f[8]}
	if unix, err := strconv.ParseInt(f[9], 10, 64); err == nil {
		d.CommitDate = time.Unix(unix, 0)
	}
	base := EmptyTree
	if len(c.Parents) > 0 {
		base = c.Parents[0]
	}
	d.Files, err = r.DiffStat(ctx, base, oid)
	return d, err
}

// EmptyTree is git's empty tree, the base of a root commit.
const EmptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// DiffStat lists files changed between two revisions, with renames.
// An empty "to" compares with the working tree; "--cached" with the index.
func (r Repo) DiffStat(ctx context.Context, from, to string) ([]FileStat, error) {
	args := []string{"diff", "--no-color", "--no-ext-diff", "-M", "--raw", "--numstat", "-z", from}
	if to != "" {
		args = append(args, to)
	}
	out, err := r.Run(ctx, args...)
	if err != nil {
		return nil, err
	}
	return ParseRawNumstat(out), nil
}

// ParseRawNumstat parses `git diff --raw --numstat -z`.
func ParseRawNumstat(out []byte) []FileStat {
	tok := strings.Split(string(out), "\x00")
	var files []FileStat
	index := map[string]int{}
	i := 0
	// raw records come first: ":meta\0path\0" or ":meta R100\0old\0new\0"
	for i < len(tok) && strings.HasPrefix(tok[i], ":") {
		meta := strings.Fields(tok[i])
		status := byte('M')
		if len(meta) >= 5 && meta[4] != "" {
			status = meta[4][0]
		}
		fs := FileStat{Status: status}
		if (status == 'R' || status == 'C') && i+2 < len(tok) {
			fs.OldPath, fs.Path = tok[i+1], tok[i+2]
			i += 3
		} else if i+1 < len(tok) {
			fs.Path = tok[i+1]
			i += 2
		} else {
			break
		}
		index[fs.Path] = len(files)
		files = append(files, fs)
	}
	// numstat records: "a\td\tpath\0" or "a\td\t\0old\0new\0"
	for i < len(tok) {
		rec := tok[i]
		if rec == "" {
			i++
			continue
		}
		p := strings.SplitN(rec, "\t", 3)
		if len(p) != 3 {
			i++
			continue
		}
		path := p[2]
		i++
		if path == "" && i+1 < len(tok) {
			path = tok[i+1]
			i += 2
		}
		if k, ok := index[path]; ok {
			if p[0] == "-" {
				files[k].Binary = true
			} else {
				files[k].Added, _ = strconv.Atoi(p[0])
				files[k].Deleted, _ = strconv.Atoi(p[1])
			}
		}
	}
	return files
}

// MergeBase returns the best common ancestor of a and b.
func (r Repo) MergeBase(ctx context.Context, a, b string) (string, error) {
	out, err := r.Run(ctx, "merge-base", a, b)
	return strings.TrimSpace(string(out)), err
}

// Compare lists commits in head that base lacks, and how far base is ahead.
func (r Repo) Compare(ctx context.Context, base, head string) (ahead []Commit, behind int, err error) {
	out, err := r.Run(ctx, "log", "--no-color", "--decorate=full", "--format="+logFormat, base+".."+head)
	if err != nil {
		return nil, 0, err
	}
	for _, rec := range strings.Split(string(out), "\x1e") {
		if c, ok := parseCommit(strings.TrimLeft(rec, "\n")); ok {
			ahead = append(ahead, c)
		}
	}
	cnt, err := r.Run(ctx, "rev-list", "--count", head+".."+base)
	if err != nil {
		return ahead, 0, err
	}
	behind, _ = strconv.Atoi(strings.TrimSpace(string(cnt)))
	return ahead, behind, nil
}

// ResolveRev returns the commit id a revision names.
func (r Repo) ResolveRev(ctx context.Context, rev string) (string, error) {
	out, err := r.Run(ctx, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	if err != nil {
		return "", errors.New(rev + " does not name a commit")
	}
	return strings.TrimSpace(string(out)), nil
}
