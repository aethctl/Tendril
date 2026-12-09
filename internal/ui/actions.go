package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"github.com/aethctl/tendril/internal/desktop"
	"github.com/aethctl/tendril/internal/gh"
	"github.com/aethctl/tendril/internal/logview"
	"github.com/aethctl/tendril/internal/xdg"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

const (
	runsAll = iota
	runsFailed
	runsActive
	runsBranch
)

// actionsPage lists workflow runs and opens one with its jobs and logs.
type actionsPage struct {
	filter   kit.Filters
	list     scroller
	clicks   map[int64]*kit.Click
	runs     []gh.Run
	runsFor  string
	loading  bool
	polledAt time.Time

	slug      string
	run       *gh.Run
	runID     int64
	jobs      []gh.Job
	artifacts []gh.Artifact
	jobsAt    time.Time
	job       int64
	tabs      kit.Tabs
	jobClicks map[int64]*kit.Click
	stepClick map[int]*kit.Click
	artClick  map[int64]*kit.Plaque
	rerunF    kit.Plaque
	rerunA    kit.Plaque
	rerunJob  kit.Plaque
	cancel    kit.Plaque
	browse    kit.IconPlaque
	logs      logPane
}

func (p *actionsPage) ensure(a *App) {
	if p.runsFor == "" {
		p.load(a)
	}
}

func (p *actionsPage) scopeChanged(a *App) {
	p.runsFor = ""
	if a.page == pageActions {
		p.load(a)
	}
}

func (p *actionsPage) filterKey(a *App) string {
	return fmt.Sprint(a.scopeSlug(), p.filter.Selected)
}

func (p *actionsPage) load(a *App) {
	slug := a.scopeSlug()
	if !a.session.signedIn() || slug == "" {
		return
	}
	key := p.filterKey(a)
	p.runsFor = key
	p.loading = true
	f := gh.RunFilter{PerPage: 50}
	switch p.filter.Selected {
	case runsFailed:
		f.Status = "failure"
	case runsActive:
		f.Status = "in_progress"
	case runsBranch:
		if a.repo != nil {
			f.Branch = a.repo.status.Head
		}
	}
	a.task("runs", func(ctx context.Context) (func(), error) {
		runs, err := a.gh.Runs(ctx, slug, f)
		return func() {
			if p.runsFor != key {
				return
			}
			p.loading = false
			p.polledAt = time.Now()
			if err == nil {
				p.runs = runs
			}
		}, err
	})
}

// openRun opens one run, from anywhere.
func (p *actionsPage) openRun(a *App, slug string, id int64) {
	if a.scopeSlug() != slug {
		a.setScope(slug)
	}
	p.slug, p.runID = slug, id
	p.run, p.jobs, p.artifacts, p.job = nil, nil, nil, 0
	p.tabs.Selected = 0
	p.logs.close()
	a.goTo(pageActions)
	p.loadRun(a)
}

func (p *actionsPage) loadRun(a *App) {
	slug, id := p.slug, p.runID
	a.task("run", func(ctx context.Context) (func(), error) {
		run, err := a.gh.Run(ctx, slug, id)
		if err != nil {
			return nil, err
		}
		jobs, err := a.gh.Jobs(ctx, slug, id)
		if err != nil {
			return nil, err
		}
		arts, _ := a.gh.Artifacts(ctx, slug, id)
		return func() {
			if p.runID != id {
				return
			}
			p.run, p.jobs, p.artifacts, p.jobsAt = &run, jobs, arts, time.Now()
			// open the first failed job, or the first job
			if p.job == 0 && len(jobs) > 0 {
				p.job = jobs[0].ID
				for _, j := range jobs {
					if jobFailed(j) {
						p.job = j.ID
						break
					}
				}
			}
			for i, r := range p.runs {
				if r.ID == id {
					p.runs[i] = run
				}
			}
		}, nil
	})
}

func jobFailed(j gh.Job) bool {
	return j.Conclusion == "failure" || j.Conclusion == "timed_out"
}

func jobTone(status, conclusion string) (palette.Tone, string) {
	return runTone(gh.Run{Status: status, Conclusion: conclusion})
}

// poll keeps an active run, and the list, current while the window has
// focus. Conditional requests make an unchanged answer free.
func (p *actionsPage) poll(gtx C, a *App) {
	if !a.focused || a.shot {
		return
	}
	const every = 5 * time.Second
	if p.run != nil && p.run.Active() {
		if gtx.Now.Sub(p.jobsAt) >= every && !a.isBusy("run") {
			p.jobsAt = gtx.Now
			p.loadRun(a)
		}
		gtx.Execute(op.InvalidateCmd{At: p.jobsAt.Add(every)})
	}
	active := false
	for _, r := range p.runs {
		if r.Active() {
			active = true
		}
	}
	if active {
		if gtx.Now.Sub(p.polledAt) >= 3*every && !p.loading {
			p.load(a)
		}
		gtx.Execute(op.InvalidateCmd{At: p.polledAt.Add(3 * every)})
	}
}

