package ui

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"

	"gioui.org/layout"

	"github.com/aethctl/tendril/internal/diff"
	"github.com/aethctl/tendril/internal/gh"
	"github.com/aethctl/tendril/internal/gitx"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

const (
	refsBranches = iota
	refsTags
	refsRemotes
	refsWorktrees
	refsStashes
	refsCompare
)

// branchesPage holds everything named in the repository: branches, tags,
// remotes, worktrees and stashes, and a comparison of two of them.
type branchesPage struct {
	tabs    kit.Tabs
	search  kit.Search
	list    scroller
	clicks  map[string]*kit.Click
	acts    map[string]*kit.Plaque
	newItem kit.Plaque
	prune   kit.Plaque

	// compare
	base, head kit.Picker
	baseRef    string
	headRef    string
	cmpFor     string
	cmpAhead   []gitx.Commit
	cmpBehind  int
	cmpView    diffView
	cmpErr     string
	cmpList    scroller
}

func (p *branchesPage) act(key, label string, kind kit.PlaqueKind) *kit.Plaque {
	if p.acts == nil {
		p.acts = map[string]*kit.Plaque{}
	}
	pl, ok := p.acts[key]
	if !ok {
		pl = &kit.Plaque{}
		p.acts[key] = pl
	}
	pl.Label, pl.Kind, pl.Small = label, kind, true
	return pl
}

func (p *branchesPage) layout(gtx C, a *App) D {
	th := a.th
	if a.repo == nil {
		return a.changes.noRepo(gtx, a)
	}
	r := a.repo
	counts := func(remote bool) int {
		n := 0
		for _, b := range r.branches {
			if b.Remote == remote {
				n++
			}
		}
		return n
	}
	p.tabs.Labels = []string{
		fmt.Sprintf("Branches %s", pad2(counts(false))),
		fmt.Sprintf("Tags %s", pad2(len(r.tags))),
		fmt.Sprintf("Remotes %s", pad2(len(r.remotes))),
		fmt.Sprintf("Worktrees %s", pad2(len(r.worktrees))),
		fmt.Sprintf("Stashes %s", pad2(len(r.stashes))),
		"Compare",
	}
	if _, ok := p.tabs.Changed(); ok {
		p.list.Position = layout.Position{}
	}
	p.search.Placeholder = "Filter"
	return layout.Inset{Left: 28, Right: 18, Top: 8}.Layout(gtx, func(gtx C) D {
		return col(gtx,
			rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					flexed(func(gtx C) D { return p.tabs.Layout(gtx, th) }),
					rigid(func(gtx C) D {
						if p.tabs.Selected == refsCompare {
							return D{}
						}
						return fixedWidth(gtx, gtx.Dp(220), func(gtx C) D { return p.search.Layout(gtx, th) })
					}),
					hgap(8),
					rigid(func(gtx C) D { return p.headAction(gtx, a) }),
				)
			}),
			vgap(13),
			flexed(func(gtx C) D {
				switch p.tabs.Selected {
				case refsTags:
					return p.tagList(gtx, a)
				case refsRemotes:
					return p.remoteList(gtx, a)
				case refsWorktrees:
					return p.worktreeList(gtx, a)
				case refsStashes:
					return p.stashList(gtx, a)
				case refsCompare:
					return p.compare(gtx, a)
				}
				return p.branchList(gtx, a)
			}),
		)
	})
}

