package appearance

import (
	"testing"

	"github.com/aethctl/tendril/internal/config"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/design"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

func TestBuiltinStyles(t *testing.T) {
	isolate(t)
	for _, style := range []design.Style{design.Lithic, design.GitHub, design.Material, design.Adwaita, design.Fluent} {
		for _, mode := range []string{config.ModeDark, config.ModeLight} {
			a := config.Defaults().Appearance
			a.Design, a.Mode = style.String(), mode
			r := Resolve(a, System{})
			if r.Design != style || r.Dark != (mode == config.ModeDark) || r.Source != config.SourceTendril {
				t.Fatalf("%s/%s resolved incorrectly", style, mode)
			}
			for _, pair := range []struct {
				name  string
				ratio float64
			}{
				{"text", palette.ContrastRatio(r.Roles.Fg, r.Roles.Ground)},
				{"accent text", palette.ContrastRatio(r.Roles.OnSel, r.Roles.Sel)},
				{"selection", palette.ContrastRatio(r.Roles.OnContainer, r.Roles.Select())},
			} {
				if pair.ratio < 4.5 {
					t.Errorf("%s/%s %s contrast %.2f", style, mode, pair.name, pair.ratio)
				}
			}
			raw, err := Export("test", a)
			if err != nil {
				t.Fatal(err)
			}
			got, err := Import(raw, config.Defaults().Appearance)
			if err != nil || got.Design != a.Design {
				t.Fatalf("style roundtrip %s: %v", style, err)
			}
		}
	}
}

func TestInvalidStyleFallsBack(t *testing.T) {
	s := config.Defaults()
	s.Appearance.Design = "invalid"
	s.Normalize()
	if s.Appearance.Design != config.DesignLithic {
		t.Fatal(s.Appearance.Design)
	}
}
