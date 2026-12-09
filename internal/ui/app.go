// Package ui is Tendril's Gio interface, drawn in Lithic. All interface state
// lives on the window goroutine; background work runs in tasks whose
// results are applied there, so a slow request or a large repository never
// stalls a frame.
package ui

import (
	"context"
	"errors"
	"github.com/aethctl/tendril/internal/logview"
	"image"
	"image/color"
	"log"
	"os"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/aethctl/tendril/internal/appearance"
	"github.com/aethctl/tendril/internal/auth"
	"github.com/aethctl/tendril/internal/config"
	"github.com/aethctl/tendril/internal/desktop"
	"github.com/aethctl/tendril/internal/gh"
	"github.com/aethctl/tendril/internal/store"
	"github.com/aethctl/tendril/internal/xdg"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
)

// Options start the application.
type Options struct {
	Version  string
	Monitor  bool   // open the compact development monitor
	Page     string // open on this page
	RepoPath string // open this local repository
	Open     string // open a GitHub item: owner/repo#12, owner/repo/actions/runs/ID or its URL
}

// App is the whole interface.
type App struct {
	opts        Options
	win         *app.Window
	ctx         context.Context
	cancel      context.CancelFunc
	th          *theme.Theme
	look        appearance.Result
	sys         appearance.System
	settings    config.Settings
	settingsErr error

	store    *store.Store
	tokens   *auth.Tokens
	gh       *gh.Client
	notifier *desktop.Notifier
	images   *imageCache

	mu        sync.Mutex
	queue     []func()
	tasks     map[string]context.CancelFunc
	busy      map[string]bool
	focused   bool
	decorated bool
	shot      bool // rendering headless: snap motion, never notify

	ops  op.Ops
	page pageID

	session session
	nav     sidebar
	placard kit.Placard
	undo    map[int]func()
	notices map[int]string
	confirm confirmation
	repo    *repoState // the open local repository, or nil
	remote  string     // owner/name GitHub pages are about

	home     homePage
	repos    reposPage
	changes  changesPage
	history  historyPage
	branches branchesPage
	pulls    pullsPage
	actions  actionsPage
	issues   issuesPage
	releases releasesPage
	editor   editorPage
	terminal terminalPage
	ci       ciWatch
	rpc      presenceState
	prefs    settingsPage
	plugins  pluginState
	signin   signinPage
	monitor  monitorPage

	winClose  kit.IconPlaque
	winMax    kit.IconPlaque
	winMin    kit.IconPlaque
	maximized bool
	lastPoll  time.Time
}

// New builds the application and its services.
func New(opts Options) (*App, error) {
	a := &App{opts: opts, tasks: map[string]context.CancelFunc{}, busy: map[string]bool{}, undo: map[int]func(){}, notices: map[int]string{}}
	a.ctx, a.cancel = context.WithCancel(context.Background())
	a.settings, a.settingsErr = config.Load(config.Path())
	a.plugins.reload()
	if _, err := xdg.Ensure(xdg.CacheDir()); err != nil {
		return nil, err
	}
	st, err := store.Open(xdg.StateDir() + "/tendril.db")
	if err != nil {
		log.Printf("state database unavailable, using memory: %v", err)
		st, err = store.Open("")
		if err != nil {
			return nil, err
		}
	}
	a.store = st
	a.tokens = &auth.Tokens{}
	go logview.Prune(logDir(), 72*time.Hour) // job logs unused for three days
	a.tokens.Use(a.settings.Account)
	a.gh = gh.New(a.tokens, st, "Tendril/"+opts.Version)
	a.images = newImageCache(a)
	a.sys = desktop.ReadSystem()
	a.applyAppearance()
	a.page = pageHome
	if p, ok := pageByName(opts.Page); ok {
		a.page = p
	}
	return a, nil
}