// headAction is the tab's one way to make something new.
func (p *branchesPage) headAction(gtx C, a *App) D {
	th := a.th
	label := ""
	switch p.tabs.Selected {
	case refsBranches:
		label = "New branch"
	case refsTags:
		label = "New tag"
	case refsRemotes:
		label = "Add remote"
	case refsWorktrees:
		label = "Add worktree"
	case refsStashes:
		label = "Stash changes"
	default:
		return D{}
	}
	p.newItem.Kind, p.newItem.Label, p.newItem.Small = kit.PlaqueLine, label, true
	if p.newItem.Clicked(gtx) {
		switch p.tabs.Selected {
		case refsBranches:
			p.newBranch(a, "")
		case refsTags:
			p.newTag(a)
		case refsRemotes:
			p.addRemote(a)
		case refsWorktrees:
			p.addWorktree(a)
		case refsStashes:
			f := newForm("Stash changes", "Your uncommitted changes, untracked files included, are put aside and the working tree is left clean.", "Stash", func(v []string, _ []bool) {
				msg := v[0]
				a.gitOp("stash", "Changes stashed", func(ctx context.Context, repo gitx.Repo) error { return repo.StashPush(ctx, msg, true) })
			})
			f.text("Message", "", "What these changes are", false, nil)
			a.openModal(f)
		}
	}
	return p.newItem.Layout(gtx, th)
}

func (p *branchesPage) matches(s string) bool {
	q := strings.ToLower(strings.TrimSpace(p.search.Text()))
	return q == "" || strings.Contains(strings.ToLower(s), q)
}

// branchCheck validates a branch name with git's own rules.
func branchCheck(a *App) func(string) string {
	return func(name string) string {
		if a.repo == nil {
			return ""
		}
		if err := a.repo.repo.ValidBranchName(context.Background(), name); err != nil {
			return "Git does not accept this name."
		}
		for _, b := range a.repo.branches {
			if !b.Remote && b.Name == name {
				return "A branch with this name exists."
			}
		}
		return ""
	}
}

func (p *branchesPage) newBranch(a *App, start string) {
	from := start
	if from == "" {
		from = a.repo.status.Head
	}
	f := newForm("New branch", "", "Create branch", func(v []string, flags []bool) {
		name, startAt, checkout := v[0], v[1], flags[2]
		a.gitOp("branch", "Branch "+name+" created", func(ctx context.Context, repo gitx.Repo) error {
			return repo.CreateBranch(ctx, name, startAt, checkout)
		})
	})
	f.text("Name", "", "feat/something", true, branchCheck(a))
	f.text("Start at", from, "HEAD", false, nil)
	f.flag("Switch to it", true)
	a.openModal(f)
}

