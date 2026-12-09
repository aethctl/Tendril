package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRenderPluginManager(t *testing.T) {
	path := os.Getenv("TENDRIL_PLUGIN_SCREENSHOT")
	if path == "" {
		t.Skip("set TENDRIL_PLUGIN_SCREENSHOT to render the plugin manager")
	}
	root := t.TempDir()
	for _, key := range []string{"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "GH_CONFIG_DIR"} {
		t.Setenv(key, filepath.Join(root, key))
	}
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	a, err := New(Options{Version: "test", Page: "settings"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.cancel()
	defer a.store.Close()
	a.prefs.section = prefPlugins
	a.shot = true
	a.session.checked = true
	if err := a.Shot(path, 1200, 800, 1, time.Second); err != nil {
		t.Fatal(err)
	}
}