// applyAppearance rebuilds the theme from the settings and the desktop. The
// shaper is kept, since building one loads every face again.
func (a *App) applyAppearance() {
	a.look = appearance.Resolve(a.settings.Appearance, a.sys)
	var opts []theme.Option
	if a.th != nil {
		opts = append(opts, theme.WithShaper(a.th.Shaper))
	}
	th := theme.New(a.look.Roles, opts...)
	applyDesign(th, a.look.Design)
	scaleMotion(th, a.look.Motion)
	a.th = th
	anim.SetReduce(a.look.Reduce || a.shot)
	if a.win != nil {
		a.win.Invalidate()
	}
}

// scaleMotion shortens the theme's durations for the subtle motion setting.
func scaleMotion(th *theme.Theme, f float32) {
	if f <= 0 || f >= 1 {
		return
	}
	m := &th.Motion
	for _, d := range []*time.Duration{&m.Press, &m.HoverIn, &m.HoverOut, &m.FocusIn, &m.FocusOut, &m.Select, &m.Field,
		&m.Notch, &m.Unfold, &m.Navigate, &m.MenuIn, &m.MenuOut, &m.DialogIn, &m.DialogOut, &m.Quick, &m.Move, &m.HubUnfold} {
		*d = time.Duration(float32(*d) * f)
	}
}

// saveSettings writes the settings and applies them at once.
func (a *App) saveSettings() {
	if err := config.Save(config.Path(), a.settings); err != nil {
		a.fail(err)
	}
	a.settings.Normalize()
	a.applyAppearance()
}

// post queues fn to run on the window goroutine before the next frame.
func (a *App) post(fn func()) {
	a.mu.Lock()
	a.queue = append(a.queue, fn)
	a.mu.Unlock()
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *App) drain() {
	a.mu.Lock()
	q := a.queue
	a.queue = nil
	a.mu.Unlock()
	for _, fn := range q {
		fn()
	}
}

// task runs fn in the background under key. A newer task with the same key
// cancels the older one, so a fast click through a list never applies a
// stale answer. The function fn returns is applied on the window goroutine.
func (a *App) task(key string, fn func(ctx context.Context) (func(), error)) {
	a.mu.Lock()
	if cancel, ok := a.tasks[key]; ok {
		cancel()
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.tasks[key] = cancel
	a.busy[key] = true
	a.mu.Unlock()
	go func() {
		apply, err := fn(ctx)
		a.post(func() {
			a.mu.Lock()
			current := ctx.Err() == nil
			if current {
				delete(a.tasks, key)
				delete(a.busy, key)
			}
			a.mu.Unlock()
			cancel()
			if !current {
				return
			}
			if err != nil {
				a.handleErr(err)
				return
			}
			if apply != nil {
				apply()
			}
		})
	}()
}

// cancelTask stops a running task.
func (a *App) cancelTask(key string) {
	a.mu.Lock()
	if cancel, ok := a.tasks[key]; ok {
		cancel()
		delete(a.tasks, key)
		delete(a.busy, key)
	}
	a.mu.Unlock()
}

// isBusy reports whether a task with key runs.
func (a *App) isBusy(key string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.busy[key]
}

// idle reports whether no task runs, for the headless renderer.
func (a *App) idle() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.busy) == 0 && len(a.queue) == 0
}

func (a *App) handleErr(err error) {
	switch {
	case errors.Is(err, context.Canceled):
		return
	case errors.Is(err, gh.ErrUnauthorized), errors.Is(err, auth.ErrSignedOut):
		a.session.expired = true
		a.fail(err)
	default:
		a.fail(err)
	}
}

// fail raises a placard with what went wrong.
func (a *App) fail(err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	a.notify(sentence(err.Error()), "", nil)
}

// notify raises a placard; with undo it offers that action.
func (a *App) notify(text, action string, undo func()) {
	id := a.placard.Push(time.Now(), text, action)
	if undo != nil {
		a.undo[id] = undo
	}
	a.notices[id] = text
	if a.win != nil {
		a.win.Invalidate()
	}
}

