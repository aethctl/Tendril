package ui

import (
	"os"
	"os/exec"
	"syscall"

	"github.com/aethctl/tendril/internal/desktop"
)

// openURL opens a web link in the browser.
func openURL(a *App, u string) {
	if u == "" {
		return
	}
	go func() {
		if err := desktop.OpenURL(u); err != nil {
			a.post(func() { a.fail(err) })
		}
	}()
}

// openInEditor opens path in the configured editor.
func (a *App) openInEditor(path string) {
	cmd := a.settings.Editor
	go func() {
		if err := desktop.OpenInEditor(cmd, path); err != nil {
			a.post(func() { a.fail(err) })
		}
	}()
}

// openTerminal opens a terminal in dir.
func (a *App) openTerminal(dir string) {
	cmd := a.settings.Terminal
	go func() {
		if err := desktop.OpenTerminal(cmd, dir, ""); err != nil {
			a.post(func() { a.fail(err) })
		}
	}()
}

// showInFiles opens the file manager at path.
func (a *App) showInFiles(path string) {
	go func() {
		if err := desktop.ShowInFiles(path); err != nil {
			a.post(func() { a.fail(err) })
		}
	}()
}

// openMonitor starts the compact development monitor as its own window.
func (a *App) openMonitor() {
	exe, err := os.Executable()
	if err != nil {
		a.fail(err)
		return
	}
	cmd := exec.Command(exe, "--monitor")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		a.fail(err)
		return
	}
	go cmd.Wait()
}