func (p *branchesPage) branchList(gtx C, a *App) D {
	th := a.th
	r := a.repo
	var shown []gitx.Branch
	for _, b := range r.branches {
		if p.matches(b.Name) {
			shown = append(shown, b)
		}
	}
	if len(shown) == 0 {
		return emptyNote(gtx, th, "No branch matches.")
	}
	return p.list.layout(gtx, th, len(shown), func(gtx C, i int) D {
		b := shown[i]
		key := "b" + b.Name
		click := clickIn(&p.clicks, key)
		sw := p.act(key+"sw", "Switch", kit.PlaqueQuiet)
		more := p.act(key+"rn", "Rename", kit.PlaqueQuiet)
		del := p.act(key+"del", "Delete", kit.PlaqueQuiet)
		cmp := p.act(key+"cmp", "Compare", kit.PlaqueQuiet)
		if sw.Clicked(gtx) && !b.Head {
			p.switchTo(a, b)
		}
		if cmp.Clicked(gtx) {
			p.baseRef, p.headRef = r.status.Head, b.Name
			if b.Remote || p.baseRef == b.Name {
				p.baseRef = defaultBranch(r)
			}
			p.tabs.Selected = refsCompare
		}
		if more.Clicked(gtx) && !b.Remote {
			from := b.Name
			f := newForm("Rename "+from, "", "Rename", func(v []string, _ []bool) {
				to := v[0]
				a.gitOp("rename", "Renamed to "+to, func(ctx context.Context, repo gitx.Repo) error { return repo.RenameBranch(ctx, from, to) })
			})
			f.text("New name", from, "", true, branchCheck(a))
			a.openModal(f)
		}
		if del.Clicked(gtx) && !b.Remote && !b.Head {
			name := b.Name
			a.ask("Delete the branch "+name+"?",
				"Only a branch fully merged into its upstream or HEAD is deleted; git refuses otherwise and nothing is lost. The remote branch, if any, stays.",
				"Delete branch", true, "", func() {
					a.gitOp("delete-branch", "Branch "+name+" deleted", func(ctx context.Context, repo gitx.Repo) error { return repo.DeleteBranch(ctx, name) })
				})
		}
		return listRow(gtx, th, click, b.Head, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(func(gtx C) D {
					g, ink := iSplit, th.R.Fg3
					if b.Remote {
						g = iPublic
					}
					if b.Head {
						ink = th.R.Sel
					}
					return glyph(gtx, g, 16, ink)
				}),
				hgap(10),
				flexed(func(gtx C) D {
					return col(gtx,
						rigid(func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								rigid(func(gtx C) D {
									style := monoStyle(th, 12, 17)
									if b.Head {
										style = semibold(style)
									}
									return txt(gtx, th, style, th.R.Fg, b.Name)
								}),
								hgap(8),
								rigid(func(gtx C) D {
									if b.Head {
										return claimW(th, palette.Alive, "Checked out")(gtx)
									}
									if b.Gone {
										return claimW(th, palette.Attention, "Upstream gone")(gtx)
									}
									return D{}
								}),
							)
						}),
						rigid(func(gtx C) D {
							meta := firstLine(b.Subject)
							if !b.Date.IsZero() {
								meta += " · " + gh.Since(b.Date, gtx.Now)
							}
							if b.Upstream != "" {
								meta += " · tracks " + b.Upstream
							}
							return txt(gtx, th, th.T.Detail, th.R.Fg2, meta)
						}),
					)
				}),
				rigid(func(gtx C) D { return a.aheadBehind(gtx, b.Ahead, b.Behind) }),
				hgap(13),
				rigid(func(gtx C) D {
					if !(click.Hovered() || b.Head) {
						return D{}
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						rigid(func(gtx C) D { return cmp.Layout(gtx, th) }),
						rigid(func(gtx C) D {
							if b.Remote {
								return D{}
							}
							return more.Layout(gtx, th)
						}),
						rigid(func(gtx C) D {
							if b.Remote || b.Head {
								return D{}
							}
							return del.Layout(gtx, th)
						}),
						rigid(func(gtx C) D {
							if b.Head {
								return D{}
							}
							return sw.Layout(gtx, th)
						}),
					)
				}),
			)
		})
	})
}

// switchTo checks a branch out. Git refuses when uncommitted changes would
// be overwritten; Tendril shows that refusal rather than forcing.
func (p *branchesPage) switchTo(a *App, b gitx.Branch) {
	name := b.Name
	if b.Remote {
		local := name[strings.Index(name, "/")+1:]
		for _, x := range a.repo.branches {
			if !x.Remote && x.Name == local {
				p.switchTo(a, x)
				return
			}
		}
	}
	a.gitOp("switch", "Switched to "+name, func(ctx context.Context, repo gitx.Repo) error { return repo.Switch(ctx, b) })
}

func defaultBranch(r *repoState) string {
	for _, n := range []string{"main", "master", "trunk", "develop"} {
		for _, b := range r.branches {
			if !b.Remote && b.Name == n {
				return n
			}
		}
	}
	return r.status.Head
}

func (p *branchesPage) newTag(a *App) {
	f := newForm("New tag", "A tag marks a commit. Annotated tags, with a message, record who tagged and when. The tag stays local until you push it.", "Create tag", func(v []string, _ []bool) {
		name, target, msg := v[0], v[1], v[2]
		a.gitOp("tag", "Tag "+name+" created", func(ctx context.Context, repo gitx.Repo) error { return repo.CreateTag(ctx, name, target, msg) })
	})
	f.text("Name", "", "v1.0.0", true, func(s string) string {
		for _, t := range a.repo.tags {
			if t.Name == s {
				return "A tag with this name exists."
			}
		}
		if strings.ContainsAny(s, " ~^:?*[\\") {
			return "Git does not accept this name."
		}
		return ""
	})
	f.text("Commit", "HEAD", "", true, nil)
	f.long("Message", "", "Leave empty for a lightweight tag")
	a.openModal(f)
}

