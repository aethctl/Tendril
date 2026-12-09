package appearance

import (
	"github.com/aethctl/tendril/internal/config"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"testing"
)

func TestSchemes(t *testing.T) {
	isolate(t)
	for name := range schemes {
		for _, style := range []string{config.DesignLithic, config.DesignGitHub, config.DesignMaterial, config.DesignAdwaita, config.DesignFluent} {
			for _, mode := range []string{config.ModeLight, config.ModeDark} {
				a := config.Defaults().Appearance
				a.Scheme, a.Design, a.Mode = name, style, mode
				r := Resolve(a, System{})
				if r.Source != name || r.Design.String() != style || r.Dark != (mode == config.ModeDark) {
					t.Fatalf("%s %s %s resolution", name, style, mode)
				}
				if palette.ContrastRatio(r.Roles.Fg, r.Roles.Ground) < 4.5 || palette.ContrastRatio(r.Roles.OnSel, r.Roles.Sel) < 4.5 || palette.ContrastRatio(r.Roles.OnContainer, r.Roles.Select()) < 4.5 {
					t.Errorf("contrast %s %s %s", name, style, mode)
				}
				b, err := Export(name, a)
				if err != nil {
					t.Fatal(err)
				}
				got, err := Import(b, a)
				if err != nil || got.Scheme != name || got.Design != style {
					t.Fatalf("scheme roundtrip %s: %v", name, err)
				}
			}
		}
	}
}
