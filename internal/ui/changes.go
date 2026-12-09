package ui

import (
	"context"
	"fmt"
	"image"
	"path/filepath"
	"sort"
	"strings"

	"gioui.org/layout"

	"github.com/aethctl/tendril/internal/diff"
	"github.com/aethctl/tendril/internal/gitx"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

// Sides of the working tree.
const (
	sideWork   = 0 // changes not staged
	sideStaged = 1
)

// changesPage is the working tree: what changed, staging, and the commit.
type changesPage struct {
	side      int
	path      string
	diffs     [2][]diff.File
	diffFor   [2]int // repo version each side was read at
	loading   [2]bool
	fullCtx   bool
	view      diffView
	viewSide  int
	viewGen   int
	untracked map[string]bool // never discarded hunk by hunk; staged whole

	list     scroller
	rows     map[string]*kit.Click
	checks   map[string]*kit.Click
	discards map[string]*kit.IconPlaque

	summary    kit.TextField
	body       kit.TextField
	amend      kit.Toggle
	amendWas   bool
	commit     kit.Plaque
	stageAll   kit.Plaque
	unstage    kit.Plaque
	stash      kit.Plaque
	fetch      kit.Plaque
	pull       kit.Plaque
	push       kit.Plaque
	opGo       kit.Plaque
	opAbort    kit.Plaque
	pluginMenu kit.Plaque
	openRepo   kit.Plaque
	inEditor   kit.Plaque
	inTerm     kit.Plaque
	inFiles    kit.Plaque
	inited     bool
}

func (p *changesPage) init() {
	if p.inited {
		return
	}
	p.inited = true
	p.summary.SingleLine = true
	p.summary.Placeholder = "Summary"
	p.body.SingleLine = false
	p.body.Placeholder = "Description"
	p.amend.Label = "Amend"
}

// statusChanged rereads the diffs the page shows.
func (p *changesPage) statusChanged(a *App) {
	if a.page == pageChanges {
		p.loadDiffs(a)
	}
}

func (p *changesPage) loadDiffs(a *App) {
	r := a.repo
	if r == nil || !r.loaded {
		return
	}
	version := r.version
	repo := r.repo
	full := p.fullCtx
	untracked := []string{}
	p.untracked = map[string]bool{}
	for _, c := range r.status.Changes {
		if c.Untracked {
			p.untracked[c.Path] = true
			if len(untracked) < 64 {
				untracked = append(untracked, c.Path)
			}
		}
	}
	for side := range 2 {
		if p.diffFor[side] == version && p.diffs[side] != nil {
			continue
		}
		side := side
		p.loading[side] = true
		a.task(fmt.Sprintf("diff:%d", side), func(ctx context.Context) (func(), error) {
			t := gitx.DiffTarget{Cached: side == sideStaged}
			if full {
				t.Context = 1 << 20
			}
			files, _, err := repo.Diff(ctx, t)
			if err != nil && !strings.Contains(err.Error(), "bad revision") {
				return func() { p.loading[side] = false }, err
			}
			if side == sideWork {
				for _, path := range untracked {
					f, err := repo.UntrackedDiff(ctx, path)
					if err == nil {
						files = append(files, f)
					}
				}
			}
			return func() {
				p.loading[side] = false
				if a.repo != r {
					return
				}
				if files == nil {
					files = []diff.File{}
				}
				p.diffs[side], p.diffFor[side] = files, version
				if p.viewSide == side {
					p.showSide(side)
				}
			}, nil
		})
	}
}

// showSide puts one side's diff in the viewer, keeping the chosen path.
func (p *changesPage) showSide(side int) {
	p.viewSide = side
	p.view.setFiles(p.diffs[side])
	if p.path != "" {
		p.view.selectPath(p.path)
	}
}

func (p *changesPage) choose(side int, path string) {
	p.side, p.path = side, path
	if p.viewSide != side || p.view.files == nil {
		p.showSide(side)
	} else {
		p.view.selectPath(path)
	}
}

func clickIn(m *map[string]*kit.Click, k string) *kit.Click {
	if *m == nil {
		*m = map[string]*kit.Click{}
	}
	c, ok := (*m)[k]
	if !ok {
		c = &kit.Click{}
		(*m)[k] = c
	}
	return c
}

func (p *changesPage) layout(gtx C, a *App) D {
	th := a.th
	p.init()
	if a.repo == nil {
		return p.noRepo(gtx, a)
	}
	r := a.repo
	if !r.loaded {
		return a.layoutWaiting(gtx, "Reading the working tree")
	}
	if p.diffFor[0] != r.version || p.diffFor[1] != r.version {
		if !p.loading[0] && !p.loading[1] {
			p.loadDiffs(a)
		}
	}
	leftW := min(max(gtx.Dp(340), gtx.Constraints.Max.X*30/100), gtx.Dp(440))
	return layout.Flex{}.Layout(gtx,
		rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(leftW, gtx.Constraints.Max.Y))
			return layout.Inset{Left: 20, Right: 13, Top: 8}.Layout(gtx, func(gtx C) D { return p.left(gtx, a) })
		}),
		rigid(func(gtx C) D {
			vline(gtx, 0, 0, gtx.Constraints.Max.Y, th.R.Vein)
			return D{Size: image.Pt(gtx.Dp(1), gtx.Constraints.Max.Y)}
		}),
		flexed(func(gtx C) D { return p.right(gtx, a) }),
	)
}

