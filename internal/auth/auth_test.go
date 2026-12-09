package auth

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeGH installs a shell script as gh for one test.
func fakeGH(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "gh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	old := Binary
	Binary = path
	t.Cleanup(func() { Binary = old })
}

func TestAccountsActiveFirst(t *testing.T) {
	fakeGH(t, `echo '{"hosts":{"github.com":[{"state":"success","active":false,"login":"b"},{"state":"error","active":true,"login":"a","error":"token expired"}]}}'; exit 1`)
	accounts, err := Accounts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 2 || accounts[0].Login != "a" || accounts[0].OK() || !accounts[1].OK() {
		t.Fatalf("%+v", accounts)
	}
}

func TestNoAccounts(t *testing.T) {
	fakeGH(t, `echo '{"hosts":{}}'; exit 1`)
	accounts, err := Accounts(context.Background())
	if err != nil || len(accounts) != 0 {
		t.Fatalf("%v %v", accounts, err)
	}
}

func TestTokenRememberedAndForgotten(t *testing.T) {
	counter := filepath.Join(t.TempDir(), "n")
	fakeGH(t, `echo x >> `+counter+`; [ "$5" = "--user" ] && [ "$6" = "bob" ] && echo tok-bob && exit 0; echo tok-active`)
	var tk Tokens
	ctx := context.Background()
	if tok, _ := tk.Token(ctx); tok != "tok-active" {
		t.Fatal(tok)
	}
	tk.Token(ctx)
	if n, _ := os.ReadFile(counter); len(n) != 2 {
		t.Fatalf("gh ran %d times, want once", len(n)/2)
	}
	tk.Use("bob")
	if tok, _ := tk.Token(ctx); tok != "tok-bob" {
		t.Fatal(tok)
	}
	tk.Forget()
	tk.Token(ctx)
	if n, _ := os.ReadFile(counter); len(n) != 6 {
		t.Fatal("forget should ask gh again")
	}
}

func TestTokenSignedOut(t *testing.T) {
	fakeGH(t, `echo 'no oauth token' >&2; exit 1`)
	var tk Tokens
	if _, err := tk.Token(context.Background()); !errors.Is(err, ErrSignedOut) {
		t.Fatal(err)
	}
}

func TestMissingCLI(t *testing.T) {
	old := Binary
	Binary = "/nonexistent/gh"
	defer func() { Binary = old }()
	if _, err := Accounts(context.Background()); !errors.Is(err, ErrNoCLI) {
		t.Fatal(err)
	}
}

func TestDeviceFlow(t *testing.T) {
	fakeGH(t, `echo ""; echo "! First copy your one-time code: AB12-CD34" >&2; echo "Press Enter to open github.com in your browser..."; read line; echo "Open this URL to continue in your web browser: https://github.com/login/device"; sleep 0.2; echo "✓ Logged in as octo"`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	d, err := StartDevice(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if d.Code != "AB12-CD34" {
		t.Fatalf("code %q", d.Code)
	}
	if err := d.Wait(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestDeviceFlowFailure(t *testing.T) {
	fakeGH(t, `echo "! One-time code (ZZ99-YY88) copied to clipboard"; sleep 0.1; echo "error: authorization denied" >&2; exit 1`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	d, err := StartDevice(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Wait(ctx); err == nil {
		t.Fatal("expected failure")
	}
}