func (p *branchesPage) tagList(gtx C, a *App) D {
	th := a.th
	var shown []gitx.Tag
	for _, t := range a.repo.tags {
		if p.matches(t.Name) {
			shown = append(shown, t)
		}
	}
	if len(shown) == 0 {
		return emptyNote(gtx, th, "No tags yet. Tags mark releases and other points in history.")
	}
	return p.list.layout(gtx, th, len(shown), func(gtx C, i int) D {
		t := shown[i]
		click := clickIn(&p.clicks, "t"+t.Name)
		if click.Clicked(gtx) {
			copyText(gtx, t.Name)
			a.notify("Tag name copied", "", nil)
		}
		return listRow(gtx, th, click, false, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(func(gtx C) D { return glyph(gtx, iTag, 16, th.R.Amber) }),
				hgap(10),
				rigid(func(gtx C) D {
					return fixedWidth(gtx, gtx.Dp(180), func(gtx C) D { return txt(gtx, th, monoStyle(th, 12, 17), th.R.Fg, t.Name) })
				}),
				flexed(func(gtx C) D { return txt(gtx, th, th.T.Detail, th.R.Fg2, firstLine(t.Subject)) }),
				rigid(func(gtx C) D {
					s := short(t.Oid)
					if !t.Date.IsZero() {
						s = t.Date.Format("2 Jan 2006") + " · " + s
					}
					return txt(gtx, th, monoStyle(th, 10, 15), th.R.Fg3, s)
				}),
			)
		})
	})
}

func (p *branchesPage) addRemote(a *App) {
	f := newForm("Add remote", "", "Add remote", func(v []string, _ []bool) {
		name, url := v[0], v[1]
		a.gitOp("remote-add", "Remote "+name+" added", func(ctx context.Context, repo gitx.Repo) error { return repo.AddRemote(ctx, name, url) })
	})
	f.text("Name", "upstream", "", true, func(s string) string {
		for _, r := range a.repo.remotes {
			if r.Name == s {
				return "A remote with this name exists."
			}
		}
		return ""
	})
	f.text("URL", "", "https://github.com/owner/repository.git", true, nil)
	a.openModal(f)
}

func (p *branchesPage) remoteList(gtx C, a *App) D {
	th := a.th
	remotes := a.repo.remotes
	if len(remotes) == 0 {
		return emptyNote(gtx, th, "This repository has no remotes. Add one to fetch from and push to it.")
	}
	return p.list.layout(gtx, th, len(remotes), func(gtx C, i int) D {
		r := remotes[i]
		key := "r" + r.Name
		click := clickIn(&p.clicks, key)
		edit := p.act(key+"e", "Edit URL", kit.PlaqueQuiet)
		ren := p.act(key+"r", "Rename", kit.PlaqueQuiet)
		del := p.act(key+"d", "Remove", kit.PlaqueQuiet)
		if edit.Clicked(gtx) {
			name := r.Name
			f := newForm("Edit "+name, "", "Save", func(v []string, _ []bool) {
				url := v[0]
				a.gitOp("remote-url", "Remote updated", func(ctx context.Context, repo gitx.Repo) error { return repo.SetRemoteURL(ctx, name, url) })
			})
			f.text("URL", r.Fetch, "", true, nil)
			a.openModal(f)
		}
		if ren.Clicked(gtx) {
			from := r.Name
			f := newForm("Rename "+from, "", "Rename", func(v []string, _ []bool) {
				to := v[0]
				a.gitOp("remote-rename", "Remote renamed", func(ctx context.Context, repo gitx.Repo) error { return repo.RenameRemote(ctx, from, to) })
			})
			f.text("New name", from, "", true, nil)
			a.openModal(f)
		}
		if del.Clicked(gtx) {
			name := r.Name
			a.ask("Remove the remote "+name+"?",
				"Its remote-tracking branches are removed from this repository. Nothing on the server changes.",
				"Remove remote", true, "", func() {
					a.gitOp("remote-remove", "Remote removed", func(ctx context.Context, repo gitx.Repo) error { return repo.RemoveRemote(ctx, name) })
				})
		}
		return listRow(gtx, th, click, false, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(func(gtx C) D { return glyph(gtx, iPublic, 16, th.R.Fg3) }),
				hgap(10),
				rigid(func(gtx C) D {
					return fixedWidth(gtx, gtx.Dp(140), func(gtx C) D { return txt(gtx, th, monoStyle(th, 12, 17), th.R.Fg, r.Name) })
				}),
				flexed(func(gtx C) D {
					return col(gtx,
						rigid(func(gtx C) D { return txt(gtx, th, monoStyle(th, 11, 16), th.R.Fg2, r.Fetch) }),
						rigid(func(gtx C) D {
							if slug := gitx.SlugFromURL(r.Fetch); slug != "" {
								return txt(gtx, th, th.T.Caption, th.R.Fg3, "GitHub · "+slug)
							}
							return D{}
						}),
					)
				}),
				rigid(func(gtx C) D {
					if !click.Hovered() {
						return D{}
					}
					return layout.Flex{}.Layout(gtx,
						rigid(func(gtx C) D { return edit.Layout(gtx, th) }),
						rigid(func(gtx C) D { return ren.Layout(gtx, th) }),
						rigid(func(gtx C) D { return del.Layout(gtx, th) }),
					)
				}),
			)
		})
	})
}