func (p *changesPage) noRepo(gtx C, a *App) D {
	th := a.th
	p.openRepo.Kind, p.openRepo.Label = kit.PlaqueGold, "Open a repository"
	if p.openRepo.Clicked(gtx) {
		a.nav.picker.open(a)
	}
	return layout.Center.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			rigid(func(gtx C) D { return txt(gtx, th, th.T.Section, th.R.Fg, "No repository is open") }),
			vgap(8),
			rigid(func(gtx C) D {
				return txt(gtx, th, th.T.Body, th.R.Fg2, "Open a local repository to stage and commit its changes.")
			}),
			vgap(21),
			rigid(func(gtx C) D { return p.openRepo.Layout(gtx, th) }),
		)
	})
}

// listing is one line of the change list.
type listing struct {
	head   bool
	side   int
	title  string
	count  int
	change gitx.Change
}

func (p *changesPage) listings(st gitx.Status) []listing {
	var staged, work, conflicts []gitx.Change
	for _, c := range st.Changes {
		switch {
		case c.Conflict:
			conflicts = append(conflicts, c)
		default:
			if c.Staged() {
				staged = append(staged, c)
			}
			if c.Unstaged() {
				work = append(work, c)
			}
		}
	}
	byPath := func(l []gitx.Change) {
		sort.Slice(l, func(i, j int) bool { return l[i].Path < l[j].Path })
	}
	byPath(staged)
	byPath(work)
	var out []listing
	if len(conflicts) > 0 {
		out = append(out, listing{head: true, side: sideWork, title: "Conflicts", count: len(conflicts)})
		for _, c := range conflicts {
			out = append(out, listing{side: sideWork, change: c})
		}
	}
	out = append(out, listing{head: true, side: sideStaged, title: "Staged", count: len(staged)})
	for _, c := range staged {
		out = append(out, listing{side: sideStaged, change: c})
	}
	out = append(out, listing{head: true, side: sideWork, title: "Changes", count: len(work)})
	for _, c := range work {
		out = append(out, listing{side: sideWork, change: c})
	}
	return out
}

