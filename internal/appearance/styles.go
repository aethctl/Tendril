package appearance

import (
	"image/color"

	"github.com/aethctl/tendril/internal/config"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/design"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

type styleColors struct {
	ground, low, surface, raised, field                                    string
	border, outline, text, muted, primary, onPrimary, selected, onSelected string
}

func builtinRoles(style design.Style, dark bool, look palette.Look) palette.Roles {
	var c styleColors
	switch style {
	case design.GitHub:
		if dark {
			c = styleColors{"#0d1117", "#161b22", "#0d1117", "#161b22", "#21262d", "#30363d", "#8b949e", "#e6edf3", "#8b949e", "#58a6ff", "#0d1117", "#1f3350", "#e6edf3"}
		} else {
			c = styleColors{"#f6f8fa", "#ffffff", "#ffffff", "#f6f8fa", "#ffffff", "#d0d7de", "#57606a", "#24292f", "#57606a", "#0969da", "#ffffff", "#ddf4ff", "#24292f"}
		}
	case design.Material:
		if dark {
			c = styleColors{"#141218", "#1d1b20", "#141218", "#211f26", "#36343b", "#49454f", "#938f99", "#e6e0e9", "#cac4d0", "#d0bcff", "#381e72", "#4a4458", "#e8def8"}
		} else {
			c = styleColors{"#fffbfe", "#f7f2fa", "#fffbfe", "#f3edf7", "#e6e0e9", "#cac4d0", "#79747e", "#1d1b20", "#49454f", "#6750a4", "#ffffff", "#e8def8", "#1d192b"}
		}
	case design.Adwaita:
		if dark {
			c = styleColors{"#242424", "#303030", "#242424", "#303030", "#383838", "#454545", "#929292", "#ffffff", "#b8b8b8", "#78aeed", "#132943", "#304a69", "#ffffff"}
		} else {
			c = styleColors{"#fafafa", "#ffffff", "#fafafa", "#ebebeb", "#ffffff", "#d5d5d5", "#737373", "#202020", "#555555", "#1c71d8", "#ffffff", "#dceafa", "#202020"}
		}
	case design.Fluent:
		if dark {
			c = styleColors{"#202020", "#282828", "#252525", "#2c2c2c", "#363636", "#454545", "#929292", "#f5f5f5", "#bcbcbc", "#60cdff", "#002b3d", "#304858", "#f5f5f5"}
		} else {
			c = styleColors{"#f3f3f3", "#fafafa", "#ffffff", "#f8f8f8", "#ffffff", "#d9d9d9", "#666666", "#202020", "#555555", "#005fb8", "#ffffff", "#e0eefb", "#202020"}
		}
	default:
		return palette.FromPalette(palette.Palette{Dark: dark, Source: "signature"}, look)
	}
	return rolesFromColors(c, dark, look, style == design.GitHub)
}

func rolesFromColors(c styleColors, dark bool, look palette.Look, github bool) palette.Roles {
	hex := func(s string) color.NRGBA {
		v, _ := config.ParseHex(s)
		return color.NRGBA{R: v[0], G: v[1], B: v[2], A: 255}
	}
	m := map[string]color.NRGBA{
		"surface": hex(c.ground), "surfaceContainerLow": hex(c.low),
		"surfaceContainer": hex(c.raised), "surfaceContainerHigh": hex(c.raised),
		"surfaceContainerHighest": hex(c.field), "outlineVariant": hex(c.border),
		"outline": hex(c.outline), "onSurface": hex(c.text), "onSurfaceVariant": hex(c.muted),
		"primary": hex(c.primary), "onPrimary": hex(c.onPrimary),
		"secondaryContainer": hex(c.selected), "onSecondaryContainer": hex(c.onSelected),
	}
	r := palette.Material(palette.Palette{Roles: m, Dark: dark, Source: "scheme"}, look)
	r.Stone2, r.Slab = hex(c.surface), hex(c.surface)
	r.Fg3 = hex(c.muted)
	r.Gold, r.GoldInk, r.OnGold = r.Sel, r.Sel, r.OnSel
	if github {
		if dark {
			r.Jade, r.Jasper, r.Amber, r.Lapis = hex("#3fb950"), hex("#f85149"), hex("#d29922"), hex("#58a6ff")
		} else {
			r.Jade, r.Jasper, r.Amber, r.Lapis = hex("#1a7f37"), hex("#cf222e"), hex("#9a6700"), hex("#0969da")
		}
	}
	return r
}
