package desktop

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/godbus/dbus/v5"
)

// start runs a program detached from Tendril, so closing Tendril leaves it open.
func start(name string, args []string, dir string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // reap it
	return nil
}

// OpenURL opens an http(s) link in the default browser.
func OpenURL(link string) error {
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return fmt.Errorf("refusing to open %q", link)
	}
	return start("xdg-open", []string{u.String()}, "")
}

// ShowInFiles opens the file manager at path, selecting it when the file
// manager supports it.
func ShowInFiles(path string) error {
	if conn, err := dbus.SessionBus(); err == nil {
		uri := (&url.URL{Scheme: "file", Path: path}).String()
		call := conn.Object("org.freedesktop.FileManager1", "/org/freedesktop/FileManager1").
			Call("org.freedesktop.FileManager1.ShowFolders", 0, []string{uri}, "")
		if call.Err == nil {
			return nil
		}
	}
	return start("xdg-open", []string{path}, "")
}

// editors are tried in order when no editor is configured.
var editors = []string{"zeditor", "zed", "code", "codium", "cursor", "subl", "kate", "gnome-text-editor", "gedit"}

// terminals are tried in order when no terminal is configured.
var terminals = []string{"xdg-terminal-exec", "ghostty", "kitty", "foot", "wezterm", "alacritty", "gnome-terminal", "konsole", "xfce4-terminal", "xterm"}

// DetectEditor names the first graphical editor found, or "".
func DetectEditor() string {
	for _, e := range editors {
		if _, err := exec.LookPath(e); err == nil {
			return e
		}
	}
	return ""
}

// DetectTerminal names the configured $TERMINAL or the first terminal found.
func DetectTerminal() string {
	if t := os.Getenv("TERMINAL"); t != "" {
		if _, err := exec.LookPath(strings.Fields(t)[0]); err == nil {
			return t
		}
	}
	for _, t := range terminals {
		if _, err := exec.LookPath(t); err == nil {
			return t
		}
	}
	return ""
}

// expand splits a configured command and puts path where {path} is, or at
// the end. Arguments are never passed through a shell.
func expand(command, path string) (string, []string) {
	fields := strings.Fields(command)
	placed := false
	for i, f := range fields {
		if strings.Contains(f, "{path}") {
			fields[i] = strings.ReplaceAll(f, "{path}", path)
			placed = true
		}
	}
	if !placed && path != "" {
		fields = append(fields, path)
	}
	return fields[0], fields[1:]
}

// OpenInEditor opens a folder or file in the configured or detected editor.
// With none, it runs $EDITOR in a terminal.
func OpenInEditor(command, path string) error {
	command = strings.TrimSpace(command)
	if command == "" {
		command = DetectEditor()
	}
	if command == "" {
		if ed := os.Getenv("VISUAL"); ed != "" {
			return OpenTerminal("", path, ed+" .")
		}
		if ed := os.Getenv("EDITOR"); ed != "" {
			return OpenTerminal("", path, ed+" .")
		}
		return errors.New("no editor was found; choose one in Settings")
	}
	name, args := expand(command, path)
	return start(name, args, dirOf(path))
}

// OpenTerminal opens a terminal in path, optionally running run there.
func OpenTerminal(command, path, run string) error {
	command = strings.TrimSpace(command)
	if command == "" {
		command = DetectTerminal()
	}
	if command == "" {
		return errors.New("no terminal was found; choose one in Settings")
	}
	if strings.Contains(command, "{path}") {
		name, args := expand(command, path)
		return start(name, args, path)
	}
	fields := strings.Fields(command)
	name, args := fields[0], fields[1:]
	if run != "" {
		switch filepath.Base(name) {
		case "gnome-terminal":
			args = append(args, "--")
		case "xdg-terminal-exec":
		default:
			args = append(args, "-e")
		}
		args = append(args, "sh", "-c", run)
	}
	return start(name, args, path)
}

func dirOf(path string) string {
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return path
	}
	return filepath.Dir(path)
}
