package gitx

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Branch is a local or remote-tracking branch.
type Branch struct {
	Name     string // short name: main, origin/main
	Remote   bool
	Head     bool // checked out in this worktree
	Oid      string
	Upstream string
	Ahead    int
	Behind   int
	Gone     bool // the upstream was deleted
	Date     time.Time
	Subject  string
}

// Tag is an annotated or lightweight tag.
type Tag struct {
	Name    string
	Oid     string // the commit it points at
	Date    time.Time
	Subject string
}

const sep = "\x1f"

// Branches lists local and remote-tracking branches, newest first.
func (r Repo) Branches(ctx context.Context) ([]Branch, error) {
	format := strings.Join([]string{
		"%(refname)", "%(HEAD)", "%(objectname)", "%(upstream:short)", "%(upstream:track,nobracket)",
		"%(committerdate:unix)", "%(contents:subject)",
	}, sep)
	out, err := r.Run(ctx, "for-each-ref", "--sort=-committerdate", "--format="+format, "refs/heads", "refs/remotes")
	if err != nil {
		return nil, err
	}
	var branches []Branch
	for _, line := range lines(out) {
		f := strings.Split(line, sep)
		if len(f) != 7 {
			continue
		}
		b := Branch{Head: f[1] == "*", Oid: f[2], Upstream: f[3], Subject: f[6]}
		switch {
		case strings.HasPrefix(f[0], "refs/heads/"):
			b.Name = strings.TrimPrefix(f[0], "refs/heads/")
		case strings.HasPrefix(f[0], "refs/remotes/"):
			b.Name = strings.TrimPrefix(f[0], "refs/remotes/")
			b.Remote = true
			if strings.HasSuffix(b.Name, "/HEAD") {
				continue
			}
		}
		b.Ahead, b.Behind, b.Gone = parseTrack(f[4])
		if unix, err := strconv.ParseInt(f[5], 10, 64); err == nil {
			b.Date = time.Unix(unix, 0)
		}
		branches = append(branches, b)
	}
	return branches, nil
}

// parseTrack reads "ahead 2, behind 1" or "gone".
func parseTrack(s string) (ahead, behind int, gone bool) {
	if s == "gone" {
		return 0, 0, true
	}
	for _, part := range strings.Split(s, ",") {
		fields := strings.Fields(part)
		if len(fields) != 2 {
			continue
		}
		n, _ := strconv.Atoi(fields[1])
		switch fields[0] {
		case "ahead":
			ahead = n
		case "behind":
			behind = n
		}
	}
	return
}

// Tags lists tags, newest first, resolved to the commits they mark.
func (r Repo) Tags(ctx context.Context) ([]Tag, error) {
	format := strings.Join([]string{"%(refname:short)", "%(*objectname)", "%(objectname)", "%(creatordate:unix)", "%(contents:subject)"}, sep)
	out, err := r.Run(ctx, "for-each-ref", "--sort=-creatordate", "--format="+format, "refs/tags")
	if err != nil {
		return nil, err
	}
	var tags []Tag
	for _, line := range lines(out) {
		f := strings.Split(line, sep)
		if len(f) != 5 {
			continue
		}
		t := Tag{Name: f[0], Oid: f[1], Subject: f[4]}
		if t.Oid == "" {
			t.Oid = f[2]
		}
		if unix, err := strconv.ParseInt(f[3], 10, 64); err == nil {
			t.Date = time.Unix(unix, 0)
		}
		tags = append(tags, t)
	}
	return tags, nil
}

// ValidBranchName asks git whether name is a valid branch name.
func (r Repo) ValidBranchName(ctx context.Context, name string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("enter a branch name")
	}
	if _, err := r.Run(ctx, "check-ref-format", "--branch", name); err != nil {
		return fmt.Errorf("%q is not a valid branch name", name)
	}
	return nil
}

// Switch checks out an existing branch. A remote branch creates a local
// tracking branch of the same name. Git refuses when local changes would be
// overwritten, and that refusal is returned unchanged.
func (r Repo) Switch(ctx context.Context, b Branch) error {
	if b.Remote {
		_, local, _ := strings.Cut(b.Name, "/")
		_, err := r.Run(ctx, "switch", "--track", "-c", local, b.Name)
		return err
	}
	_, err := r.Run(ctx, "switch", b.Name)
	return err
}

