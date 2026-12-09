// Package xdg resolves the XDG base directories Tendril keeps its files in.
package xdg

import (
	"os"
	"path/filepath"
)

const app = "tendril"

func base(env, fallback string) string {
	if dir := os.Getenv(env); filepath.IsAbs(dir) {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = os.TempDir()
	}
	return filepath.Join(home, fallback)
}

// ConfigHome is $XDG_CONFIG_HOME, or ~/.config.
func ConfigHome() string { return base("XDG_CONFIG_HOME", ".config") }

// CacheHome is $XDG_CACHE_HOME, or ~/.cache.
func CacheHome() string { return base("XDG_CACHE_HOME", ".cache") }

// StateHome is $XDG_STATE_HOME, or ~/.local/state.
func StateHome() string { return base("XDG_STATE_HOME", ".local/state") }

// ConfigDir is Tendril's configuration directory: settings and themes.
func ConfigDir() string { return filepath.Join(ConfigHome(), app) }

// CacheDir is Tendril's disposable cache: HTTP responses and avatars.
func CacheDir() string { return filepath.Join(CacheHome(), app) }

// StateDir is Tendril's state: recent and favourite repositories, the window.
func StateDir() string { return filepath.Join(StateHome(), app) }

// Ensure creates dir with owner-only permissions and returns it.
func Ensure(dir string) (string, error) {
	return dir, os.MkdirAll(dir, 0o700)
}
