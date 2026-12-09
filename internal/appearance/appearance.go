// Package appearance turns Tendril's appearance settings and what the desktop
// reports into Lithic roles. Every source, including a custom accent, goes
// through Lithic's tone ladder: a palette lends hue and chroma, Lithic keeps
// every lightness, so text and controls stay readable on any wallpaper.
package appearance

import (
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/aethctl/tendril/internal/config"
	"github.com/aethctl/tendril/internal/xdg"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/design"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/tokens"
)

// Iris is Tendril's own accent: a violet that no state mineral (jade, lapis,
// amber, jasper) or diff colour shares, so a mark of place is never mistaken
// for a status.
var Iris = color.NRGBA{R: 0x8b, G: 0x6c, B: 0xf6, A: 0xff}

// System is what the desktop reports; nil fields are unknown.
type System struct {
	Dark   *bool
	Reduce *bool
	Accent *color.NRGBA
}

// Result is a resolved appearance.
type Result struct {
	Design design.Style
	Roles  palette.Roles
	Dark   bool
	Reduce bool
	Scale  float32
	Motion float32 // 0 off, 0.6 subtle, 1 full: scales travel and durations
	Gloss  bool
	Source string // which source actually painted: tendril, matugen, ryoku, custom
	Note   string // why a requested source fell back, for the settings page
}

// RyokuPresent reports whether this is a Ryoku desktop.
func RyokuPresent() bool {
	_, err := os.Stat(filepath.Join(xdg.ConfigHome(), "ryoku", "shell.json"))
	return err == nil
}

// MatugenCandidates are the files searched when no path is configured. The
// first is where packaging/matugen/tendril.json writes; the last is Ryoku's.
func MatugenCandidates() []string {
	return []string{
		filepath.Join(xdg.CacheHome(), "matugen", "tendril.json"),
		filepath.Join(xdg.CacheHome(), "matugen", "colors.json"),
		filepath.Join(xdg.ConfigHome(), "matugen", "colors.json"),
		filepath.Join(xdg.CacheHome(), "ryoku", "colors.json"),
	}
}