func (p *changesPage) left(gtx C, a *App) D {
	th := a.th
	r := a.repo
	st := r.status
	items := p.listings(st)
	staged := 0
	for _, it := range items {
		if !it.head && it.side == sideStaged {
			staged++
		}
	}
	if p.path == "" {
		for _, it := range items {
			if !it.head {
				p.choose(it.side, it.change.Path)
				break
			}
		}
	}
	return col(gtx,
		rigid(func(gtx C) D { return p.operationBanner(gtx, a) }),
		rigid(func(gtx C) D { return p.syncBar(gtx, a, staged) }),
		vgap(8),
		rigid(func(gtx C) D { return p.openIn(gtx, a) }),
		vgap(8),
		flexed(func(gtx C) D {
			if len(st.Changes) == 0 {
				return layout.Inset{Top: 21}.Layout(gtx, func(gtx C) D {
					return col(gtx,
						rigid(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, "The working tree is clean") }),
						vgap(4),
						rigid(func(gtx C) D {
							return para(gtx, th, th.T.Detail, th.R.Fg2, 3, "Nothing to commit. Edits you make in this repository appear here as they happen.")
						}),
					)
				})
			}
			return p.list.layout(gtx, th, len(items), func(gtx C, i int) D {
				return p.listingRow(gtx, a, items[i])
			})
		}),
		rigid(func(gtx C) D { return p.composer(gtx, a, staged) }),
	)
}

func (p *changesPage) listingRow(gtx C, a *App, it listing) D {
	th := a.th
	if it.head {
		var act *kit.Plaque
		if it.title == "Staged" && it.count > 0 {
			act = &p.unstage
			act.Label = "Unstage all"
		}
		if it.title == "Changes" && it.count > 0 {
			act = &p.stageAll
			act.Label = "Stage all"
		}
		if act != nil {
			act.Kind, act.Small = kit.PlaqueQuiet, true
			if act.Clicked(gtx) {
				if act == &p.unstage {
					a.gitOp("unstage-all", "", func(ctx context.Context, repo gitx.Repo) error { return repo.UnstageAll(ctx) })
				} else {
					a.gitOp("stage-all", "", func(ctx context.Context, repo gitx.Repo) error { return repo.StageAll(ctx) })
				}
			}
		}
		return layout.Inset{Top: 8, Bottom: 4}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(func(gtx C) D { return caps(gtx, th, th.T.Group, th.R.Fg2, 1.4, it.title) }),
				hgap(8),
				rigid(func(gtx C) D { return caps(gtx, th, th.T.MonoSm, th.R.Fg3, 0.8, pad2(it.count)) }),
				flexed(func(gtx C) D {
					w := gtx.Constraints.Max.X
					hairline(gtx, gtx.Dp(10), w-gtx.Dp(10), gtx.Dp(8), th.R.Guide())
					return D{Size: image.Pt(w, gtx.Dp(16))}
				}),
				rigid(func(gtx C) D {
					if act == nil {
						return D{}
					}
					return act.Layout(gtx, th)
				}),
			)
		})
	}
	c := it.change
	key := fmt.Sprint(it.side, c.Path)
	row := clickIn(&p.rows, key)
	check := clickIn(&p.checks, key)
	if row.Clicked(gtx) {
		p.choose(it.side, c.Path)
	}
	if check.Clicked(gtx) {
		path := c.Path
		if it.side == sideStaged {
			a.gitOp("unstage", "", func(ctx context.Context, repo gitx.Repo) error { return repo.Unstage(ctx, path) })
		} else {
			a.gitOp("stage", "", func(ctx context.Context, repo gitx.Repo) error { return repo.Stage(ctx, path) })
		}
		p.side, p.path = 1-it.side, path
	}
	if p.discards == nil {
		p.discards = map[string]*kit.IconPlaque{}
	}
	disc, ok := p.discards[key]
	if !ok {
		disc = &kit.IconPlaque{}
		p.discards[key] = disc
	}
	canDiscard := it.side == sideWork && !c.Untracked && !c.Conflict
	disc.Kind, disc.Small, disc.Icon, disc.Description = kit.PlaqueQuiet, true, icon(iUndo), "Discard changes to this file"
	if canDiscard && disc.Clicked(gtx) {
		path := c.Path
		a.ask("Discard changes to "+baseName(path)+"?",
			"The unstaged edits to "+path+" will be lost. Staged changes stay. This cannot be undone.",
			"Discard changes", true, "", func() {
				a.gitOp("discard", "Changes discarded", func(ctx context.Context, repo gitx.Repo) error { return repo.DiscardChanges(ctx, path) })
			})
	}
	selected := p.side == it.side && p.path == c.Path
	status := c.Work
	if it.side == sideStaged {
		status = c.Index
	}
	if c.Untracked {
		status = '?'
	}
	if c.Conflict {
		status = 'U'
	}
	return listRow(gtx, th, row, selected, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			rigid(func(gtx C) D {
				g := iUnchecked
				ink := th.R.Fg3
				if it.side == sideStaged {
					g, ink = iCheckBox, th.R.Sel
				}
				return check.Layout(gtx, func(gtx C) D { return glyph(gtx, g, 18, ink) })
			}),
			hgap(8),
			flexed(func(gtx C) D {
				path := c.Path
				if c.OrigPath != "" {
					path = c.OrigPath + " → " + c.Path
				}
				return fileLine(gtx, a, path, status, 0, 0)
			}),
			rigid(func(gtx C) D {
				if !canDiscard || !(row.Hovered() || selected) {
					return D{}
				}
				return disc.Layout(gtx, th)
			}),
		)
	})
}

