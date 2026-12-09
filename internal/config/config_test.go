package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadSaveNormalize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := Load(path)
	if err != nil || s.Appearance.Mode != ModeSystem {
		t.Fatal(s, err)
	}
	s.Appearance.Scale = 9
	s.Appearance.Accent = "not a colour"
	s.Appearance.Mode = "purple"
	s.RefreshMins = 0
	if err := Save(path, s); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Appearance.Scale != 1 || got.Appearance.Accent != "" || got.Appearance.Mode != ModeSystem || got.RefreshMins != 5 {
		t.Fatalf("%+v", got)
	}
	os.WriteFile(path, []byte("{broken"), 0o600)
	if _, err := Load(path); err == nil {
		t.Fatal("broken file must report")
	}
}

func TestParseHex(t *testing.T) {
	if c, err := ParseHex("#8B6CF6"); err != nil || c != [3]uint8{0x8b, 0x6c, 0xf6} {
		t.Fatal(c, err)
	}
	if c, _ := ParseHex("abc"); c != [3]uint8{0xaa, 0xbb, 0xcc} {
		t.Fatal(c)
	}
	for _, bad := range []string{"", "#12", "#zzzzzz", "#1234567"} {
		if _, err := ParseHex(bad); err == nil {
			t.Fatal(bad)
		}
	}
}
