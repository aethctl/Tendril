// Package auth signs in through the GitHub CLI. Tendril never asks for a
// personal access token and never writes one anywhere: it asks gh for the
// token when it needs it and keeps it in memory only.
package auth

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
)

// Host is the only host Tendril talks to today.
const Host = "github.com"

// Binary is the gh executable; tests point it at a fake.
var Binary = "gh"

// ErrNoCLI means gh is not installed.
var ErrNoCLI = errors.New("the GitHub CLI (gh) is not installed")

// ErrSignedOut means gh holds no usable account for github.com.
var ErrSignedOut = errors.New("no GitHub account is signed in")

// Account is one github.com login known to gh.
type Account struct {
	Login  string `json:"login"`
	Active bool   `json:"active"`
	State  string `json:"state"` // success, error, timeout
	Scopes string `json:"scopes"`
	Error  string `json:"error"`
	Source string `json:"tokenSource"`
}

// OK reports whether gh could use the account's token.
func (a Account) OK() bool { return a.State == "success" }

// Installed reports whether gh can be run.
func Installed() bool {
	_, err := exec.LookPath(Binary)
	return err == nil
}

func gh(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, Binary, args...)
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "NO_COLOR=1", "GH_NO_UPDATE_NOTIFIER=1")
	return cmd
}

// Accounts lists the github.com accounts gh knows, the active one first.
func Accounts(ctx context.Context) ([]Account, error) {
	if !Installed() {
		return nil, ErrNoCLI
	}
	// gh exits 1 when an account has a problem; the JSON is still complete.
	out, err := gh(ctx, "auth", "status", "--json", "hosts", "--hostname", Host).Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if len(out) == 0 && err != nil {
		return nil, fmt.Errorf("gh auth status: %w", err)
	}
	return ParseStatus(out)
}

// ParseStatus reads `gh auth status --json hosts`.
func ParseStatus(out []byte) ([]Account, error) {
	var status struct {
		Hosts map[string][]Account `json:"hosts"`
	}
	if err := json.Unmarshal(out, &status); err != nil {
		return nil, fmt.Errorf("gh auth status: unexpected output")
	}
	accounts := status.Hosts[Host]
	for i := range accounts {
		if accounts[i].Active && i > 0 {
			accounts[0], accounts[i] = accounts[i], accounts[0]
		}
	}
	return accounts, nil
}

// Tokens hands out the token for the chosen account and remembers it in
// memory until Forget, so gh runs once per session rather than per request.
type Tokens struct {
	mu    sync.Mutex
	login string
	token string
}

// Use selects the account whose token is used; empty means gh's active one.
func (t *Tokens) Use(login string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if login != t.login {
		t.login, t.token = login, ""
	}
}

// Login is the selected account, empty for gh's active one.
func (t *Tokens) Login() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.login
}

// Forget drops the remembered token, after the API rejected it.
func (t *Tokens) Forget() {
	t.mu.Lock()
	t.token = ""
	t.mu.Unlock()
}

// Token returns the token, asking gh when none is remembered.
func (t *Tokens) Token(ctx context.Context) (string, error) {
	t.mu.Lock()
	login, token := t.login, t.token
	t.mu.Unlock()
	if token != "" {
		return token, nil
	}
	if !Installed() {
		return "", ErrNoCLI
	}
	args := []string{"auth", "token", "--hostname", Host}
	if login != "" {
		args = append(args, "--user", login)
	}
	out, err := gh(ctx, args...).Output()
	if err != nil || len(strings.TrimSpace(string(out))) == 0 {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", ErrSignedOut
	}
	token = strings.TrimSpace(string(out))
	t.mu.Lock()
	if t.login == login {
		t.token = token
	}
	t.mu.Unlock()
	return token, nil
}

// Switch makes login gh's active account too, so git pushes through gh's
// credential helper use the same identity as Tendril.
func Switch(ctx context.Context, login string) error {
	out, err := gh(ctx, "auth", "switch", "--hostname", Host, "--user", login).CombinedOutput()
	if err != nil {
		return fmt.Errorf("gh auth switch: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// Logout signs an account out of gh. The interface asks first, since this
// also signs the terminal's gh out.
func Logout(ctx context.Context, login string) error {
	out, err := gh(ctx, "auth", "logout", "--hostname", Host, "--user", login).CombinedOutput()
	if err != nil {
		return fmt.Errorf("gh auth logout: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// Device is a running device sign-in.
type Device struct {
	Code string // the one-time code to enter at URL
	URL  string
	done chan error
}

// Wait blocks until the user finishes in the browser, or ctx ends.
func (d *Device) Wait(ctx context.Context) error {
	select {
	case err := <-d.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

var (
	codePattern = regexp.MustCompile(`\b([A-Z0-9]{4}-[A-Z0-9]{4})\b`)
	urlPattern  = regexp.MustCompile(`https://\S+/login/device\S*`)
)

// Scopes are those Tendril needs beyond gh's defaults (repo, read:org, gist):
// workflow lets a re-run of a workflow touch workflow files; notifications
// reads the inbox.
var Scopes = []string{"workflow", "notifications"}

// StartDevice begins GitHub's device flow through gh. It returns once gh has
// printed the code; gh then polls GitHub until the user approves or ctx ends.
// gh is told not to open a browser itself, so Tendril decides when to open it.
func StartDevice(ctx context.Context) (*Device, error) {
	if !Installed() {
		return nil, ErrNoCLI
	}
	args := []string{"auth", "login", "--hostname", Host, "--web", "--git-protocol", "https", "--skip-ssh-key"}
	for _, s := range Scopes {
		args = append(args, "--scopes", s)
	}
	cmd := gh(ctx, args...)
	cmd.Env = append(cmd.Env, "BROWSER=true", "GH_BROWSER=true")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	d := &Device{URL: "https://github.com/login/device", done: make(chan error, 1)}
	var mu sync.Mutex // guards code, url and tail between the reader and the caller
	code, url := "", d.URL
	found := make(chan struct{})
	scanned := make(chan struct{})
	var tail strings.Builder
	go func() {
		defer close(scanned)
		scanner := bufio.NewScanner(pr)
		once := sync.Once{}
		for scanner.Scan() {
			line := scanner.Text()
			mu.Lock()
			if tail.Len() < 4096 {
				tail.WriteString(line + "\n")
			}
			if m := codePattern.FindStringSubmatch(line); m != nil && code == "" {
				code = m[1]
			}
			if m := urlPattern.FindString(line); m != "" {
				url = m
			}
			have := code != ""
			mu.Unlock()
			if strings.Contains(line, "Press Enter") {
				_, _ = io.WriteString(stdin, "\n")
			}
			if have {
				once.Do(func() { close(found) })
			}
		}
		once.Do(func() { close(found) })
	}()
	go func() {
		err := cmd.Wait()
		pw.Close()
		<-scanned
		stdin.Close()
		if err != nil && ctx.Err() == nil {
			mu.Lock()
			err = fmt.Errorf("sign-in did not finish: %s", lastLine(tail.String()))
			mu.Unlock()
		}
		d.done <- err
	}()
	select {
	case <-found:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	mu.Lock()
	d.Code, d.URL = code, url
	last := lastLine(tail.String())
	mu.Unlock()
	if d.Code == "" {
		return nil, fmt.Errorf("gh did not offer a device code: %s", last)
	}
	return d, nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		return s[i+1:]
	}
	return s
}