func (p *branchesPage) addWorktree(a *App) {
	parent := filepath.Dir(a.repo.repo.Dir)
	f := newForm("Add worktree", "A worktree is a second checkout of this repository in its own folder, on its own branch.", "Add worktree", func(v []string, flags []bool) {
		branch, path, create := v[0], expandHome(v[1]), flags[2]
		a.gitOp("worktree-add", "Worktree added", func(ctx context.Context, repo gitx.Repo) error { return repo.AddWorktree(ctx, path, branch, create) })
	})
	b := f.text("Branch", "", "feat/something", true, nil)
	_ = b
	f.text("Folder", filepath.Join(parent, a.repo.name()+"-worktree"), "", true, func(s string) string {
		if _, err := os.Stat(expandHome(s)); err == nil {
			return "That folder exists; choose a new one."
		}
		return ""
	})
	f.flag("Create the branch", true)
	a.openModal(f)
}

func (p *branchesPage) worktreeList(gtx C, a *App) D {
	th := a.th
	wts := a.repo.worktrees
	p.prune.Kind, p.prune.Label, p.prune.Small = kit.PlaqueQuiet, "Prune missing", true
	if p.prune.Clicked(gtx) {
		a.gitOp("worktree-prune", "Worktrees pruned", func(ctx context.Context, repo gitx.Repo) error { return repo.PruneWorktrees(ctx) })
	}
	return col(gtx,
		flexed(func(gtx C) D {
			return p.list.layout(gtx, th, len(wts), func(gtx C, i int) D {
				w := wts[i]
				key := "w" + w.Path
				click := clickIn(&p.clicks, key)
				open := p.act(key+"o", "Open", kit.PlaqueQuiet)
				rm := p.act(key+"rm", "Remove", kit.PlaqueQuiet)
				if open.Clicked(gtx) {
					a.openRepo(w.Path)
				}
				if rm.Clicked(gtx) && i > 0 {
					path := w.Path
					a.ask("Remove this worktree?",
						"The folder "+tildePath(path)+" is removed. Git refuses if it holds uncommitted changes, so no work is lost. The branch stays.",
						"Remove worktree", true, "", func() {
							a.gitOp("worktree-remove", "Worktree removed", func(ctx context.Context, repo gitx.Repo) error { return repo.RemoveWorktree(ctx, path) })
						})
				}
				current := w.Path == a.repo.repo.Dir
				return listRow(gtx, th, click, current, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						rigid(func(gtx C) D { return glyph(gtx, iFolder, 16, th.R.Fg3) }),
						hgap(10),
						flexed(func(gtx C) D {
							return col(gtx,
								rigid(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, tildePath(w.Path)) }),
								rigid(func(gtx C) D {
									b := w.Branch
									if b == "" {
										b = "detached at " + short(w.Head)
									}
									if i == 0 {
										b += " · main worktree"
									}
									if w.Prunable {
										b += " · folder missing"
									}
									return txt(gtx, th, monoStyle(th, 10, 15), th.R.Fg2, b)
								}),
							)
						}),
						rigid(func(gtx C) D {
							if !click.Hovered() || current {
								return D{}
							}
							return layout.Flex{}.Layout(gtx,
								rigid(func(gtx C) D { return open.Layout(gtx, th) }),
								rigid(func(gtx C) D {
									if i == 0 {
										return D{}
									}
									return rm.Layout(gtx, th)
								}),
							)
						}),
					)
				})
			})
		}),
		rigid(func(gtx C) D {
			return layout.Inset{Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D { return p.prune.Layout(gtx, th) })
		}),
	)
}