func (p *actionsPage) layout(gtx C, a *App) D {
	th := a.th
	if a.scopeSlug() == "" {
		return layout.Center.Layout(gtx, func(gtx C) D {
			return emptyNote(gtx, th, "Open a repository with a GitHub remote, or choose one in Repositories, to see its workflow runs.")
		})
	}
	p.poll(gtx, a)
	p.filter.Labels = []string{"All", "Failed", "Running", "This branch"}
	if _, ok := p.filter.Changed(); ok {
		p.load(a)
	}
	if p.runsFor != p.filterKey(a) && !p.loading {
		p.load(a)
	}
	listW := min(max(gtx.Dp(360), gtx.Constraints.Max.X*32/100), gtx.Dp(480))
	return layout.Flex{}.Layout(gtx,
		rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(listW, gtx.Constraints.Max.Y))
			return layout.Inset{Left: 20, Right: 13, Top: 8}.Layout(gtx, func(gtx C) D {
				return col(gtx,
					rigid(func(gtx C) D { return a.ciPanel(gtx) }),
					vgap(8),
					rigid(func(gtx C) D { return p.filter.Layout(gtx, th) }),
					vgap(8),
					flexed(func(gtx C) D { return p.runList(gtx, a) }),
				)
			})
		}),
		rigid(func(gtx C) D {
			vline(gtx, 0, 0, gtx.Constraints.Max.Y, th.R.Vein)
			return D{Size: image.Pt(gtx.Dp(1), gtx.Constraints.Max.Y)}
		}),
		flexed(func(gtx C) D { return p.workspace(gtx, a) }),
	)
}

func (p *actionsPage) runList(gtx C, a *App) D {
	th := a.th
	if len(p.runs) == 0 {
		if p.loading {
			sk := kit.Skeleton{Active: true, Rows: 6}
			return sk.Layout(gtx, th)
		}
		return emptyNote(gtx, th, "No workflow runs.")
	}
	return p.list.layout(gtx, th, len(p.runs), func(gtx C, i int) D {
		r := p.runs[i]
		if p.clicks == nil {
			p.clicks = map[int64]*kit.Click{}
		}
		click, ok := p.clicks[r.ID]
		if !ok {
			click = &kit.Click{}
			p.clicks[r.ID] = click
		}
		if click.Clicked(gtx) {
			p.openRun(a, a.scopeSlug(), r.ID)
		}
		tone, word := runTone(r)
		return listRow(gtx, th, click, r.ID == p.runID, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(func(gtx C) D { return kit.Flake(gtx, th, tone, 1, 10) }),
				hgap(10),
				flexed(func(gtx C) D {
					return col(gtx,
						rigid(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, firstLine(r.DisplayTitle)) }),
						rigid(func(gtx C) D {
							return txt(gtx, th, th.T.Caption, th.R.Fg2, fmt.Sprintf("%s #%d · %s · %s", r.Name, r.RunNumber, r.HeadBranch, r.Event))
						}),
					)
				}),
				hgap(8),
				rigid(func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx,
						rigid(func(gtx C) D { return txt(gtx, th, th.T.Label, mineral(th, tone), word) }),
						rigid(func(gtx C) D {
							return txt(gtx, th, monoStyle(th, 10, 15), th.R.Fg3, duration(r.Duration(gtx.Now))+" · "+gh.Since(r.CreatedAt, gtx.Now))
						}),
					)
				}),
			)
		})
	})
}

func (p *actionsPage) workspace(gtx C, a *App) D {
	th := a.th
	if p.runID == 0 {
		return layout.Center.Layout(gtx, func(gtx C) D { return emptyNote(gtx, th, "Choose a workflow run.") })
	}
	r := p.run
	if r == nil {
		return a.layoutWaiting(gtx, "Reading the run")
	}
	p.tabs.Labels = []string{fmt.Sprintf("Jobs %s", pad2(len(p.jobs))), fmt.Sprintf("Artifacts %s", pad2(len(p.artifacts)))}
	return layout.Inset{Left: 28, Right: 18, Top: 13}.Layout(gtx, func(gtx C) D {
		return col(gtx,
			rigid(func(gtx C) D { return p.head(gtx, a, r) }),
			vgap(13),
			rigid(func(gtx C) D { return p.timeline(gtx, a, r) }),
			vgap(13),
			rigid(func(gtx C) D { return p.tabs.Layout(gtx, th) }),
			vgap(8),
			flexed(func(gtx C) D {
				if p.tabs.Selected == 1 {
					return p.artifactList(gtx, a)
				}
				return p.jobPane(gtx, a)
			}),
		)
	})
}