// openIn opens the repository in the editor, a terminal or the file
// manager.
func (p *changesPage) openIn(gtx C, a *App) D {
	th := a.th
	dir := a.repo.repo.Dir
	p.inEditor.Kind, p.inEditor.Label, p.inEditor.Small = kit.PlaqueQuiet, "Editor", true
	p.inTerm.Kind, p.inTerm.Label, p.inTerm.Small = kit.PlaqueQuiet, "Terminal", true
	p.inFiles.Kind, p.inFiles.Label, p.inFiles.Small = kit.PlaqueQuiet, "Files", true
	if p.inEditor.Clicked(gtx) {
		path := dir
		if p.path != "" {
			path = filepath.Join(dir, p.path)
		}
		a.openInEditor(path)
	}
	if p.inTerm.Clicked(gtx) {
		a.openTerminal(dir)
	}
	if p.inFiles.Clicked(gtx) {
		path := dir
		if p.path != "" {
			path = filepath.Join(dir, p.path)
		}
		a.showInFiles(path)
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		rigid(func(gtx C) D { return caps(gtx, th, th.T.MonoSm, th.R.Fg3, 0.8, "Open in") }),
		hgap(4),
		rigid(func(gtx C) D { return p.inEditor.Layout(gtx, th) }),
		rigid(func(gtx C) D { return p.inTerm.Layout(gtx, th) }),
		rigid(func(gtx C) D { return p.inFiles.Layout(gtx, th) }),
	)
}

// operationBanner shows an unfinished merge, rebase, cherry-pick or revert
// and the ways out of it.
func (p *changesPage) operationBanner(gtx C, a *App) D {
	th := a.th
	st := a.repo.status
	if st.Operation == gitx.OpNone {
		return D{}
	}
	op := st.Operation
	conflicts := st.Conflicts()
	p.opGo.Kind, p.opGo.Small, p.opGo.Label = kit.PlaqueLine, true, "Continue"
	p.opAbort.Kind, p.opAbort.Small, p.opAbort.Label = kit.PlaqueQuiet, true, "Abort"
	if p.opGo.Clicked(gtx) && conflicts == 0 {
		a.gitOp("continue", sentence(string(op)+" continued"), func(ctx context.Context, repo gitx.Repo) error { return repo.Continue(ctx, op) })
	}
	if p.opAbort.Clicked(gtx) {
		a.ask("Abort the "+string(op)+"?",
			"The repository returns to where it was before the "+string(op)+" began. Conflict resolutions made so far are lost.",
			"Abort "+string(op), true, "", func() {
				a.gitOp("abort", sentence(string(op)+" aborted"), func(ctx context.Context, repo gitx.Repo) error { return repo.Abort(ctx, op) })
			})
	}
	text := fmt.Sprintf("A %s is in progress.", op)
	if conflicts > 0 {
		text += fmt.Sprintf(" Resolve %s, stage them, then continue.", plural(conflicts, "conflicted file", "conflicted files"))
	} else {
		text += " Every conflict is resolved."
	}
	tone := palette.Attention
	if conflicts > 0 {
		tone = palette.Failed
	}
	return layout.Inset{Bottom: 13}.Layout(gtx, func(gtx C) D {
		return kit.TonedSlabContent(gtx, th, tone, func(gtx C) D {
			return col(gtx,
				rigid(claimW(th, tone, sentence(string(op)))),
				vgap(6),
				rigid(func(gtx C) D { return para(gtx, th, th.T.Detail, th.R.Fg, 3, text) }),
				vgap(8),
				rigid(func(gtx C) D {
					return layout.Flex{}.Layout(gtx,
						rigid(func(gtx C) D { return p.opAbort.Layout(gtx, th) }),
						hgap(4),
						rigid(func(gtx C) D {
							if conflicts > 0 {
								return a.conflictPluginButton(gtx, p)
							}
							return p.opGo.Layout(gtx, th)
						}),
					)
				}),
			)
		})
	})
}

