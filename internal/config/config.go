// Package config holds Tendril's settings and writes them atomically to
// $XDG_CONFIG_HOME/tendril/settings.json. Settings never contain credentials:
// tokens stay with the GitHub CLI and live in Tendril's memory only.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/aethctl/tendril/internal/xdg"
)

// Appearance mode.
const (
	ModeSystem = "system"
	ModeDark   = "dark"
	ModeLight  = "light"
)

// Interface design.
const (
	DesignLithic   = "lithic"
	DesignGitHub   = "github"
	DesignMaterial = "material"
	DesignAdwaita  = "adwaita"
	DesignFluent   = "fluent"
)

// Palette source.
const (
	SourceAuto    = "auto"    // Ryoku when present, then Matugen, then Tendril
	SourceTendril = "tendril" // the standalone palette
	SourceMatugen = "matugen" // a Matugen JSON palette file
	SourceRyoku   = "ryoku"   // the Ryoku desktop's resolved palette
	SourceCustom  = "custom"  // a palette imported from a Tendril theme
)

// Motion level.
const (
	MotionSystem = "system" // follow the desktop's reduced-motion preference
	MotionFull   = "full"
	MotionSubtle = "subtle"
	MotionOff    = "off"
)

// Appearance is everything that changes how Tendril is painted.
type Appearance struct {
	Scheme      string  `json:"scheme,omitempty"`
	Design      string  `json:"design"`
	Mode        string  `json:"mode"`
	Source      string  `json:"source"`
	MatugenPath string  `json:"matugenPath,omitempty"` // empty: search the usual places
	Accent      string  `json:"accent,omitempty"`      // #rrggbb; empty keeps the source's
	Contrast    string  `json:"contrast"`              // standard or high
	Motion      string  `json:"motion"`
	Scale       float32 `json:"scale"` // interface scale, 0.75 to 2
	Gloss       bool    `json:"gloss"` // kanji gloss beside section names
}

// Settings is the whole settings file.
type Settings struct {
	Plugins          map[string]string `json:"plugins,omitempty"`
	SidebarCollapsed bool              `json:"sidebarCollapsed,omitempty"`
	Discord          bool              `json:"discord,omitempty"`
	CIWatch          *bool             `json:"ciWatch,omitempty"`
	Version          int               `json:"version"`
	Appearance       Appearance        `json:"appearance"`
	Account          string            `json:"account,omitempty"` // preferred github.com login
	CloneDir         string            `json:"cloneDir"`
	Editor           string            `json:"editor"`   // command; {path} is replaced, else appended
	Terminal         string            `json:"terminal"` // command; {path} is replaced, else run in the folder
	RefreshMins      int               `json:"refreshMinutes"`
	Notify           bool              `json:"notify"`       // desktop notifications for CI and reviews
	NotifyHidden     bool              `json:"notifyHidden"` // keep refreshing while the window is hidden
}

// Defaults returns the settings a new user starts with.
func Defaults() Settings {
	home, _ := os.UserHomeDir()
	clone := filepath.Join(home, "Projects")
	if info, err := os.Stat(clone); err != nil || !info.IsDir() {
		clone = filepath.Join(home, "src")
	}
	return Settings{
		Version: 1,
		Appearance: Appearance{
			Design: DesignLithic, Mode: ModeSystem, Source: SourceAuto, Contrast: "standard",
			Motion: MotionSystem, Scale: 1,
		},
		CloneDir:    clone,
		Editor:      "",
		Terminal:    "",
		RefreshMins: 5,
		Notify:      true,
	}
}

// Normalize replaces unknown or out-of-range values with defaults, so a
// hand-edited file can never put the application in an unusable state.
func (s *Settings) Normalize() {
	d := Defaults()
	a := &s.Appearance
	if !oneOf(a.Scheme, "", "catppuccin", "gruvbox", "rose-pine", "nord", "tokyo-night", "kanagawa", "dracula", "monochrome") {
		a.Scheme = ""
	}
	if !oneOf(a.Design, DesignLithic, DesignGitHub, DesignMaterial, DesignAdwaita, DesignFluent) {
		a.Design = DesignLithic
	}
	if !oneOf(a.Mode, ModeSystem, ModeDark, ModeLight) {
		a.Mode = d.Appearance.Mode
	}
	if !oneOf(a.Source, SourceAuto, SourceTendril, SourceMatugen, SourceRyoku, SourceCustom) {
		a.Source = d.Appearance.Source
	}
	if !oneOf(a.Contrast, "standard", "high") {
		a.Contrast = "standard"
	}
	if !oneOf(a.Motion, MotionSystem, MotionFull, MotionSubtle, MotionOff) {
		a.Motion = d.Appearance.Motion
	}
	if a.Scale < 0.75 || a.Scale > 2 {
		a.Scale = 1
	}
	if a.Accent != "" {
		if _, err := ParseHex(a.Accent); err != nil {
			a.Accent = ""
		}
	}
	if s.RefreshMins < 1 {
		s.RefreshMins = d.RefreshMins
	}
	if s.RefreshMins > 240 {
		s.RefreshMins = 240
	}
	if s.CloneDir == "" {
		s.CloneDir = d.CloneDir
	}
	s.Version = 1
}

func oneOf(v string, options ...string) bool {
	for _, o := range options {
		if v == o {
			return true
		}
	}
	return false
}

// Path is the settings file.
func Path() string { return filepath.Join(xdg.ConfigDir(), "settings.json") }

// Load reads the settings file, returning defaults when it does not exist.
// A file that fails to parse is reported and replaced by defaults in memory;
// it is not overwritten until the user changes a setting.
func Load(path string) (Settings, error) {
	s := Defaults()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return Defaults(), fmt.Errorf("settings %s: %w", path, err)
	}
	s.Normalize()
	return s, nil
}

// Save writes the settings atomically with owner-only permissions.
func Save(path string, s Settings) error {
	s.Normalize()
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return WriteAtomic(path, append(data, '\n'))
}

// WriteAtomic replaces path with data through a temporary file and rename.
func WriteAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// ParseHex reads #rgb or #rrggbb into its three channels.
func ParseHex(s string) ([3]uint8, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	var out [3]uint8
	switch len(s) {
	case 3:
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	case 6:
	default:
		return out, fmt.Errorf("%q is not a #rrggbb colour", s)
	}
	for i := 0; i < 3; i++ {
		var v uint8
		for _, c := range []byte(s[i*2 : i*2+2]) {
			v <<= 4
			switch {
			case c >= '0' && c <= '9':
				v |= c - '0'
			case c >= 'a' && c <= 'f':
				v |= c - 'a' + 10
			case c >= 'A' && c <= 'F':
				v |= c - 'A' + 10
			default:
				return out, fmt.Errorf("%q is not a #rrggbb colour", s)
			}
		}
		out[i] = v
	}
	return out, nil
}