func (p *branchesPage) stashList(gtx C, a *App) D {
	th := a.th
	stashes := a.repo.stashes
	if len(stashes) == 0 {
		return emptyNote(gtx, th, "No stashes. Stashing puts uncommitted changes aside so you can switch branches.")
	}
	return p.list.layout(gtx, th, len(stashes), func(gtx C, i int) D {
		s := stashes[i]
		key := "s" + s.Ref + s.Oid
		click := clickIn(&p.clicks, key)
		apply := p.act(key+"a", "Apply", kit.PlaqueQuiet)
		pop := p.act(key+"p", "Pop", kit.PlaqueLine)
		drop := p.act(key+"d", "Drop", kit.PlaqueQuiet)
		ref := s.Ref
		if apply.Clicked(gtx) {
			a.gitOp("stash-apply", "Stash applied", func(ctx context.Context, repo gitx.Repo) error { return repo.StashApply(ctx, ref) })
		}
		if pop.Clicked(gtx) {
			a.gitOp("stash-pop", "Stash applied and dropped", func(ctx context.Context, repo gitx.Repo) error { return repo.StashPop(ctx, ref) })
		}
		if drop.Clicked(gtx) {
			a.ask("Drop "+ref+"?",
				"The stashed changes \""+firstLine(s.Message)+"\" are deleted. This cannot be undone from Tendril.",
				"Drop stash", true, "", func() {
					a.gitOp("stash-drop", "Stash dropped", func(ctx context.Context, repo gitx.Repo) error { return repo.StashDrop(ctx, ref) })
				})
		}
		return listRow(gtx, th, click, false, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(func(gtx C) D { return caps(gtx, th, th.T.MonoSm, th.R.Fg3, 0.8, pad2(i)) }),
				hgap(13),
				flexed(func(gtx C) D {
					return col(gtx,
						rigid(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, s.Message) }),
						rigid(func(gtx C) D {
							meta := ref
							if !s.Date.IsZero() {
								meta += " · " + gh.Since(s.Date, gtx.Now) + " ago"
							}
							return txt(gtx, th, monoStyle(th, 10, 15), th.R.Fg3, meta)
						}),
					)
				}),
				rigid(func(gtx C) D {
					return layout.Flex{}.Layout(gtx,
						rigid(func(gtx C) D { return drop.Layout(gtx, th) }),
						rigid(func(gtx C) D { return apply.Layout(gtx, th) }),
						hgap(4),
						rigid(func(gtx C) D { return pop.Layout(gtx, th) }),
					)
				}),
			)
		})
	})
}

