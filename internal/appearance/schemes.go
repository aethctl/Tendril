package appearance

import (
	"github.com/aethctl/tendril/internal/config"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"image/color"
)

type scheme struct{ dark, light [5]string }

var schemes = map[string]scheme{
	"catppuccin":  {[5]string{"#1e1e2e", "#313244", "#cdd6f4", "#a6adc8", "#cba6f7"}, [5]string{"#eff1f5", "#ccd0da", "#4c4f69", "#5c5f77", "#8839ef"}},
	"gruvbox":     {[5]string{"#282828", "#3c3836", "#ebdbb2", "#bdae93", "#fabd2f"}, [5]string{"#fbf1c7", "#ebdbb2", "#3c3836", "#665c54", "#8f5902"}},
	"rose-pine":   {[5]string{"#191724", "#26233a", "#e0def4", "#908caa", "#ebbcba"}, [5]string{"#faf4ed", "#f2e9e1", "#575279", "#6e6a86", "#907aa9"}},
	"nord":        {[5]string{"#2e3440", "#3b4252", "#eceff4", "#d8dee9", "#88c0d0"}, [5]string{"#eceff4", "#e5e9f0", "#2e3440", "#434c5e", "#416a87"}},
	"tokyo-night": {[5]string{"#1a1b26", "#24283b", "#c0caf5", "#a9b1d6", "#7aa2f7"}, [5]string{"#e1e2e7", "#d5d6db", "#343b58", "#4b5275", "#34548a"}},
	"kanagawa":    {[5]string{"#1f1f28", "#2a2a37", "#dcd7ba", "#a6a69c", "#7e9cd8"}, [5]string{"#f2ecbc", "#e7dba0", "#43436c", "#545464", "#4d699b"}},
	"dracula":     {[5]string{"#282a36", "#343746", "#f8f8f2", "#bfc5db", "#bd93f9"}, [5]string{"#f8f8f2", "#e6e6e6", "#282a36", "#44475a", "#6946a5"}},
	"monochrome":  {[5]string{"#141414", "#242424", "#eeeeee", "#bcbcbc", "#d4d4d4"}, [5]string{"#fafafa", "#e9e9e9", "#181818", "#555555", "#333333"}},
}

func schemeRoles(name string, dark bool, look palette.Look) (palette.Roles, bool) {
	s, ok := schemes[name]
	if !ok {
		return palette.Roles{}, false
	}
	c := s.light
	if dark {
		c = s.dark
	}
	hex := func(v string) color.NRGBA {
		rgb, _ := config.ParseHex(v)
		return color.NRGBA{R: rgb[0], G: rgb[1], B: rgb[2], A: 255}
	}
	ground, surface, fg, muted, accent := hex(c[0]), hex(c[1]), hex(c[2]), hex(c[3]), hex(c[4])
	r := palette.Material(palette.Palette{Dark: dark, Source: "scheme", Roles: map[string]color.NRGBA{
		"surface": ground, "surfaceContainerLow": palette.Mix(ground, surface, .5), "surfaceContainer": surface, "surfaceContainerHigh": surface, "surfaceContainerHighest": palette.Mix(surface, fg, .08), "outlineVariant": palette.Mix(surface, fg, .2), "outline": muted, "onSurface": fg, "onSurfaceVariant": muted, "primary": accent, "onPrimary": palette.InkOn(accent), "secondaryContainer": palette.Mix(ground, accent, .18), "onSecondaryContainer": fg,
	}}, look)
	r.Fg3 = muted
	r.Gold, r.GoldInk, r.OnGold = r.Sel, r.Sel, r.OnSel
	return r, true
}
