package ui

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/aethctl/tendril/internal/auth"
	"github.com/aethctl/tendril/internal/gh"
)

// session is who Tendril is signed in as.
type session struct {
	checked  bool
	noCLI    bool
	accounts []auth.Account
	login    string
	viewer   gh.User
	err      error
	expired  bool
}

func (s *session) signedIn() bool { return s.checked && s.login != "" && !s.expired && s.err == nil }

// account returns the account in use.
func (s *session) account() (auth.Account, bool) {
	for _, acc := range s.accounts {
		if acc.Login == s.login {
			return acc, true
		}
	}
	return auth.Account{}, false
}

// loadSession asks gh which accounts exist, picks the preferred one and
// proves its token by reading the viewer.
func (a *App) loadSession() {
	want := a.settings.Account
	a.task("session", func(ctx context.Context) (func(), error) {
		accounts, err := auth.Accounts(ctx)
		if errors.Is(err, auth.ErrNoCLI) {
			return func() { a.session = session{checked: true, noCLI: true} }, nil
		}
		if err != nil {
			return func() { a.session = session{checked: true, err: err} }, nil
		}
		login := ""
		for _, acc := range accounts {
			if acc.Login == want && acc.OK() {
				login = acc.Login
			}
		}
		if login == "" {
			for _, acc := range accounts {
				if acc.OK() {
					login = acc.Login
					break
				}
			}
		}
		s := session{checked: true, accounts: accounts, login: login}
		if login == "" {
			return func() { a.session = s }, nil
		}
		a.tokens.Use(login)
		a.gh.SetAccount(login)
		viewer, err := a.gh.Viewer(ctx)
		if err != nil {
			var off *gh.OfflineError
			if errors.As(err, &off) {
				// offline: keep the account, work from cache and local git
				s.viewer = gh.User{Login: login}
				return func() { a.session = s; a.afterSignIn() }, nil
			}
			s.err = err
			s.expired = errors.Is(err, gh.ErrUnauthorized)
			return func() { a.session = s }, nil
		}
		s.viewer = viewer
		return func() {
			a.session = s
			a.afterSignIn()
		}, nil
	})
}

// afterSignIn loads the data every page starts from.
func (a *App) afterSignIn() {
	a.lastPoll = timeNow()
	a.home.load(a)
	a.repos.load(a, false)
	if a.opts.Open != "" {
		a.openItem(a.opts.Open)
		a.opts.Open = ""
		if p, ok := pageByName(a.opts.Page); ok {
			a.goTo(p)
		}
	}
}

var (
	itemNumber = regexp.MustCompile(`^(?:https://github\.com/)?([\w.-]+/[\w.-]+)(?:#|/pull/|/issues/)(\d+)$`)
	itemRun    = regexp.MustCompile(`^(?:https://github\.com/)?([\w.-]+/[\w.-]+)/actions/runs/(\d+)`)
)

// openItem opens a pull request, issue or workflow run named by reference
// or URL. A bare number reference opens as a pull request; GitHub's issue
// URLs open as issues.
func (a *App) openItem(ref string) {
	ref = strings.TrimSpace(ref)
	if slug := strings.TrimPrefix(strings.TrimSuffix(ref, "/"), "https://github.com/"); slugPattern.MatchString(slug) {
		a.repos.openSlug(a, slug)
		return
	}
	if m := itemRun.FindStringSubmatch(ref); m != nil {
		id, _ := strconv.ParseInt(m[2], 10, 64)
		a.actions.openRun(a, m[1], id)
		return
	}
	if m := itemNumber.FindStringSubmatch(ref); m != nil {
		n, _ := strconv.Atoi(m[2])
		if strings.Contains(ref, "/issues/") {
			a.issues.openIssue(a, m[1], n)
			return
		}
		a.pulls.openPull(a, m[1], n)
	}
}

// switchAccount uses another of gh's accounts. The HTTP cache is per
// account, so nothing private crosses over.
func (a *App) switchAccount(login string) {
	a.settings.Account = login
	a.saveSettings()
	a.mu.Lock()
	for key, cancel := range a.tasks {
		cancel()
		delete(a.tasks, key)
		delete(a.busy, key)
	}
	a.mu.Unlock()
	a.session = session{}
	a.tokens.Use(login)
	a.home = homePage{}
	a.repos = reposPage{}
	a.pulls = pullsPage{}
	a.loadSession()
}