// syncBar is the branch against its upstream with fetch, pull and push.
func (p *changesPage) syncBar(gtx C, a *App, staged int) D {
	th := a.th
	r := a.repo
	st := r.status
	busy := r.netPhase != ""
	p.fetch.Kind, p.fetch.Small, p.fetch.Label, p.fetch.Busy = kit.PlaqueQuiet, true, "Fetch", r.netPhase == "fetch"
	p.pull.Kind, p.pull.Small, p.pull.Label, p.pull.Busy = kit.PlaqueQuiet, true, "Pull", r.netPhase == "pull"
	p.push.Kind, p.push.Small, p.push.Busy = kit.PlaqueQuiet, true, r.netPhase == "push"
	p.push.Label = "Push"
	if st.Upstream == "" && st.Head != "" {
		p.push.Label = "Publish branch"
	}
	// the view's one gold action goes to what moves the work forward
	if staged == 0 {
		switch {
		case st.Upstream == "" && st.Head != "" && st.Oid != "":
			p.push.Kind = kit.PlaqueGold
		case st.Ahead > 0:
			p.push.Kind = kit.PlaqueGold
		case st.Behind > 0:
			p.pull.Kind = kit.PlaqueGold
		}
	}
	if !busy {
		if p.fetch.Clicked(gtx) {
			a.netOp("fetch", func(ctx context.Context, repo gitx.Repo, pr gitx.Progress) error { return repo.Fetch(ctx, pr) })
		}
		if p.pull.Clicked(gtx) {
			a.netOp("pull", func(ctx context.Context, repo gitx.Repo, pr gitx.Progress) error { return repo.Pull(ctx, pr) })
		}
		if p.push.Clicked(gtx) {
			branch, upstream := st.Head, st.Upstream
			watch := a.settings.CIWatch == nil || *a.settings.CIWatch
			a.netOp("push", func(ctx context.Context, repo gitx.Repo, pr gitx.Progress) error {
				remote := "origin"
				if upstream != "" {
					remote = strings.SplitN(upstream, "/", 2)[0]
				}
				var slug, sha string
				if watch {
					if remotes, err := repo.Remotes(ctx); err == nil {
						for _, rm := range remotes {
							if rm.Name == remote {
								slug = gitx.SlugFromURL(rm.Push)
								break
							}
						}
					}
					if st, err := repo.Status(ctx); err == nil {
						sha = st.Oid
					}
				}
				err := repo.Push(ctx, remote, branch, upstream == "", pr)
				if err == nil && slug != "" && sha != "" {
					a.post(func() { a.startCI(slug, sha, branch) })
				}
				return err
			})
		}
	}
	return col(gtx,
		rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(func(gtx C) D { return glyph(gtx, iSplit, 16, th.R.Fg2) }),
				hgap(8),
				flexed(func(gtx C) D {
					head := st.Head
					if head == "" {
						head = "detached at " + short(st.Oid)
					}
					up := st.Upstream
					if up == "" {
						up = "not published"
					}
					return col(gtx,
						rigid(func(gtx C) D { return txt(gtx, th, monoStyle(th, 12, 17), th.R.Fg, head) }),
						rigid(func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								rigid(func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg3, up) }),
								hgap(8),
								rigid(func(gtx C) D { return a.aheadBehind(gtx, st.Ahead, st.Behind) }),
							)
						}),
					)
				}),
				rigid(func(gtx C) D { return p.fetch.Layout(gtx, th) }),
				rigid(func(gtx C) D {
					if st.Upstream == "" {
						return D{}
					}
					return p.pull.Layout(gtx, th)
				}),
				rigid(func(gtx C) D {
					if st.Head == "" {
						return D{}
					}
					return p.push.Layout(gtx, th)
				}),
			)
		}),
		rigid(func(gtx C) D {
			if !busy {
				return D{}
			}
			bp := kit.BladeProgress{Fraction: r.netFrac, Active: true}
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D { return bp.Layout(gtx, th) })
		}),
	)
}