// FindMatugen returns the configured or first existing Matugen palette file.
func FindMatugen(configured string) string {
	if configured != "" {
		return configured
	}
	for _, p := range MatugenCandidates() {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// CustomPalettePath is where an imported theme's palette is kept.
func CustomPalettePath() string { return filepath.Join(xdg.ConfigDir(), "palette.json") }

// Resolve computes the roles for the settings on this desktop.
func Resolve(a config.Appearance, sys System) Result {
	style, _ := design.Parse(a.Design)
	res := Result{Scale: a.Scale, Gloss: a.Gloss && style == design.Lithic, Design: style}
	if res.Scale == 0 {
		res.Scale = 1
	}
	look := palette.ParseLook(a.Contrast, "off")

	// motion
	switch a.Motion {
	case config.MotionOff:
		res.Reduce, res.Motion = true, 0
	case config.MotionSubtle:
		res.Motion = 0.6
	case config.MotionFull:
		res.Motion = 1
	default:
		res.Motion = 1
		if sys.Reduce != nil && *sys.Reduce {
			res.Reduce, res.Motion = true, 0
		}
	}

	source := a.Source
	if source == config.SourceAuto {
		switch {
		case style != design.Lithic:
			source = config.SourceTendril
		case RyokuPresent():
			source = config.SourceRyoku
		case FindMatugen(a.MatugenPath) != "":
			source = config.SourceMatugen
		default:
			source = config.SourceTendril
		}
	}

	// light or dark
	dark := true
	modeKnown := true
	switch a.Mode {
	case config.ModeDark:
	case config.ModeLight:
		dark = false
	default:
		if sys.Dark != nil {
			dark = *sys.Dark
		} else {
			modeKnown = false
		}
	}

	var roles palette.Roles
	var accent *color.NRGBA
	switch source {
	case config.SourceRyoku:
		if !RyokuPresent() {
			res.Note = "Ryoku was not found, so Tendril's own colours are used."
			source = config.SourceTendril
			break
		}
		d := palette.ReadDesktop()
		roles = d.RolesFor(style)
		if a.Mode != config.ModeSystem && roles.Dark != dark {
			// an explicit mode wins over the desktop's
			roles = palette.FromPalette(palette.Palette{Dark: dark, Source: "signature"}, d.Look)
			if style != design.Lithic {
				roles = builtinRoles(style, dark, look)
			}
		}
		if a.Motion == config.MotionSystem && d.ReduceMotion {
			res.Reduce, res.Motion = true, 0
		}
		res.Gloss = d.Gloss && a.Gloss && style == design.Lithic
	case config.SourceMatugen, config.SourceCustom:
		path := FindMatugen(a.MatugenPath)
		if source == config.SourceCustom {
			path = CustomPalettePath()
		}
		file, err := LoadPaletteFile(path)
		if err != nil {
			res.Note = err.Error() + " Tendril's own colours are used instead."
			source = config.SourceTendril
			break
		}
		if !modeKnown {
			dark = file.surfaceDark(true)
		}
		m := file.Mode(dark)
		roles = palette.FromPalette(palette.Palette{Roles: m, Dark: dark, Source: "wallpaper"}, look)
		if style != design.Lithic {
			roles = palette.Material(palette.Palette{Roles: m, Dark: dark, Source: "wallpaper"}, look)
		} else if p, ok := m["primary"]; ok {
			accent = &p
		}
	}
	if source == config.SourceTendril && style != design.Lithic {
		roles = builtinRoles(style, dark, look)
	} else if source == config.SourceTendril {
		roles = palette.FromPalette(palette.Palette{Dark: dark, Source: "signature"}, look)
		iris := Iris
		accent = &iris
		if sys.Accent != nil {
			accent = sys.Accent
		}
	}
	if a.Scheme != "" {
		if r, ok := schemeRoles(a.Scheme, roles.Dark, look); ok {
			roles, accent, source = r, nil, a.Scheme
		}
	}
	if a.Accent != "" {
		if rgb, err := config.ParseHex(a.Accent); err == nil {
			c := color.NRGBA{R: rgb[0], G: rgb[1], B: rgb[2], A: 255}
			accent = &c
		}
	}
	if accent != nil {
		roles = WithAccent(roles, *accent, look)
	}
	if a.Contrast == "high" && style != design.Lithic {
		roles.Fg2, roles.Fg3, roles.Edge = roles.Fg, roles.Fg, roles.Fg
		roles.Vein = palette.Mix(roles.Vein, roles.Fg, 0.45)
	}
	if selected := roles.Select(); palette.ContrastRatio(roles.OnContainer, selected) < 4.5 {
		roles.OnContainer = palette.InkOn(selected)
	}
	res.Roles, res.Dark, res.Source = roles, roles.Dark, source
	return res
}

// WithAccent repaints the accent and the action in the given hue, at the
// lightness Lithic's ladder sets for the gold step in this mode, so the
// accent keeps its contrast whatever colour is chosen.
func WithAccent(r palette.Roles, accent color.NRGBA, look palette.Look) palette.Roles {
	dyed := palette.FromPalette(palette.Palette{
		Roles:  map[string]color.NRGBA{"primary": accent, "secondaryContainer": accent},
		Dark:   r.Dark,
		Source: "scheme",
	}, look)
	r.Gold, r.GoldInk = dyed.Gold, dyed.GoldInk
	r.OnGold = palette.InkOn(r.Gold)
	// On dark paper the gold step reads as a mark; on light paper it is a
	// fill tone, so marks of place take the ink step instead.
	r.Sel = dyed.Gold
	if !r.Dark {
		r.Sel = dyed.GoldInk
	}
	r.OnSel = palette.InkOn(r.Sel)
	r.OnSel2 = palette.Mix(r.OnSel, r.Sel, tokens.AlphaOnSel2)
	alpha := float32(0.14)
	if r.Dark {
		alpha = 0.16
	}
	r.Container, r.OnContainer = palette.WithAlpha(r.Sel, alpha), r.Fg
	return r
}

// PaletteFile is a parsed Matugen or theme palette: Material role names in
// camelCase, for dark and light (either may be missing).
type PaletteFile struct {
	Dark  map[string]color.NRGBA
	Light map[string]color.NRGBA
	Flat  map[string]color.NRGBA // a palette for one mode only
}

// Mode returns the roles for a mode, falling back to whatever is present.
func (p PaletteFile) Mode(dark bool) map[string]color.NRGBA {
	switch {
	case dark && len(p.Dark) > 0:
		return p.Dark
	case !dark && len(p.Light) > 0:
		return p.Light
	case len(p.Flat) > 0:
		return p.Flat
	case len(p.Dark) > 0:
		return p.Dark
	}
	return p.Light
}

func (p PaletteFile) surfaceDark(fallback bool) bool {
	if len(p.Flat) == 0 {
		return fallback
	}
	s, ok := p.Flat["surface"]
	if !ok {
		return fallback
	}
	luma := 0.2126*float64(s.R) + 0.7152*float64(s.G) + 0.0722*float64(s.B)
	return luma/255 <= 0.5
}

// LoadPaletteFile reads a palette in any of the shapes Matugen writes: a flat
// map of roles, {"colors": {"dark": {...}, "light": {...}}}, or
// {"colors": {"primary": {"dark": ..., "light": ...}}} whose leaves are hex
// strings or {"color": hex}. Role names may be snake_case or camelCase.
func LoadPaletteFile(path string) (PaletteFile, error) {
	if path == "" {
		return PaletteFile{}, errors.New("No Matugen palette was found.")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return PaletteFile{}, fmt.Errorf("The palette at %s could not be read.", path)
	}
	return ParsePalette(data)
}

// ParsePalette parses palette JSON; see LoadPaletteFile.
func ParsePalette(data []byte) (PaletteFile, error) {
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return PaletteFile{}, errors.New("The palette file is not valid JSON.")
	}
	var out PaletteFile
	if colors, ok := root["colors"].(map[string]any); ok {
		root = colors
	} else if pal, ok := root["palette"].(map[string]any); ok {
		root = pal
	}
	_, hasDark := root["dark"].(map[string]any)
	_, hasLight := root["light"].(map[string]any)
	if hasDark || hasLight {
		out.Dark = flatRoles(root["dark"])
		out.Light = flatRoles(root["light"])
	} else {
		out.Dark, out.Light, out.Flat = map[string]color.NRGBA{}, map[string]color.NRGBA{}, map[string]color.NRGBA{}
		for key, v := range root {
			name := camel(key)
			switch leaf := v.(type) {
			case string:
				if c, ok := hex(leaf); ok {
					out.Flat[name] = c
				}
			case map[string]any:
				if c, ok := leafColor(leaf["dark"]); ok {
					out.Dark[name] = c
				}
				if c, ok := leafColor(leaf["light"]); ok {
					out.Light[name] = c
				}
				if c, ok := leafColor(leaf["default"]); ok {
					out.Flat[name] = c
				}
			}
		}
		if len(out.Dark) > 0 || len(out.Light) > 0 {
			out.Flat = nil
		}
	}
	if len(out.Dark)+len(out.Light)+len(out.Flat) == 0 {
		return PaletteFile{}, errors.New("The palette file holds no colours.")
	}
	return out, nil
}

func flatRoles(v any) map[string]color.NRGBA {
	m, _ := v.(map[string]any)
	out := map[string]color.NRGBA{}
	for k, leaf := range m {
		if c, ok := leafColor(leaf); ok {
			out[camel(k)] = c
		}
	}
	return out
}

func leafColor(v any) (color.NRGBA, bool) {
	switch leaf := v.(type) {
	case string:
		return hex(leaf)
	case map[string]any:
		for _, key := range []string{"color", "hex"} {
			if s, ok := leaf[key].(string); ok {
				return hex(s)
			}
		}
	}
	return color.NRGBA{}, false
}

func hex(s string) (color.NRGBA, bool) {
	rgb, err := config.ParseHex(s)
	if err != nil {
		return color.NRGBA{}, false
	}
	return color.NRGBA{R: rgb[0], G: rgb[1], B: rgb[2], A: 255}, true
}

// camel turns on_surface_variant into onSurfaceVariant.
func camel(s string) string {
	if !strings.Contains(s, "_") {
		return s
	}
	var b strings.Builder
	up := false
	for _, r := range s {
		if r == '_' {
			up = true
			continue
		}
		if up {
			r = unicode.ToUpper(r)
			up = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Hex writes a colour as #rrggbb.
func Hex(c color.NRGBA) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

// Theme is an exportable appearance: the settings and, optionally, a palette
// of Material roles for each mode.
type Theme struct {
	Format     string                       `json:"format"` // tendril-theme/1
	Name       string                       `json:"name"`
	Appearance config.Appearance            `json:"appearance"`
	Palette    map[string]map[string]string `json:"palette,omitempty"` // dark/light -> role -> hex
}

// ThemeFormat identifies Tendril theme files.
const ThemeFormat = "tendril-theme/1"

// Export writes the current appearance as a theme. With a palette source it
// embeds that palette, so the theme reproduces the look on another machine.
func Export(name string, a config.Appearance) ([]byte, error) {
	t := Theme{Format: ThemeFormat, Name: name, Appearance: a}
	t.Appearance.MatugenPath = ""
	path := ""
	switch a.Source {
	case config.SourceMatugen, config.SourceAuto:
		path = FindMatugen(a.MatugenPath)
		if a.Source == config.SourceAuto && (a.Design != "" && a.Design != config.DesignLithic || RyokuPresent() || path == "") {
			path = ""
		}
	case config.SourceCustom:
		path = CustomPalettePath()
	}
	if path != "" && a.Scheme == "" {
		if f, err := LoadPaletteFile(path); err == nil {
			t.Palette = map[string]map[string]string{}
			for mode, roles := range map[string]map[string]color.NRGBA{"dark": f.Mode(true), "light": f.Mode(false)} {
				m := map[string]string{}
				for k, c := range roles {
					m[k] = Hex(c)
				}
				t.Palette[mode] = m
			}
			t.Appearance.Source = config.SourceCustom
		}
	}
	return json.MarshalIndent(t, "", "  ")
}

// Import reads a theme file and returns the appearance it asks for. A theme
// with a palette is stored as Tendril's custom palette.
func Import(data []byte, current config.Appearance) (config.Appearance, error) {
	var t Theme
	if err := json.Unmarshal(data, &t); err != nil {
		return current, errors.New("This file is not a Tendril theme.")
	}
	if t.Format != ThemeFormat {
		return current, fmt.Errorf("This theme's format %q is not one Tendril reads.", t.Format)
	}
	a := t.Appearance
	a.MatugenPath = current.MatugenPath
	s := config.Settings{Appearance: a}
	s.Normalize()
	a = s.Appearance
	if len(t.Palette) > 0 {
		raw, _ := json.Marshal(map[string]any{"colors": t.Palette})
		if _, err := ParsePalette(raw); err != nil {
			return current, err
		}
		if err := config.WriteAtomic(CustomPalettePath(), raw); err != nil {
			return current, err
		}
		a.Source = config.SourceCustom
	} else if a.Source == config.SourceCustom {
		a.Source = config.SourceTendril
	}
	return a, nil
}