// Run opens the window and serves it until it closes.
func (a *App) Run() error {
	defer a.store.Close()
	defer a.terminal.close()
	defer a.rpc.close()
	defer a.cancel()
	app.ID = "dev.tendril.Tendril"
	a.win = new(app.Window)
	title := "Tendril"
	size := [2]unit.Dp{1320, 860}
	min := [2]unit.Dp{1100, 700}
	if a.opts.Monitor {
		title, size, min = "Tendril monitor", [2]unit.Dp{420, 640}, [2]unit.Dp{360, 420}
	}
	a.win.Option(app.Title(title), app.Size(size[0], size[1]), app.MinSize(min[0], min[1]), app.Decorated(false))
	a.notifier = desktop.NewNotifier(a.ctx)
	a.start()
	go desktop.WatchSystem(a.ctx, func(sys appearance.System) {
		a.post(func() { a.sys = sys; a.applyAppearance() })
	})
	go a.watchPalette()
	go a.ticker()
	for {
		switch e := a.win.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.ConfigEvent:
			a.decorated = e.Config.Decorated
			a.maximized = e.Config.Mode == app.Maximized
			if e.Config.Focused != a.focused {
				a.focused = e.Config.Focused
				kit.SetFocused(a.focused)
				if a.focused {
					a.onFocus()
				}
			}
		case app.FrameEvent:
			gtx := app.NewContext(&a.ops, e)
			a.frame(gtx)
			e.Frame(gtx.Ops)
		}
	}
}

// start loads what every page needs: the session, then the open repository.
func (a *App) start() {
	a.loadSession()
	a.openInitialRepo()
}

// scale applies the interface scale to the frame's metric.
func (a *App) scale(gtx layout.Context) layout.Context {
	s := a.look.Scale
	if s != 0 && s != 1 {
		gtx.Metric.PxPerDp *= s
		gtx.Metric.PxPerSp *= s
	}
	return gtx
}

func (a *App) frame(gtx layout.Context) {
	a.drain()
	gtx = a.scale(gtx)
	paint.Fill(gtx.Ops, a.th.Planes().Side)
	if a.page != pageEditor && a.page != pageTerminal {
		a.keys(gtx)
	}
	if a.opts.Monitor {
		a.monitor.layout(gtx, a)
	} else {
		a.layoutFrame(gtx)
	}
	a.layoutOverlays(gtx)
	a.pollCI(gtx)
	a.updatePresence(gtx)
}

// keys handles the window-wide shortcuts: Ctrl+1..9 move between pages,
// Ctrl+R refreshes, F5 too.
func (a *App) keys(gtx layout.Context) {
	area := op.Offset(image.Point{}).Push(gtx.Ops)
	event.Op(gtx.Ops, a)
	area.Pop()
	filters := []event.Filter{key.Filter{Name: "R", Required: key.ModShortcut}, key.Filter{Name: key.NameF5}}
	for i := 0; i <= 9; i++ {
		filters = append(filters, key.Filter{Name: key.Name(rune('0' + i)), Required: key.ModShortcut})
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		k, ok := ev.(key.Event)
		if !ok || k.State != key.Press {
			continue
		}
		switch {
		case k.Name == "R" || k.Name == key.NameF5:
			a.refresh(true)
		case len(k.Name) == 1 && k.Name[0] >= '0' && k.Name[0] <= '9':
			a.goTo(pageID(k.Name[0] - '0'))
		}
	}
}

// onFocus refreshes what may have changed while the user was elsewhere.
func (a *App) onFocus() {
	if a.repo != nil {
		a.repo.refreshStatus(a)
	}
	if time.Since(a.lastPoll) > time.Minute {
		a.refresh(false)
	}
}

// ticker polls GitHub at the configured interval: only while the window is
// focused, or in the background when the user asked for notifications
// while hidden. Nothing is polled otherwise.
func (a *App) ticker() {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-t.C:
			a.post(func() {
				every := time.Duration(a.settings.RefreshMins) * time.Minute
				active := a.anyActiveRun()
				if active && a.focused {
					every = 30 * time.Second // follow a running build closely while it is watched
				}
				if !a.focused && !(a.settings.Notify && a.settings.NotifyHidden) {
					return
				}
				if time.Since(a.lastPoll) >= every {
					a.refresh(false)
				}
				if a.focused && a.repo != nil && (a.page == pageChanges || a.page == pageHome) {
					a.repo.refreshStatus(a)
				}
			})
		}
	}
}