// composer is the commit message and the commit action.
func (p *changesPage) composer(gtx C, a *App, staged int) D {
	th := a.th
	r := a.repo
	st := r.status
	if p.amend.Changed() && p.amend.Value && !p.amendWas {
		// fill the message with the commit being amended, if empty
		if strings.TrimSpace(p.summary.Text()) == "" {
			repo := r.repo
			a.task("head-message", func(ctx context.Context) (func(), error) {
				msg, err := repo.HeadMessage(ctx)
				return func() {
					sum, body, _ := strings.Cut(strings.TrimSpace(msg), "\n")
					p.summary.SetText(sum)
					p.body.SetText(strings.TrimSpace(body))
				}, err
			})
		}
	}
	p.amendWas = p.amend.Value
	branch := st.Head
	if branch == "" {
		branch = "detached HEAD"
	}
	p.commit.Kind, p.commit.Label = kit.PlaqueLine, "Commit to "+branch
	if p.amend.Value {
		p.commit.Label = "Amend last commit"
	}
	canCommit := (staged > 0 || p.amend.Value) && strings.TrimSpace(p.summary.Text()) != "" && st.Conflicts() == 0
	if staged > 0 {
		p.commit.Kind = kit.PlaqueGold
	}
	if p.commit.Clicked(gtx) && canCommit {
		msg := strings.TrimSpace(p.summary.Text())
		if body := strings.TrimSpace(p.body.Text()); body != "" {
			msg += "\n\n" + body
		}
		opt := gitx.CommitOptions{Amend: p.amend.Value}
		do := func() {
			a.gitOp("commit", "", func(ctx context.Context, repo gitx.Repo) error {
				oid, err := repo.Commit(ctx, msg, opt)
				if err == nil {
					a.post(func() {
						p.summary.SetText("")
						p.body.SetText("")
						p.amend.Value, p.amendWas = false, false
						a.notify("Committed "+short(oid), "", nil)
					})
				}
				return err
			})
		}
		if opt.Amend && st.Upstream != "" && st.Ahead == 0 {
			a.ask("Amend a pushed commit?",
				"The last commit is already on "+st.Upstream+". Amending rewrites it, and the branch would then need a force push to publish, which Tendril never does for you.",
				"Amend anyway", true, "", do)
		} else {
			do()
		}
	}
	p.stash.Kind, p.stash.Small, p.stash.Label = kit.PlaqueQuiet, true, "Stash all"
	if p.stash.Clicked(gtx) && len(st.Changes) > 0 {
		a.gitOp("stash", "Changes stashed", func(ctx context.Context, repo gitx.Repo) error {
			return repo.StashPush(ctx, "Stashed by Tendril", true)
		})
	}
	hint := ""
	switch {
	case st.Conflicts() > 0:
		hint = "Resolve conflicts before committing."
	case staged == 0 && !p.amend.Value:
		hint = "Stage changes to commit them."
	case strings.TrimSpace(p.summary.Text()) == "":
		hint = "Write a summary to commit."
	}
	return layout.Inset{Top: 8, Bottom: 13}.Layout(gtx, func(gtx C) D {
		return col(gtx,
			rigid(func(gtx C) D {
				w := gtx.Constraints.Max.X
				hairline(gtx, 0, w, 0, th.R.Vein)
				return D{Size: image.Pt(w, gtx.Dp(13))}
			}),
			rigid(func(gtx C) D { return p.summary.Layout(gtx, th) }),
			vgap(6),
			rigid(func(gtx C) D {
				gtx.Constraints.Min.Y = gtx.Dp(72)
				gtx.Constraints.Max.Y = gtx.Dp(140)
				return p.body.Layout(gtx, th)
			}),
			vgap(8),
			rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					rigid(func(gtx C) D { return p.amend.Layout(gtx, th) }),
					flexed(func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
					rigid(func(gtx C) D {
						if len(st.Changes) == 0 {
							return D{}
						}
						return p.stash.Layout(gtx, th)
					}),
				)
			}),
			vgap(8),
			rigid(func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				if !canCommit {
					gtx = gtx.Disabled()
				}
				return p.commit.Layout(gtx, th)
			}),
			rigid(func(gtx C) D {
				if hint == "" {
					return D{}
				}
				return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg3, hint) })
			}),
		)
	})
}