// compare shows what head has that base has not, and the combined diff
// from their merge base, as a pull request would.
func (p *branchesPage) compare(gtx C, a *App) D {
	th := a.th
	r := a.repo
	var names []string
	for _, b := range r.branches {
		names = append(names, b.Name)
	}
	for _, t := range r.tags {
		names = append(names, t.Name)
	}
	if p.baseRef == "" {
		p.baseRef = defaultBranch(r)
	}
	if p.headRef == "" {
		p.headRef = r.status.Head
	}
	index := func(s string) int {
		for i, n := range names {
			if n == s {
				return i
			}
		}
		return 0
	}
	if i, ok := p.base.Changed(gtx); ok && i < len(names) {
		p.baseRef = names[i]
	}
	if i, ok := p.head.Changed(gtx); ok && i < len(names) {
		p.headRef = names[i]
	}
	key := p.baseRef + "..." + p.headRef + fmt.Sprint(r.version)
	if key != p.cmpFor && len(names) > 0 {
		p.cmpFor = key
		p.cmpErr = ""
		base, head := p.baseRef, p.headRef
		repo := r.repo
		a.task("compare", func(ctx context.Context) (func(), error) {
			ahead, behind, err := repo.Compare(ctx, base, head)
			if err != nil {
				return func() { p.cmpErr = err.Error(); p.cmpAhead = nil; p.cmpView.setFiles(nil) }, nil
			}
			mb, err := repo.MergeBase(ctx, base, head)
			var files []diff.File
			if err == nil {
				files, _, err = repo.Diff(ctx, gitx.DiffTarget{From: mb, To: head})
			}
			return func() {
				p.cmpAhead, p.cmpBehind = ahead, behind
				if files == nil {
					files = []diff.File{}
				}
				p.cmpView.setFiles(files)
				if err != nil {
					p.cmpErr = err.Error()
				}
			}, nil
		})
	}
	return col(gtx,
		rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(func(gtx C) D { return caps(gtx, th, th.T.MonoSm, th.R.Fg3, 0.8, "Base") }),
				hgap(8),
				rigid(func(gtx C) D {
					return fixedWidth(gtx, gtx.Dp(220), func(gtx C) D { return p.base.Layout(gtx, th, "Base", names, index(p.baseRef)) })
				}),
				hgap(13),
				rigid(func(gtx C) D { return glyph(gtx, iArrowBack, 16, th.R.Fg3) }),
				hgap(13),
				rigid(func(gtx C) D { return caps(gtx, th, th.T.MonoSm, th.R.Fg3, 0.8, "Compare") }),
				hgap(8),
				rigid(func(gtx C) D {
					return fixedWidth(gtx, gtx.Dp(220), func(gtx C) D { return p.head.Layout(gtx, th, "Compare", names, index(p.headRef)) })
				}),
				hgap(21),
				flexed(func(gtx C) D {
					s := fmt.Sprintf("%s ahead · %s behind", plural(len(p.cmpAhead), "commit", "commits"), fmt.Sprint(p.cmpBehind))
					if p.cmpErr != "" {
						s = sentence(p.cmpErr)
					}
					return txt(gtx, th, th.T.Detail, th.R.Fg2, s)
				}),
			)
		}),
		vgap(13),
		rigid(func(gtx C) D {
			if len(p.cmpAhead) == 0 {
				return D{}
			}
			gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y/3, gtx.Dp(26)*len(p.cmpAhead)+gtx.Dp(4))
			return p.cmpList.layout(gtx, th, len(p.cmpAhead), func(gtx C, i int) D {
				c := p.cmpAhead[i]
				return layout.Inset{Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						rigid(func(gtx C) D { return txt(gtx, th, monoStyle(th, 10, 15), th.R.Lapis, short(c.Oid)) }),
						hgap(13),
						flexed(func(gtx C) D { return txt(gtx, th, th.T.Label, th.R.Fg, c.Subject) }),
						rigid(func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg3, c.Author+" · "+gh.Since(c.Date, gtx.Now)) }),
					)
				})
			})
		}),
		rigid(func(gtx C) D {
			w := gtx.Constraints.Max.X
			hairline(gtx, 0, w, gtx.Dp(6), th.R.Vein)
			return D{Size: image.Pt(w, gtx.Dp(13))}
		}),
		flexed(func(gtx C) D {
			return p.cmpView.layout(gtx, a, diffActions{}, "The two are the same.")
		}),
	)
}