// refresh reloads the visible page's remote data and the dashboard.
func (a *App) refresh(user bool) {
	a.lastPoll = time.Now()
	if !a.session.signedIn() {
		a.loadSession()
		return
	}
	a.home.load(a)
	switch a.page {
	case pageRepos:
		a.repos.load(a, user)
	case pagePulls:
		a.pulls.load(a)
	case pageActions:
		a.actions.load(a)
	case pageIssues:
		a.issues.load(a)
	case pageReleases:
		a.releases.load(a)
	}
	if a.repo != nil {
		a.repo.refreshStatus(a)
	}
}

// watchPalette follows the Matugen or imported palette file and Ryoku's
// files, so a new wallpaper recolours Tendril without a restart.
func (a *App) watchPalette() {
	watchFiles(a.ctx, paletteDirs(), func() {
		a.post(func() { a.applyAppearance() })
	})
}

// Shot renders the interface headless to a PNG at the given size, after
// background work settles, for documentation and visual checks.
func (a *App) Shot(path string, width, height int, scale float32, wait time.Duration) error {
	a.shot = true
	anim.SetReduce(true)
	defer a.cancel()
	a.start()
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		a.drain()
		if a.idle() {
			time.Sleep(150 * time.Millisecond)
			a.drain()
			if a.idle() {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return renderPNG(path, width, height, scale, func(gtx layout.Context) {
		a.focused = true
		a.frame(gtx)
	}, func() bool { return a.idle() }, a.drain)
}

func sentence(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] -= 'a' - 'A'
	}
	out := string(r)
	if last := r[len(r)-1]; last != '.' && last != '?' {
		out += "."
	}
	return out
}

// windowControls draws minimise, maximise and close when the compositor
// leaves decorations to Tendril.
func (a *App) windowControls(gtx layout.Context) layout.Dimensions {
	if a.decorated || a.shot {
		return layout.Dimensions{}
	}
	for _, p := range []*kit.IconPlaque{&a.winMin, &a.winMax, &a.winClose} {
		p.Kind = kit.PlaqueQuiet
		p.Small = true
	}
	a.winMin.Icon, a.winMin.Description = icon(iMinimize), "Minimise"
	a.winMax.Icon, a.winMax.Description = icon(iMaximize), "Maximise"
	a.winClose.Icon, a.winClose.Description = icon(iClose), "Close"
	if a.winClose.Clicked(gtx) {
		editorOpen, terminalOpen := false, false
		if s := a.editor.session; s != nil {
			select {
			case <-s.done:
			default:
				editorOpen = true
			}
		}
		if s := a.terminal.session; s != nil {
			select {
			case <-s.done:
			default:
				terminalOpen = true
			}
		}
		if editorOpen || terminalOpen {
			a.ask("Close Tendril?", "An editor or shell session is still open. Save your work and stop active jobs before closing.", "Close anyway", true, "", func() { a.win.Perform(system.ActionClose) })
		} else {
			a.win.Perform(system.ActionClose)
		}
	}
	if a.winMin.Clicked(gtx) {
		a.win.Perform(system.ActionMinimize)
	}
	if a.winMax.Clicked(gtx) {
		if a.maximized {
			a.win.Perform(system.ActionUnmaximize)
		} else {
			a.win.Perform(system.ActionMaximize)
		}
	}
	return layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return a.winMin.Layout(gtx, a.th) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return a.winMax.Layout(gtx, a.th) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return a.winClose.Layout(gtx, a.th) }),
	)
}

// moveArea makes a region drag the window when Tendril draws its own frame.
func (a *App) moveArea(gtx layout.Context, size image.Point) {
	if a.decorated {
		return
	}
	defer clipRect(gtx, image.Rectangle{Max: size}).Pop()
	system.ActionInputOp(system.ActionMove).Add(gtx.Ops)
}

var _ = color.NRGBA{}
var _ = os.Getenv