func (p *actionsPage) head(gtx C, a *App, r *gh.Run) D {
	th := a.th
	slug, id := p.slug, r.ID
	tone, word := runTone(*r)
	p.rerunF.Kind, p.rerunF.Label = kit.PlaqueGold, "Re-run failed jobs"
	p.rerunA.Kind, p.rerunA.Label = kit.PlaqueQuiet, "Re-run all"
	p.cancel.Kind, p.cancel.Label = kit.PlaqueQuiet, "Cancel"
	p.browse.Kind, p.browse.Small, p.browse.Icon, p.browse.Description = kit.PlaqueQuiet, true, icon(iOpen), "Open on GitHub"
	act := func(key, done string, fn func(ctx context.Context) error) {
		a.task(key, func(ctx context.Context) (func(), error) {
			if err := fn(ctx); err != nil {
				return nil, err
			}
			return func() {
				a.notify(done, "", nil)
				p.loadRun(a)
				p.load(a)
			}, nil
		})
	}
	if p.rerunF.Clicked(gtx) && r.Failed() {
		act("rerun", "Failed jobs queued again", func(ctx context.Context) error { return a.gh.RerunFailed(ctx, slug, id) })
	}
	if p.rerunA.Clicked(gtx) && !r.Active() {
		act("rerun", "Run queued again", func(ctx context.Context) error { return a.gh.Rerun(ctx, slug, id) })
	}
	if p.cancel.Clicked(gtx) && r.Active() {
		a.ask(fmt.Sprintf("Cancel run #%d?", r.RunNumber), "Jobs still running stop where they are. You can re-run the workflow afterwards.", "Cancel run", true, "", func() {
			act("cancel", "Cancellation requested", func(ctx context.Context) error { return a.gh.CancelRun(ctx, slug, id) })
		})
	}
	if p.browse.Clicked(gtx) {
		openURL(a, r.HTMLURL)
	}
	commit := ""
	if r.HeadCommit != nil {
		commit = firstLine(r.HeadCommit.Message)
	}
	return col(gtx,
		rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Start}.Layout(gtx,
				flexed(func(gtx C) D { return para(gtx, th, th.T.Section, th.R.Fg, 2, firstLine(r.DisplayTitle)) }),
				hgap(8),
				rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						rigid(func(gtx C) D {
							if !r.Active() {
								return D{}
							}
							return p.cancel.Layout(gtx, th)
						}),
						rigid(func(gtx C) D {
							if r.Active() {
								return D{}
							}
							return p.rerunA.Layout(gtx, th)
						}),
						rigid(func(gtx C) D {
							if !r.Failed() {
								return D{}
							}
							return layout.Inset{Left: 4}.Layout(gtx, func(gtx C) D { return p.rerunF.Layout(gtx, th) })
						}),
						rigid(func(gtx C) D { return p.browse.Layout(gtx, th) }),
					)
				}),
			)
		}),
		vgap(6),
		rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				rigid(claimW(th, tone, word)),
				hgap(13),
				flexed(func(gtx C) D {
					return txt(gtx, th, th.T.Detail, th.R.Fg2, fmt.Sprintf("%s · %s by %s · %s", r.Name, r.Event, r.Actor.Login, commit))
				}),
			)
		}),
		vgap(13),
		rigid(func(gtx C) D {
			return specStrip(gtx, th, []spec{
				{Label: "Run", Value: fmt.Sprintf("#%d", r.RunNumber)},
				{Label: "Attempt", Value: pad2(max(1, r.RunAttempt))},
				{Label: "Branch", Value: r.HeadBranch},
				{Label: "Commit", Value: short(r.HeadSHA)},
				{Label: "Took", Value: duration(r.Duration(gtx.Now))},
			})
		}),
	)
}