// right is the diff of the chosen file with staging controls.
func (p *changesPage) right(gtx C, a *App) D {
	act := diffActions{onContext: func(full bool) {
		p.fullCtx = full
		p.diffFor = [2]int{-1, -1}
		p.loadDiffs(a)
	}}
	if p.viewSide == sideWork {
		act.hunkLabel, act.lineLabel = "Stage hunk", "Stage lines"
		act.onHunk = func(f diff.File, h int) { p.applyHunks(a, f, map[int]diff.Selection{h: nil}, false) }
		act.onLines = func(f diff.File, sel map[int]diff.Selection) { p.applyHunks(a, f, sel, false) }
		act.onDiscard = func(f diff.File, h int) {
			a.ask("Discard this hunk?",
				fmt.Sprintf("The lines it changes in %s return to their staged content. This cannot be undone.", f.Path()),
				"Discard hunk", true, "", func() {
					patch, err := diff.BuildPatch(f, map[int]diff.Selection{h: nil}, false)
					if err != nil {
						a.fail(err)
						return
					}
					a.gitOp("discard-hunk", "Hunk discarded", func(ctx context.Context, repo gitx.Repo) error { return repo.DiscardPatch(ctx, patch) })
				})
		}
		if f, ok := p.view.current(); ok && p.untracked[f.Path()] {
			act.onDiscard = nil // untracked files have nothing to return to
		}
	} else {
		act.hunkLabel, act.lineLabel = "Unstage hunk", "Unstage lines"
		act.onHunk = func(f diff.File, h int) { p.applyHunks(a, f, map[int]diff.Selection{h: nil}, true) }
		act.onLines = func(f diff.File, sel map[int]diff.Selection) { p.applyHunks(a, f, sel, true) }
	}
	empty := "Choose a file to see its changes."
	if p.loading[p.viewSide] {
		empty = "Reading the diff."
	}
	return p.view.layout(gtx, a, act, empty)
}

// applyHunks stages (or with unstage, unstages) chosen hunks and lines.
// Untracked files are staged whole.
func (p *changesPage) applyHunks(a *App, f diff.File, sel map[int]diff.Selection, unstage bool) {
	if p.untracked[f.Path()] && !unstage {
		path := f.Path()
		a.gitOp("stage", "", func(ctx context.Context, repo gitx.Repo) error { return repo.Stage(ctx, path) })
		return
	}
	patch, err := diff.BuildPatch(f, sel, unstage)
	if err != nil {
		a.fail(err)
		return
	}
	a.gitOp("apply", "", func(ctx context.Context, repo gitx.Repo) error { return repo.ApplyToIndex(ctx, patch, unstage) })
}
