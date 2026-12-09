package ui

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/aethctl/tendril/internal/gitx"
)

// repoState is the open local repository.
type repoState struct {
	repo      gitx.Repo
	slug      string // owner/name on GitHub, when it has such a remote
	status    gitx.Status
	loaded    bool
	branches  []gitx.Branch
	tags      []gitx.Tag
	stashes   []gitx.Stash
	worktrees []gitx.Worktree
	remotes   []gitx.Remote
	refsAt    time.Time
	statusAt  time.Time
	netPhase  string  // fetch, pull or push in progress
	netFrac   float64 // its progress; negative when unknown
	version   int     // bumped whenever status or refs change
}

func (r *repoState) name() string { return filepath.Base(r.repo.Dir) }

// openRepo makes dir the open repository.
func (a *App) openRepo(dir string) {
	a.task("open-repo", func(ctx context.Context) (func(), error) {
		repo, err := gitx.Open(ctx, dir)
		if err != nil {
			return nil, err
		}
		slug := repo.GitHubSlug(ctx)
		_ = a.store.TouchLocal(ctx, repo.Dir, slug)
		return func() {
			if a.repo != nil && a.repo.repo.Dir == repo.Dir {
				return
			}
			a.repo = &repoState{repo: repo, slug: slug}
			if slug != "" {
				a.remote = slug
			}
			a.changes = changesPage{}
			a.history.reset()
			a.branches = branchesPage{}
			a.repo.refreshStatus(a)
			a.repo.refreshRefs(a)
			a.pulls.scopeChanged(a)
			a.actions.scopeChanged(a)
			a.issues.scopeChanged(a)
			a.releases.scopeChanged(a)
		}, nil
	})
}

// openInitialRepo opens the repository given on the command line, the one
// Tendril was started in, or the last one opened.
func (a *App) openInitialRepo() {
	if a.opts.RepoPath != "" {
		a.openRepo(a.opts.RepoPath)
		return
	}
	if wd, err := os.Getwd(); err == nil {
		if _, err := os.Stat(filepath.Join(wd, ".git")); err == nil {
			a.openRepo(wd)
			return
		}
	}
	a.task("last-repo", func(ctx context.Context) (func(), error) {
		list, err := a.store.LocalRepos(ctx)
		if err != nil {
			return nil, err
		}
		var best string
		var at time.Time
		for _, r := range list {
			if r.Opened.After(at) {
				if _, err := os.Stat(r.Path); err == nil {
					best, at = r.Path, r.Opened
				}
			}
		}
		return func() {
			if best != "" && a.repo == nil {
				a.openRepo(best)
			}
		}, nil
	})
}

// refreshStatus rereads the working tree.
func (r *repoState) refreshStatus(a *App) {
	repo := r.repo
	a.task("status:"+repo.Dir, func(ctx context.Context) (func(), error) {
		st, err := repo.Status(ctx)
		if err != nil {
			return nil, err
		}
		return func() {
			if a.repo != r {
				return
			}
			changed := !r.loaded || statusChanged(r.status, st)
			r.status, r.loaded, r.statusAt = st, true, time.Now()
			if changed {
				r.version++
				a.changes.statusChanged(a)
			}
		}, nil
	})
}

func statusChanged(a, b gitx.Status) bool {
	if a.Head != b.Head || a.Oid != b.Oid || a.Ahead != b.Ahead || a.Behind != b.Behind || a.Operation != b.Operation || a.Stashes != b.Stashes || len(a.Changes) != len(b.Changes) {
		return true
	}
	for i := range a.Changes {
		if a.Changes[i] != b.Changes[i] {
			return true
		}
	}
	return false
}

// refreshRefs rereads branches, tags, stashes, worktrees and remotes.
func (r *repoState) refreshRefs(a *App) {
	repo := r.repo
	a.task("refs:"+repo.Dir, func(ctx context.Context) (func(), error) {
		branches, err := repo.Branches(ctx)
		if err != nil {
			return nil, err
		}
		tags, _ := repo.Tags(ctx)
		stashes, _ := repo.Stashes(ctx)
		worktrees, _ := repo.Worktrees(ctx)
		remotes, _ := repo.Remotes(ctx)
		return func() {
			if a.repo != r {
				return
			}
			r.branches, r.tags, r.stashes, r.worktrees, r.remotes = branches, tags, stashes, worktrees, remotes
			r.refsAt = time.Now()
			r.version++
		}, nil
	})
}

// gitOp runs a local git operation, then refreshes the repository and
// reports done or the failure.
func (a *App) gitOp(key, done string, fn func(ctx context.Context, repo gitx.Repo) error) {
	r := a.repo
	if r == nil {
		return
	}
	repo := r.repo
	a.task("git:"+key, func(ctx context.Context) (func(), error) {
		err := fn(ctx, repo)
		return func() {
			if a.repo == r {
				r.refreshStatus(a)
				r.refreshRefs(a)
				a.history.dirty = true
			}
			if err != nil {
				a.fail(err)
				return
			}
			if done != "" {
				a.notify(done, "", nil)
			}
		}, nil
	})
}

// netOp runs fetch, pull or push with progress on the repository.
func (a *App) netOp(phase string, fn func(ctx context.Context, repo gitx.Repo, progress gitx.Progress) error) {
	r := a.repo
	if r == nil || r.netPhase != "" {
		return
	}
	r.netPhase, r.netFrac = phase, -1
	repo := r.repo
	a.task("net:"+repo.Dir, func(ctx context.Context) (func(), error) {
		err := fn(ctx, repo, func(_ string, f float64) {
			a.post(func() { r.netFrac = f })
		})
		return func() {
			r.netPhase = ""
			r.refreshStatus(a)
			r.refreshRefs(a)
			a.history.dirty = true
			if err != nil {
				a.fail(err)
				return
			}
			a.notify(sentence(phase+" finished"), "", nil)
		}, nil
	})
}

func timeNow() time.Time { return time.Now() }