// timeline draws each job as a bar on the run's time axis, so parallel
// jobs, waits and the slow job are plain to see.
func (p *actionsPage) timeline(gtx C, a *App, r *gh.Run) D {
	th := a.th
	if len(p.jobs) == 0 {
		return D{}
	}
	start := r.StartedAt
	if start.IsZero() {
		start = r.CreatedAt
	}
	end := start
	for _, j := range p.jobs {
		if j.StartedAt != nil && j.StartedAt.Before(start) {
			start = *j.StartedAt
		}
		e := gtx.Now
		if j.CompletedAt != nil && !j.CompletedAt.IsZero() {
			e = *j.CompletedAt
		}
		if j.StartedAt == nil {
			continue
		}
		if e.After(end) {
			end = e
		}
	}
	span := end.Sub(start)
	if span <= 0 {
		span = time.Second
	}
	w := gtx.Constraints.Max.X
	nameW := min(gtx.Dp(220), w/3)
	barX := nameW + gtx.Dp(13)
	barW := w - barX - gtx.Dp(64)
	rowH := gtx.Dp(22)
	shown := p.jobs
	maxRows := 8
	if len(shown) > maxRows {
		shown = shown[:maxRows]
	}
	// axis ticks
	y := 0
	for t := 0; t <= 4; t++ {
		x := barX + barW*t/4
		vline(gtx, x, 0, rowH*len(shown), th.R.Line())
		label := duration(span * time.Duration(t) / 4)
		_, c := lift(gtx, func(gtx C) D { return txt(gtx, th, monoStyle(th, 9, 13), th.R.Fg3, label) })
		place(gtx, image.Pt(x+gtx.Dp(3), rowH*len(shown)+gtx.Dp(2)), c)
	}
	for _, j := range shown {
		j := j
		if p.jobClicks == nil {
			p.jobClicks = map[int64]*kit.Click{}
		}
		cl, ok := p.jobClicks[j.ID]
		if !ok {
			cl = &kit.Click{}
			p.jobClicks[j.ID] = cl
		}
		if cl.Clicked(gtx) {
			p.job = j.ID
			p.tabs.Selected = 0
		}
		st := opOffset(gtx, image.Pt(0, y))
		g := gtx
		g.Constraints = layout.Exact(image.Pt(w, rowH))
		cl.Layout(g, func(gtx C) D {
			r := image.Rect(0, 0, w, rowH)
			if j.ID == p.job {
				fillRect(gtx, r, th.R.Select())
			} else {
				hoverWash(gtx, th, r, cl)
			}
			tone, _ := jobTone(j.Status, j.Conclusion)
			gg := gtx
			gg.Constraints = layout.Exact(image.Pt(nameW, rowH))
			layout.Inset{Left: 6}.Layout(gg, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					rigid(func(gtx C) D { return kit.Flake(gtx, th, tone, 1, 8) }),
					hgap(6),
					flexed(func(gtx C) D { return txt(gtx, th, th.T.Label, th.R.Fg, j.Name) }),
				)
			})
			if j.StartedAt != nil && !j.StartedAt.IsZero() {
				e := gtx.Now
				if j.CompletedAt != nil && !j.CompletedAt.IsZero() {
					e = *j.CompletedAt
				}
				x0 := barX + int(float64(barW)*float64(j.StartedAt.Sub(start))/float64(span))
				x1 := barX + int(float64(barW)*float64(e.Sub(start))/float64(span))
				x1 = max(x1, x0+gtx.Dp(3))
				bar := image.Rect(x0, gtx.Dp(6), x1, rowH-gtx.Dp(6))
				ink := mineral(th, tone)
				if tone == palette.Idle || tone == palette.Paused {
					ink = th.R.Fg3
				}
				fillCut(gtx, th, bar, th.Cut.Token, ink)
				d := duration(e.Sub(*j.StartedAt))
				_, c := lift(gtx, func(gtx C) D { return txt(gtx, th, monoStyle(th, 10, 14), th.R.Fg2, d) })
				place(gtx, image.Pt(min(x1+gtx.Dp(6), w-gtx.Dp(58)), gtx.Dp(4)), c)
			} else {
				_, c := lift(gtx, func(gtx C) D { return txt(gtx, th, th.T.Caption, th.R.Fg3, "waiting") })
				place(gtx, image.Pt(barX, gtx.Dp(3)), c)
			}
			return D{Size: r.Size()}
		})
		st.Pop()
		y += rowH
	}
	h := y + gtx.Dp(16)
	if len(p.jobs) > maxRows {
		_, c := lift(gtx, func(gtx C) D {
			return txt(gtx, th, th.T.Caption, th.R.Fg3, fmt.Sprintf("and %d more jobs below", len(p.jobs)-maxRows))
		})
		place(gtx, image.Pt(0, h), c)
		h += gtx.Dp(18)
	}
	return D{Size: image.Pt(w, h)}
}

