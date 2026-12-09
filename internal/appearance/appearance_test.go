package appearance

import (
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/aethctl/tendril/internal/config"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

func isolate(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("LITHIC_MODE", "")
}

func hsv(h float64) color.NRGBA {
	// a saturated colour of hue h in degrees
	f := func(n float64) uint8 {
		k := math.Mod(n+h/60, 6)
		v := 1 - math.Max(0, math.Min(math.Min(k, 4-k), 1))
		return uint8(v * 255)
	}
	return color.NRGBA{R: f(5), G: f(3), B: f(1), A: 255}
}

// Any accent, in either mode, keeps the accent readable on the paper and
// the ink on the accent readable: the floors Lithic sets.
func TestAccentContrastAroundTheWheel(t *testing.T) {
	for _, dark := range []bool{true, false} {
		base := palette.FromPalette(palette.Palette{Dark: dark, Source: "signature"}, palette.Look{})
		for h := 0.0; h < 360; h += 15 {
			r := WithAccent(base, hsv(h), palette.Look{})
			if c := palette.ContrastRatio(r.Sel, r.Slab); c < 3 {
				t.Errorf("dark=%v hue %v: sel on slab %.2f", dark, h, c)
			}
			if c := palette.ContrastRatio(r.OnSel, r.Sel); c < 4.5 {
				t.Errorf("dark=%v hue %v: onSel on sel %.2f", dark, h, c)
			}
			if c := palette.ContrastRatio(r.OnGold, r.Gold); c < 4.5 {
				t.Errorf("dark=%v hue %v: onGold on gold %.2f", dark, h, c)
			}
		}
	}
}

func TestResolveModesAndFallbacks(t *testing.T) {
	isolate(t)
	a := config.Defaults().Appearance
	dark, light := true, false
	if r := Resolve(a, System{Dark: &light}); r.Dark || r.Source != config.SourceTendril {
		t.Fatalf("system light: %+v", r.Source)
	}
	if r := Resolve(a, System{Dark: &dark}); !r.Dark {
		t.Fatal("system dark")
	}
	a.Mode = config.ModeLight
	if r := Resolve(a, System{Dark: &dark}); r.Dark {
		t.Fatal("explicit light must win")
	}
	a.Source = config.SourceMatugen
	r := Resolve(a, System{})
	if r.Source != config.SourceTendril || r.Note == "" {
		t.Fatalf("missing matugen should fall back with a note: %+v", r.Source)
	}
	reduce := true
	a.Motion = config.MotionSystem
	if r := Resolve(a, System{Reduce: &reduce}); !r.Reduce {
		t.Fatal("system reduced motion")
	}
	a.Motion = config.MotionFull
	if r := Resolve(a, System{Reduce: &reduce}); r.Reduce {
		t.Fatal("explicit full motion wins")
	}
	a.Accent = "#00ff00"
	got := Resolve(a, System{}).Roles.Sel
	if got.G <= got.R || got.G <= got.B {
		t.Fatalf("accent hue not applied: %v", got)
	}
}

func TestMatugenShapes(t *testing.T) {
	shapes := map[string]string{
		"flat-snake": `{"primary":"#ff0000","surface":"#101010","on_surface":"#eeeeee"}`,
		"modes":      `{"colors":{"dark":{"primary":"#ff0000","surface":"#101010"},"light":{"primary":"#aa0000","surface":"#fafafa"}}}`,
		"per-role":   `{"colors":{"primary":{"dark":"#ff0000","light":"#aa0000","default":"#ff0000"},"surface":{"dark":"#101010","light":"#fafafa"}}}`,
		"leaf-obj":   `{"colors":{"primary":{"dark":{"color":"#ff0000"},"light":{"color":"#aa0000"}}}}`,
	}
	for name, src := range shapes {
		p, err := ParsePalette([]byte(src))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if c, ok := p.Mode(true)["primary"]; !ok || c.R != 0xff {
			t.Fatalf("%s: dark primary %v", name, p.Mode(true))
		}
	}
	if _, err := ParsePalette([]byte(`{"x": 1}`)); err == nil {
		t.Fatal("no colours must fail")
	}
	if _, err := ParsePalette([]byte(`nope`)); err == nil {
		t.Fatal("bad json must fail")
	}
}

func TestMatugenSourceDyes(t *testing.T) {
	isolate(t)
	path := filepath.Join(os.Getenv("XDG_CACHE_HOME"), "matugen", "colors.json")
	os.MkdirAll(filepath.Dir(path), 0o700)
	os.WriteFile(path, []byte(`{"colors":{"dark":{"primary":"#3a8bff","surface":"#0d1420","onSurface":"#dfe6f5"}}}`), 0o600)
	a := config.Defaults().Appearance
	dark := true
	r := Resolve(a, System{Dark: &dark})
	if r.Source != config.SourceMatugen {
		t.Fatalf("auto should find matugen: %s %s", r.Source, r.Note)
	}
	// the paper keeps Lithic's lightness: readable ink whatever the wallpaper
	if c := palette.ContrastRatio(r.Roles.Fg2, r.Roles.Slab); c < 4.6 {
		t.Fatalf("fg2 contrast %.2f", c)
	}
	if r.Roles.Sel.B <= r.Roles.Sel.R {
		t.Fatalf("accent should follow the blue primary: %v", r.Roles.Sel)
	}
}

func TestThemeRoundTrip(t *testing.T) {
	isolate(t)
	path := filepath.Join(os.Getenv("XDG_CACHE_HOME"), "matugen", "colors.json")
	os.MkdirAll(filepath.Dir(path), 0o700)
	os.WriteFile(path, []byte(`{"colors":{"dark":{"primary":"#3a8bff","surface":"#0d1420"},"light":{"primary":"#0050c0","surface":"#f5f7ff"}}}`), 0o600)
	a := config.Defaults().Appearance
	a.Source = config.SourceMatugen
	a.Accent = "#ff8800"
	a.Contrast = "high"
	data, err := Export("Harbour", a)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(path) // a new machine without matugen
	got, err := Import(data, config.Defaults().Appearance)
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != config.SourceCustom || got.Accent != "#ff8800" || got.Contrast != "high" {
		t.Fatalf("%+v", got)
	}
	if r := Resolve(got, System{}); r.Source != config.SourceCustom {
		t.Fatalf("imported palette not used: %s %s", r.Source, r.Note)
	}
	if _, err := Import([]byte(`{"format":"other"}`), a); err == nil {
		t.Fatal("foreign format accepted")
	}
}
