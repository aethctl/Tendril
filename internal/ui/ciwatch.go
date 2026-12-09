package ui

import (
	"context"
	"fmt"
	"time"

	"gioui.org/op"
	"github.com/aethctl/tendril/internal/gh"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
)

type ciWatch struct {
	slug, sha, branch string
	started, next     time.Time
	runs              []gh.Run
	active            bool
	error             string
	open, stop        kit.Plaque
}

func (a *App) startCI(slug, sha, branch string) {
	if a.settings.CIWatch != nil && !*a.settings.CIWatch {
		return
	}
	a.cancelTask("ci-watch")
	a.ci = ciWatch{slug: slug, sha: sha, branch: branch, started: time.Now(), active: true}
	a.notify("Watching checks for "+short(sha), "View", func() { a.setScope(slug); a.goTo(pageActions) })
}
func (a *App) pollCI(gtx C) {
	w := &a.ci
	if !w.active || a.shot {
		return
	}
	if time.Since(w.started) > 45*time.Minute {
		w.active = false
		w.error = "Watch expired"
		return
	}
	if !a.session.signedIn() {
		w.next = gtx.Now.Add(15 * time.Second)
		gtx.Execute(op.InvalidateCmd{At: w.next})
		return
	}
	if !gtx.Now.Before(w.next) && !a.isBusy("ci-watch") {
		w.next = gtx.Now.Add(12 * time.Second)
		slug, sha, branch, started := w.slug, w.sha, w.branch, w.started
		a.task("ci-watch", func(ctx context.Context) (func(), error) {
			runs, err := a.gh.Runs(ctx, slug, gh.RunFilter{HeadSHA: sha, Branch: branch, PerPage: 100})
			return func() {
				w := &a.ci
				if w.started != started || !w.active {
					return
				}
				if err != nil {
					w.error = "Waiting to reconnect"
					w.next = time.Now().Add(30 * time.Second)
					return
				}
				w.error = ""
				known := map[int64]gh.Run{}
				for _, r := range w.runs {
					known[r.ID] = r
				}
				w.runs = nil
				for _, r := range runs {
					if r.HeadSHA != sha || r.HeadBranch != branch || r.Event != "push" || r.CreatedAt.Before(started.Add(-2*time.Minute)) {
						continue
					}
					w.runs = append(w.runs, r)
					old, ok := known[r.ID]
					if !r.Active() && (!ok || old.Active() || old.RunAttempt != r.RunAttempt) {
						msg := r.Name + ": " + r.Conclusion
						a.notify(msg, "", nil)
						if a.settings.Notify && a.notifier != nil {
							a.notifier.Notify("Tendril CI", slug+" · "+msg, r.Failed(), nil)
						}
					}
				}
				if len(w.runs) == 0 && time.Since(started) > 5*time.Minute {
					w.active = false
					w.error = "No push workflows appeared"
				}
				// Keep watching for delayed workflows until the bounded watch expires.
			}, nil
		})
	}
	gtx.Execute(op.InvalidateCmd{At: maxTime(w.next, gtx.Now.Add(time.Second))})
}
func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (a *App) ciPanel(gtx C) D {
	w := &a.ci
	if w.sha == "" {
		return D{}
	}
	th := a.th
	msg := "Waiting for workflows"
	done := 0
	failed := 0
	for _, r := range w.runs {
		if !r.Active() {
			done++
		}
		if r.Failed() {
			failed++
		}
	}
	if len(w.runs) > 0 {
		msg = fmt.Sprintf("%d/%d finished · %d failed", done, len(w.runs), failed)
	}
	if w.error != "" {
		msg = w.error
	}
	if !w.active && w.error == "" {
		msg = "Watch stopped"
	}
	w.open.Kind, w.open.Small, w.open.Label = kit.PlaqueQuiet, true, "Open latest"
	w.stop.Kind, w.stop.Small, w.stop.Label = kit.PlaqueQuiet, true, "Stop"
	if w.open.Clicked(gtx) && len(w.runs) > 0 {
		a.actions.openRun(a, w.slug, w.runs[0].ID)
	}
	if w.stop.Clicked(gtx) {
		w.active = false
		a.cancelTask("ci-watch")
	}
	return col(gtx, rigid(func(g C) D { return txt(g, th, th.T.Label, th.R.Fg, "CI watch · "+short(w.sha)) }), vgap(4), rigid(func(g C) D { return txt(g, th, th.T.Detail, th.R.Fg2, msg) }), rigid(func(g C) D {
		return row(g, rigid(func(g C) D {
			if len(w.runs) == 0 {
				return D{}
			}
			return w.open.Layout(g, th)
		}), rigid(func(g C) D {
			if !w.active {
				return D{}
			}
			return w.stop.Layout(g, th)
		}))
	}))
}