// jobPane is the open job: its steps on the left, its log on the right.
func (p *actionsPage) jobPane(gtx C, a *App) D {
	th := a.th
	var job *gh.Job
	for i := range p.jobs {
		if p.jobs[i].ID == p.job {
			job = &p.jobs[i]
		}
	}
	if job == nil {
		return emptyNote(gtx, th, "Choose a job.")
	}
	done := job.Status == "completed"
	if done {
		p.logs.ensure(a, p.slug, *job)
	}
	stepsW := min(gtx.Dp(280), gtx.Constraints.Max.X/3)
	p.rerunJob.Kind, p.rerunJob.Label, p.rerunJob.Small = kit.PlaqueQuiet, "Re-run job", true
	if p.rerunJob.Clicked(gtx) && done {
		slug, id := p.slug, job.ID
		a.task("rerun-job", func(ctx context.Context) (func(), error) {
			if err := a.gh.RerunJob(ctx, slug, id); err != nil {
				return nil, err
			}
			return func() { a.notify("Job queued again", "", nil); p.loadRun(a) }, nil
		})
	}
	return layout.Flex{}.Layout(gtx,
		rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(stepsW, gtx.Constraints.Max.Y))
			return col(gtx,
				flexed(func(gtx C) D { return p.stepList(gtx, a, job) }),
				rigid(func(gtx C) D {
					if !done {
						return D{}
					}
					return layout.Inset{Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D { return p.rerunJob.Layout(gtx, th) })
				}),
			)
		}),
		hgap(13),
		flexed(func(gtx C) D {
			if !done {
				return layout.Center.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
						rigid(func(gtx C) D { w := kit.Working{Active: true}; return w.Layout(gtx, th) }),
						vgap(13),
						rigid(func(gtx C) D {
							return txt(gtx, th, th.T.Detail, th.R.Fg2, "GitHub serves the log once the job finishes. Steps update as it runs.")
						}),
					)
				})
			}
			return p.logs.layout(gtx, a)
		}),
	)
}

func (p *actionsPage) stepList(gtx C, a *App, job *gh.Job) D {
	th := a.th
	steps := job.Steps
	return col(gtx, func() []layout.FlexChild {
		var out []layout.FlexChild
		for i, s := range steps {
			i, s := i, s
			out = append(out, rigid(func(gtx C) D {
				if p.stepClick == nil {
					p.stepClick = map[int]*kit.Click{}
				}
				cl, ok := p.stepClick[i]
				if !ok {
					cl = &kit.Click{}
					p.stepClick[i] = cl
				}
				if cl.Clicked(gtx) {
					p.logs.jumpToStep(i, steps)
				}
				tone, _ := jobTone(s.Status, s.Conclusion)
				took := ""
				if s.StartedAt != nil && s.CompletedAt != nil && !s.CompletedAt.IsZero() {
					took = duration(s.CompletedAt.Sub(*s.StartedAt))
				} else if s.StartedAt != nil && s.Status == "in_progress" {
					took = duration(gtx.Now.Sub(*s.StartedAt))
				}
				failed := s.Conclusion == "failure"
				return listRow(gtx, th, cl, failed, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						rigid(func(gtx C) D { return caps(gtx, th, th.T.MonoSm, th.R.Fg3, 0.8, pad2(s.Number)) }),
						hgap(8),
						rigid(func(gtx C) D { return kit.Flake(gtx, th, tone, 1, 8) }),
						hgap(8),
						flexed(func(gtx C) D {
							ink := th.R.Fg
							if s.Conclusion == "skipped" {
								ink = th.R.Fg3
							}
							return txt(gtx, th, th.T.Label, ink, s.Name)
						}),
						rigid(func(gtx C) D { return txt(gtx, th, monoStyle(th, 10, 14), th.R.Fg3, took) }),
					)
				})
			}))
		}
		return out
	}()...)
}

func (p *actionsPage) artifactList(gtx C, a *App) D {
	th := a.th
	if len(p.artifacts) == 0 {
		return emptyNote(gtx, th, "This run uploaded no artifacts.")
	}
	return col(gtx, func() []layout.FlexChild {
		var out []layout.FlexChild
		for _, art := range p.artifacts {
			art := art
			out = append(out, rigid(func(gtx C) D {
				if p.artClick == nil {
					p.artClick = map[int64]*kit.Plaque{}
				}
				pl, ok := p.artClick[art.ID]
				if !ok {
					pl = &kit.Plaque{}
					p.artClick[art.ID] = pl
				}
				pl.Kind, pl.Label, pl.Small = kit.PlaqueLine, "Download", true
				pl.Busy = a.isBusy(fmt.Sprint("artifact", art.ID))
				if pl.Clicked(gtx) && !art.Expired {
					downloadTo(a, fmt.Sprint("artifact", art.ID), art.Name+".zip", gh.ArtifactPath(p.slug, art.ID), "")
				}
				return layout.Inset{Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						rigid(func(gtx C) D { return glyph(gtx, iArchive, 16, th.R.Fg2) }),
						hgap(10),
						flexed(func(gtx C) D {
							return col(gtx,
								rigid(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, art.Name) }),
								rigid(func(gtx C) D {
									s := sizeText(art.Size) + " · expires " + art.ExpiresAt.Format("2 Jan 2006")
									if art.Expired {
										s = sizeText(art.Size) + " · expired"
									}
									return txt(gtx, th, th.T.Caption, th.R.Fg3, s)
								}),
							)
						}),
						rigid(func(gtx C) D {
							if art.Expired {
								return D{}
							}
							return pl.Layout(gtx, th)
						}),
					)
				})
			}))
		}
		return out
	}()...)
}

