// Package gitx drives the installed git executable. Every call takes a
// context so the interface can cancel it, runs without a terminal prompt and
// in the C locale so output parses the same everywhere. Nothing here forces,
// resets or discards; the few operations that remove data say so in their
// names and are only reached after the interface has asked.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// Binary is the git executable; tests may point it elsewhere.
var Binary = "git"

// Repo is a working tree on disk.
type Repo struct {
	Dir string // the top of the working tree
}

// Error is a failed git command with what it printed.
type Error struct {
	Args   []string
	Code   int
	Stderr string
}

func (e *Error) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if i := strings.LastIndex(msg, "\nfatal: "); i >= 0 {
		msg = msg[i+1:]
	}
	msg = strings.TrimPrefix(strings.TrimPrefix(msg, "fatal: "), "error: ")
	if msg == "" {
		msg = fmt.Sprintf("exit status %d", e.Code)
	}
	return "git " + firstArg(e.Args) + ": " + msg
}

func firstArg(args []string) string {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}

// env is the environment every git command runs in.
func env(extra ...string) []string {
	e := append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0", // never wait on a hidden prompt
		"GIT_ASKPASS=",          // nor on a graphical one
		"SSH_ASKPASS_REQUIRE=never",
		"LC_ALL=C",
		"GIT_PAGER=cat",
		"GIT_EDITOR=true", // a merge or rebase continue never opens an editor
	)
	return append(e, extra...)
}

// credentialEnv lets git authenticate to github.com through the GitHub CLI
// for this one process, without writing to the user's git configuration and
// without a token on the command line.
func credentialEnv() []string {
	return []string{
		"GIT_CONFIG_COUNT=2",
		"GIT_CONFIG_KEY_0=credential.https://github.com.helper",
		"GIT_CONFIG_VALUE_0=",
		"GIT_CONFIG_KEY_1=credential.https://github.com.helper",
		"GIT_CONFIG_VALUE_1=!gh auth git-credential",
	}
}

// command builds a git command in the repository.
func (r Repo) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, Binary, args...)
	cmd.Dir = r.Dir
	cmd.Env = env()
	cmd.WaitDelay = 0
	return cmd
}

// Run runs git and returns its standard output.
func (r Repo) Run(ctx context.Context, args ...string) ([]byte, error) {
	return r.RunInput(ctx, nil, args...)
}

// RunInput runs git with stdin and returns its standard output.
func (r Repo) RunInput(ctx context.Context, stdin io.Reader, args ...string) ([]byte, error) {
	cmd := r.command(ctx, args...)
	return run(ctx, cmd, stdin, args)
}

// runNetwork runs a command that talks to a remote, with GitHub credentials
// from the GitHub CLI.
func (r Repo) runNetwork(ctx context.Context, args ...string) ([]byte, error) {
	cmd := r.command(ctx, args...)
	cmd.Env = append(cmd.Env, credentialEnv()...)
	return run(ctx, cmd, nil, args)
}

func run(ctx context.Context, cmd *exec.Cmd, stdin io.Reader, args []string) ([]byte, error) {
	var out, errb bytes.Buffer
	cmd.Stdin = stdin
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return out.Bytes(), &Error{Args: args, Code: exit.ExitCode(), Stderr: errb.String()}
		}
		return nil, err
	}
	return out.Bytes(), nil
}

// Open finds the working tree containing dir.
func Open(ctx context.Context, dir string) (Repo, error) {
	out, err := Repo{Dir: dir}.Run(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return Repo{}, fmt.Errorf("%s is not inside a Git repository", dir)
	}
	return Repo{Dir: strings.TrimSpace(string(out))}, nil
}

// Init creates a new repository in dir with the given initial branch.
func Init(ctx context.Context, dir, branch string) (Repo, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Repo{}, err
	}
	args := []string{"init"}
	if branch != "" {
		args = append(args, "--initial-branch="+branch)
	}
	if _, err := (Repo{Dir: dir}).Run(ctx, args...); err != nil {
		return Repo{}, err
	}
	return Repo{Dir: dir}, nil
}

// Version reports the installed git version, or an error when git is missing.
func Version(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, Binary, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("git is not installed or not on PATH")
	}
	return strings.TrimSpace(strings.TrimPrefix(string(out), "git version")), nil
}

func lines(b []byte) []string {
	s := strings.TrimRight(string(b), "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}