// CreateBranch creates name at start (HEAD when empty) and optionally switches to it.
func (r Repo) CreateBranch(ctx context.Context, name, start string, checkout bool) error {
	if err := r.ValidBranchName(ctx, name); err != nil {
		return err
	}
	var args []string
	if checkout {
		args = []string{"switch", "-c", name}
	} else {
		args = []string{"branch", name}
	}
	if start != "" {
		args = append(args, start)
	}
	_, err := r.Run(ctx, args...)
	return err
}

// RenameBranch renames a local branch. It refuses to replace an existing one.
func (r Repo) RenameBranch(ctx context.Context, from, to string) error {
	if err := r.ValidBranchName(ctx, to); err != nil {
		return err
	}
	_, err := r.Run(ctx, "branch", "-m", from, to)
	return err
}

// DeleteBranch deletes a fully merged local branch. Git refuses an unmerged
// one; Tendril never passes -D.
func (r Repo) DeleteBranch(ctx context.Context, name string) error {
	_, err := r.Run(ctx, "branch", "-d", name)
	return err
}

// CreateTag creates an annotated tag (lightweight when message is empty).
func (r Repo) CreateTag(ctx context.Context, name, target, message string) error {
	args := []string{"tag"}
	if message != "" {
		args = append(args, "-a", "-m", message)
	}
	args = append(args, name)
	if target != "" {
		args = append(args, target)
	}
	_, err := r.Run(ctx, args...)
	return err
}

// Remote is a configured remote.
type Remote struct {
	Name  string
	Fetch string
	Push  string
}

// Remotes lists configured remotes.
func (r Repo) Remotes(ctx context.Context) ([]Remote, error) {
	out, err := r.Run(ctx, "remote", "-v")
	if err != nil {
		return nil, err
	}
	byName := map[string]*Remote{}
	var order []string
	for _, line := range lines(out) {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		rm, ok := byName[f[0]]
		if !ok {
			rm = &Remote{Name: f[0]}
			byName[f[0]] = rm
			order = append(order, f[0])
		}
		if f[2] == "(push)" {
			rm.Push = f[1]
		} else {
			rm.Fetch = f[1]
		}
	}
	remotes := make([]Remote, 0, len(order))
	for _, n := range order {
		remotes = append(remotes, *byName[n])
	}
	return remotes, nil
}

func (r Repo) AddRemote(ctx context.Context, name, url string) error {
	_, err := r.Run(ctx, "remote", "add", name, url)
	return err
}

func (r Repo) RenameRemote(ctx context.Context, from, to string) error {
	_, err := r.Run(ctx, "remote", "rename", from, to)
	return err
}

func (r Repo) SetRemoteURL(ctx context.Context, name, url string) error {
	_, err := r.Run(ctx, "remote", "set-url", name, url)
	return err
}

// RemoveRemote removes a remote and its remote-tracking branches. The
// interface asks before calling it.
func (r Repo) RemoveRemote(ctx context.Context, name string) error {
	_, err := r.Run(ctx, "remote", "remove", name)
	return err
}

// GitHubSlug returns owner/name for the first github.com remote, preferring
// origin, or empty when the repository has none.
func (r Repo) GitHubSlug(ctx context.Context) string {
	remotes, err := r.Remotes(ctx)
	if err != nil {
		return ""
	}
	best := ""
	for _, rm := range remotes {
		if slug := SlugFromURL(rm.Fetch); slug != "" && (best == "" || rm.Name == "origin") {
			best = slug
			if rm.Name == "origin" {
				break
			}
		}
	}
	return best
}

// SlugFromURL reads owner/name from a github.com HTTPS or SSH URL.
func SlugFromURL(url string) string {
	for _, prefix := range []string{"https://github.com/", "http://github.com/", "git@github.com:", "ssh://git@github.com/", "git://github.com/"} {
		if strings.HasPrefix(url, prefix) {
			rest := strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(url, prefix), "/"), ".git")
			parts := strings.Split(rest, "/")
			if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
				return parts[0] + "/" + parts[1]
			}
		}
	}
	return ""
}