// downloadTo asks where to save a GitHub download, never over an existing
// file, and streams it there.
func downloadTo(a *App, key, name, path, accept string) {
	go func() {
		dest, err := desktop.PickSave(a.ctx, "Save "+name, name)
		if errors.Is(err, desktop.ErrNoPortal) {
			// no chooser: the downloads folder, under a name nothing has
			dest = uniquePath(filepath.Join(downloadsDir(), name))
		} else if err != nil || dest == "" {
			return // cancelled
		}
		a.post(func() {
			a.task(key, func(ctx context.Context) (func(), error) {
				tmp := dest + ".part"
				f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
				if err != nil {
					return nil, err
				}
				err = a.gh.Download(ctx, path, accept, f, nil)
				cerr := f.Close()
				if err == nil {
					err = cerr
				}
				if err == nil {
					// the portal already asked about replacing an existing file
					err = os.Rename(tmp, dest)
				}
				if err != nil {
					os.Remove(tmp)
					return nil, err
				}
				return func() { a.notify("Saved "+filepath.Base(dest), "", nil) }, nil
			})
		})
	}()
}

func downloadsDir() string {
	if out, err := os.ReadFile(filepath.Join(xdg.ConfigHome(), "user-dirs.dirs")); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			if v, ok := strings.CutPrefix(line, "XDG_DOWNLOAD_DIR="); ok {
				v = strings.Trim(v, `"`)
				home, _ := os.UserHomeDir()
				return strings.ReplaceAll(v, "$HOME", home)
			}
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Downloads")
}

// uniquePath adds " (2)", " (3)" before the extension until nothing is there.
func uniquePath(p string) string {
	if _, err := os.Stat(p); err != nil {
		return p
	}
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	for i := 2; ; i++ {
		c := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, err := os.Stat(c); err != nil {
			return c
		}
	}
}

// logPane shows one job's log from disk.
type logPane struct {
	jobID     int64
	log       *logview.Log
	err       string
	loading   bool
	collapsed map[int]bool // fold start lines that are closed
	visible   []int
	visFor    int
	list      scroller
	search    kit.Search
	typedAt   time.Time
	matches   []int
	matchSet  map[int]bool
	current   int
	prev      kit.IconPlaque
	next      kit.IconPlaque
	toError   kit.Plaque
	folds     map[int]*kit.Click
	pending   int // a line to bring into view, or -1
	steps     []int
	view      diffView // borrowed for its code metrics
}

func (l *logPane) close() {
	if l.log != nil {
		l.log.Close()
	}
	*l = logPane{search: l.search}
}

func logDir() string { return filepath.Join(xdg.CacheDir(), "logs") }

// ensure downloads the job's log once into the private cache, then
// indexes it.
func (l *logPane) ensure(a *App, slug string, job gh.Job) {
	if l.jobID == job.ID {
		return
	}
	l.close()
	l.jobID, l.loading, l.pending = job.ID, true, -1
	id := job.ID
	var starts []time.Time
	for _, s := range job.Steps {
		if s.StartedAt != nil {
			starts = append(starts, *s.StartedAt)
		} else {
			starts = append(starts, time.Time{})
		}
	}
	a.task("log", func(ctx context.Context) (func(), error) {
		dir := logDir()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		path := filepath.Join(dir, fmt.Sprintf("%s-%d.log", strings.ReplaceAll(slug, "/", "_"), id))
		if _, err := os.Stat(path); err != nil {
			tmp := path + ".part"
			f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
			if err != nil {
				return nil, err
			}
			err = a.gh.Download(ctx, gh.JobLogPath(slug, id), "", f, nil)
			f.Close()
			if err != nil {
				os.Remove(tmp)
				return func() {
					if l.jobID == id {
						l.loading, l.err = false, "The log could not be read: "+err.Error()
					}
				}, nil
			}
			if err := os.Rename(tmp, path); err != nil {
				return nil, err
			}
		} else {
			now := time.Now()
			os.Chtimes(path, now, now)
		}
		lg, err := logview.Open(ctx, path)
		if err != nil {
			return nil, err
		}
		steps := lg.StepLines(starts)
		return func() {
			if l.jobID != id {
				lg.Close()
				return
			}
			l.log, l.loading, l.steps = lg, false, steps
			l.collapsed = map[int]bool{}
			for _, f := range lg.Folds() {
				if !f.HasError {
					l.collapsed[f.Start] = true
				}
			}
			l.visFor = -1
			if errs := lg.Errors(); len(errs) > 0 {
				l.pending = errs[0]
			}
		}, nil
	})
}

// rebuild lists the lines shown, leaving out the insides of closed folds.
func (l *logPane) rebuild() {
	n := l.log.Len()
	l.visible = l.visible[:0]
	folds := l.log.Folds()
	fi := 0
	for i := 0; i < n; i++ {
		l.visible = append(l.visible, i)
		for fi < len(folds) && folds[fi].Start < i {
			fi++
		}
		if fi < len(folds) && folds[fi].Start == i && l.collapsed[i] && folds[fi].End > i {
			i = folds[fi].End
		}
	}
	l.visFor = len(l.collapsed)
}

// reveal opens folds around line and scrolls it into view.
func (l *logPane) reveal(line int) {
	for _, f := range l.log.Folds() {
		if f.Start < line && line <= f.End && l.collapsed[f.Start] {
			delete(l.collapsed, f.Start)
			l.visFor = -1
		}
	}
	l.pending = line
}

func (l *logPane) jumpToStep(i int, steps []gh.Step) {
	if l.log == nil || i >= len(l.steps) || l.steps[i] < 0 {
		return
	}
	l.reveal(l.steps[i])
}

func (l *logPane) layout(gtx C, a *App) D {
	th := a.th
	if l.err != "" {
		return emptyNote(gtx, th, l.err)
	}
	if l.log == nil {
		return a.layoutWaiting(gtx, "Reading the log")
	}
	if l.visFor != len(l.collapsed) || l.visible == nil {
		l.rebuild()
	}
	if debounced(gtx, &l.search.Editor, &l.typedAt) {
		q := l.search.Text()
		lg := l.log
		a.task("log-search", func(ctx context.Context) (func(), error) {
			m, err := lg.Search(ctx, q, 5000)
			return func() {
				l.matches, l.current = m, 0
				l.matchSet = map[int]bool{}
				for _, i := range m {
					l.matchSet[i] = true
				}
				if len(m) > 0 {
					l.reveal(m[0])
				}
			}, err
		})
	}
	l.search.Placeholder = "Search the log"
	l.prev.Kind, l.prev.Small, l.prev.Icon, l.prev.Description = kit.PlaqueQuiet, true, icon(iUp), "Previous match"
	l.next.Kind, l.next.Small, l.next.Icon, l.next.Description = kit.PlaqueQuiet, true, icon(iDown), "Next match"
	if len(l.matches) > 0 {
		if l.prev.Clicked(gtx) {
			l.current = (l.current - 1 + len(l.matches)) % len(l.matches)
			l.reveal(l.matches[l.current])
		}
		if l.next.Clicked(gtx) {
			l.current = (l.current + 1) % len(l.matches)
			l.reveal(l.matches[l.current])
		}
	}
	errs := l.log.Errors()
	l.toError.Kind, l.toError.Small = kit.PlaqueLine, true
	l.toError.Label = fmt.Sprintf("First error · %d", len(errs))
	if l.toError.Clicked(gtx) && len(errs) > 0 {
		l.reveal(errs[0])
	}
	if l.pending >= 0 && l.visFor == len(l.collapsed) {
		for vi, li := range l.visible {
			if li >= l.pending {
				l.list.ScrollTo(max(0, vi-3))
				break
			}
		}
		l.pending = -1
	}
	return col(gtx,
		rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				flexed(func(gtx C) D { return l.search.Layout(gtx, th) }),
				hgap(8),
				rigid(func(gtx C) D {
					if len(l.matches) == 0 {
						if strings.TrimSpace(l.search.Text()) != "" && l.typedAt.IsZero() {
							return txt(gtx, th, th.T.Caption, th.R.Fg3, "No match")
						}
						return D{}
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						rigid(func(gtx C) D {
							return caps(gtx, th, th.T.MonoSm, th.R.Fg2, 0.8, fmt.Sprintf("%d / %d", l.current+1, len(l.matches)))
						}),
						rigid(func(gtx C) D { return l.prev.Layout(gtx, th) }),
						rigid(func(gtx C) D { return l.next.Layout(gtx, th) }),
					)
				}),
				hgap(8),
				rigid(func(gtx C) D {
					if len(errs) == 0 {
						return D{}
					}
					return l.toError.Layout(gtx, th)
				}),
			)
		}),
		vgap(8),
		flexed(func(gtx C) D { return l.lines(gtx, a) }),
		rigid(func(gtx C) D {
			return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
				return caps(gtx, th, th.T.MonoSm, th.R.Fg3, 0.8, fmt.Sprintf("%s lines · %d groups", thousands(l.log.Len()), len(l.log.Folds())))
			})
		}),
	)
}

func (l *logPane) lines(gtx C, a *App) D {
	th := a.th
	lg := l.log
	met := l.view.metrics(gtx, a)
	numW := met.advance*len(fmt.Sprint(lg.Len()))/100 + gtx.Dp(21)
	rowH := gtx.Dp(19)
	foldAt := map[int]logview.Fold{}
	for _, f := range lg.Folds() {
		foldAt[f.Start] = f
	}
	w0 := gtx.Constraints.Max.X
	r := image.Rect(0, 0, w0, gtx.Constraints.Max.Y)
	fillCut(gtx, th, r, th.Cut.Small, th.R.Field)
	return l.list.layout(gtx, th, len(l.visible), func(gtx C, vi int) D {
		i := l.visible[vi]
		w := gtx.Constraints.Max.X
		kind := lg.Kind(i)
		text := lg.Line(i)
		ink := th.R.Fg
		row := image.Rect(0, 0, w, rowH)
		switch kind {
		case logview.Error:
			fillRect(gtx, row, palette.WithAlpha(th.R.Jasper, 0.16))
			fillRect(gtx, image.Rect(0, 0, gtx.Dp(3), rowH), th.R.Jasper)
			ink = th.R.Jasper
			text = "Error: " + text
		case logview.Warning:
			fillRect(gtx, row, palette.WithAlpha(th.R.Amber, 0.12))
			ink = th.R.Amber
			text = "Warning: " + text
		case logview.Notice:
			ink = th.R.Lapis
		case logview.Command:
			ink = th.R.Lapis
		case logview.Debug:
			ink = th.R.Fg3
		case logview.EndGroup:
			text = ""
		}
		if l.matchSet[i] {
			fillRect(gtx, row, palette.WithAlpha(th.R.Sel, 0.22))
			if len(l.matches) > 0 && l.matches[l.current] == i {
				fillRect(gtx, image.Rect(0, 0, gtx.Dp(3), rowH), th.R.Sel)
			}
		}
		n := fmt.Sprint(i + 1)
		d, c := lift(gtx, func(gtx C) D { return txt(gtx, th, codeStyle(th), th.R.Fg3, n) })
		place(gtx, image.Pt(numW-gtx.Dp(10)-d.Size.X, (rowH-d.Size.Y)/2), c)
		x := numW + gtx.Dp(6)
		if kind == logview.Group {
			f := foldAt[i]
			if l.folds == nil {
				l.folds = map[int]*kit.Click{}
			}
			cl, ok := l.folds[i]
			if !ok {
				cl = &kit.Click{}
				l.folds[i] = cl
			}
			if cl.Clicked(gtx) {
				if l.collapsed[i] {
					delete(l.collapsed, i)
				} else {
					l.collapsed[i] = true
				}
				l.visFor = -1
			}
			g := gtx
			g.Constraints = layout.Exact(image.Pt(w, rowH))
			cl.Layout(g, func(gtx C) D {
				hoverWash(gtx, th, row, cl)
				gl := iExpandMore
				if l.collapsed[i] {
					gl = iChevron
				}
				st := opOffset(gtx, image.Pt(x, (rowH-gtx.Dp(14))/2))
				glyph(gtx, gl, 14, th.R.Fg2)
				st.Pop()
				gink := th.R.Fg
				if f.HasError {
					gink = th.R.Jasper
				}
				st = opOffset(gtx, image.Pt(x+gtx.Dp(18), 0))
				gg := gtx
				gg.Constraints.Max.X = w - x - gtx.Dp(18)
				_, c := lift(gg, func(gtx C) D { return txt(gtx, th, semibold(codeStyle(th)), gink, text) })
				place(gtx, image.Pt(0, (rowH-gtx.Sp(codeStyle(th).Line))/2), c)
				st.Pop()
				if l.collapsed[i] && f.End > f.Start {
					s := fmt.Sprintf("%d lines", f.End-f.Start)
					dd, cc := lift(gtx, func(gtx C) D { return txt(gtx, th, monoStyle(th, 10, 14), th.R.Fg3, s) })
					place(gtx, image.Pt(w-dd.Size.X-gtx.Dp(13), (rowH-dd.Size.Y)/2), cc)
				}
				return D{Size: row.Size()}
			})
			return D{Size: row.Size()}
		}
		if text != "" {
			cs := clipRect(gtx, image.Rect(x, 0, w, rowH))
			l.view.code(gtx, a, x, rowH, met, text, nil, ink)
			cs.Pop()
		}
		return D{Size: row.Size()}
	})
}
