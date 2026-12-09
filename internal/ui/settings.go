package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"github.com/aethctl/tendril/internal/appearance"
	"github.com/aethctl/tendril/internal/auth"
	"github.com/aethctl/tendril/internal/config"
	"github.com/aethctl/tendril/internal/desktop"
	"github.com/aethctl/tendril/internal/gitx"
	"github.com/aethctl/tendril/internal/logview"
	"github.com/aethctl/tendril/internal/xdg"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

const (
	prefAppearance = iota
	prefAccount
	prefIntegrations
	prefPlugins
	prefNotifications
	prefStorage
	prefAbout
	prefCount
)

var prefNames = [prefCount]string{"Appearance", "Accounts", "Integrations", "Plugins", "Notifications", "Storage", "About"}

// accents are the presets offered beside a custom colour.
var accents = []struct{ name, hex string }{
	{"Source", ""}, {"Iris", "#8b6cf6"}, {"Lapis", "#4f8ff7"}, {"Jade", "#2fb37f"},
	{"Amber", "#e0a336"}, {"Jasper", "#e0604f"}, {"Rose", "#e26fa8"}, {"Slate", "#8a96a8"},
}

// settingsPage changes how Tendril looks and behaves. Every change applies at
// once and is saved.
type settingsPage struct {
	list     layout.List
	section  int
	sections [prefCount]kit.Click

	schemeButtons           [9]kit.Plaque
	discordToggle, ciToggle kit.Toggle
	design                  kit.Segmented
	mode                    kit.Segmented
	source                  kit.Segmented
	motion                  kit.Segmented
	contrast                kit.Toggle
	gloss                   kit.Toggle
	scale                   kit.Stepper
	accent                  kit.TextField
	swatches                [8]kit.Click
	matugen                 kit.TextField
	export                  kit.Plaque
	importT                 kit.Plaque
	editor                  kit.TextField
	terminal                kit.TextField
	cloneDir                kit.TextField
	notify                  kit.Toggle
	hidden                  kit.Toggle
	refresh                 kit.Stepper
	clearHTTP               kit.Plaque
	clearImg                kit.Plaque
	clearLogs               kit.Plaque
	addAcct                 kit.Plaque
	acctUse                 map[string]*kit.Plaque
	acctOut                 map[string]*kit.Plaque
	inited                  bool
	typed                   map[*widget.Editor]*time.Time
	gitVer                  string
	ghVer                   string
}

func (p *settingsPage) init(a *App) {
	if p.inited {
		return
	}
	p.inited = true
	s := a.settings
	p.accent.SingleLine, p.accent.Mono, p.accent.Placeholder = true, true, "#8b6cf6"
	p.accent.SetText(s.Appearance.Accent)
	p.matugen.SingleLine, p.matugen.Mono, p.matugen.Placeholder = true, true, "Search the usual places"
	p.matugen.SetText(s.Appearance.MatugenPath)
	p.editor.SingleLine, p.editor.Mono, p.editor.Label = true, true, "Editor command"
	p.editor.Placeholder = desktop.DetectEditor()
	p.editor.SetText(s.Editor)
	p.terminal.SingleLine, p.terminal.Mono, p.terminal.Label = true, true, "Terminal command"
	p.terminal.Placeholder = desktop.DetectTerminal()
	p.terminal.SetText(s.Terminal)
	p.cloneDir.SingleLine, p.cloneDir.Mono, p.cloneDir.Label = true, true, "Clone into"
	p.cloneDir.SetText(tildePath(s.CloneDir))
	for _, f := range []*kit.TextField{&p.accent, &p.matugen, &p.editor, &p.terminal, &p.cloneDir} {
		f.Submit = true
	}
	p.scale = kit.Stepper{Min: 75, Max: 200, Step: 5, Unit: "%", Value: int(s.Appearance.Scale*100 + 0.5)}
	p.refresh = kit.Stepper{Min: 1, Max: 120, Step: 1, Unit: " min", Value: s.RefreshMins}
	p.contrast.Value = s.Appearance.Contrast == "high"
	p.gloss.Value = s.Appearance.Gloss
	p.discordToggle.Value = s.Discord
	p.ciToggle.Value = s.CIWatch == nil || *s.CIWatch
	p.notify.Value = s.Notify
	p.hidden.Value = s.NotifyHidden
	go func() {
		v, _ := gitx.Version(context.Background())
		a.post(func() { p.gitVer = v })
	}()
}

var designs = []string{config.DesignLithic, config.DesignGitHub, config.DesignMaterial, config.DesignAdwaita, config.DesignFluent}

var modes = []string{config.ModeSystem, config.ModeDark, config.ModeLight}
var sources = []string{config.SourceAuto, config.SourceTendril, config.SourceMatugen, config.SourceRyoku, config.SourceCustom}
var motions = []string{config.MotionSystem, config.MotionFull, config.MotionSubtle, config.MotionOff}

func indexOf(list []string, v string) int {
	for i, x := range list {
		if x == v {
			return i
		}
	}
	return 0
}

func (p *settingsPage) layout(gtx C, a *App) D {
	th := a.th
	p.init(a)
	p.update(gtx, a)
	navW := gtx.Dp(200)
	return layout.Flex{}.Layout(gtx,
		rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(navW, gtx.Constraints.Max.Y))
			return layout.Inset{Left: 20, Right: 8, Top: 13}.Layout(gtx, func(gtx C) D {
				var children []layout.FlexChild
				for i := range prefCount {
					i := i
					children = append(children, rigid(func(gtx C) D {
						c := &p.sections[i]
						if c.Clicked(gtx) {
							p.section = i
							p.list.Position = layout.Position{}
						}
						return listRow(gtx, th, c, p.section == i, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								rigid(func(gtx C) D { return caps(gtx, th, th.T.MonoSm, th.R.Fg3, 0.8, pad2(i+1)) }),
								hgap(10),
								rigid(func(gtx C) D { return txt(gtx, th, th.T.Label, th.R.Fg, prefNames[i]) }),
							)
						})
					}))
				}
				return col(gtx, children...)
			})
		}),
		rigid(func(gtx C) D {
			vline(gtx, 0, 0, gtx.Constraints.Max.Y, th.R.Vein)
			return D{Size: image.Pt(gtx.Dp(1), gtx.Constraints.Max.Y)}
		}),
		flexed(func(gtx C) D {
			rows := p.rows(a)
			p.list.Axis = layout.Vertical
			return layout.Inset{Left: 28, Right: 28, Top: 13}.Layout(gtx, func(gtx C) D {
				return p.list.Layout(gtx, len(rows), func(gtx C, i int) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(760))
					return rows[i](gtx)
				})
			})
		}),
	)
}

// update applies whatever changed this frame.
func (p *settingsPage) update(gtx C, a *App) {
	ap := &a.settings.Appearance
	changed := false
	if i, ok := p.design.Changed(); ok {
		ap.Design, changed = designs[i], true
	}
	if i, ok := p.mode.Changed(); ok {
		ap.Mode, changed = modes[i], true
	}
	if i, ok := p.source.Changed(); ok {
		ap.Source, changed = sources[i], true
	}
	if i, ok := p.motion.Changed(); ok {
		ap.Motion, changed = motions[i], true
	}
	if p.contrast.Changed() {
		ap.Contrast, changed = "standard", true
		if p.contrast.Value {
			ap.Contrast = "high"
		}
	}
	if p.gloss.Changed() {
		ap.Gloss, changed = p.gloss.Value, true
	}
	if p.scale.Changed() {
		ap.Scale, changed = float32(p.scale.Value)/100, true
	}
	for i := range p.swatches {
		if p.swatches[i].Clicked(gtx) {
			ap.Accent, changed = accents[i].hex, true
			p.accent.SetText(ap.Accent)
		}
	}
	if p.submitted(gtx, &p.accent.Editor) {
		v := strings.TrimSpace(p.accent.Text())
		if v != "" && !strings.HasPrefix(v, "#") {
			v = "#" + v
		}
		if _, err := config.ParseHex(v); v == "" || err == nil {
			ap.Accent, changed = v, true
			p.accent.Error = ""
		} else {
			p.accent.Error = "Write a colour as #rrggbb."
		}
	}
	if p.submitted(gtx, &p.matugen.Editor) {
		ap.MatugenPath, changed = expandHome(strings.TrimSpace(p.matugen.Text())), true
	}
	if p.submitted(gtx, &p.editor.Editor) {
		a.settings.Editor, changed = strings.TrimSpace(p.editor.Text()), true
	}
	if p.submitted(gtx, &p.terminal.Editor) {
		a.settings.Terminal, changed = strings.TrimSpace(p.terminal.Text()), true
	}
	if p.submitted(gtx, &p.cloneDir.Editor) {
		a.settings.CloneDir, changed = expandHome(strings.TrimSpace(p.cloneDir.Text())), true
	}
	if p.discordToggle.Changed() {
		a.settings.Discord, changed = p.discordToggle.Value, true
		a.rpc.next = time.Time{}
	}
	if p.ciToggle.Changed() {
		v := p.ciToggle.Value
		a.settings.CIWatch, changed = &v, true
		if !v {
			a.ci.active = false
			a.cancelTask("ci-watch")
		}
	}
	if p.notify.Changed() {
		a.settings.Notify, changed = p.notify.Value, true
	}
	if p.hidden.Changed() {
		a.settings.NotifyHidden, changed = p.hidden.Value, true
	}
	if p.refresh.Changed() {
		a.settings.RefreshMins, changed = p.refresh.Value, true
	}
	if changed {
		a.saveSettings()
	}
	p.design.Selected = indexOf(designs, ap.Design)
	p.mode.Selected = indexOf(modes, ap.Mode)
	p.source.Selected = indexOf(sources, ap.Source)
	p.motion.Selected = indexOf(motions, ap.Motion)
}

// submitted reports that a settings field settled: Enter, or a pause
// after typing.
func (p *settingsPage) submitted(gtx C, ed *widget.Editor) bool {
	if p.typed == nil {
		p.typed = map[*widget.Editor]*time.Time{}
	}
	t, ok := p.typed[ed]
	if !ok {
		t = new(time.Time)
		p.typed[ed] = t
	}
	return debounced(gtx, ed, t)
}

func (p *settingsPage) rows(a *App) []W {
	switch p.section {
	case prefAccount:
		return p.accountRows(a)
	case prefIntegrations:
		return p.integrationRows(a)
	case prefPlugins:
		return a.pluginRows()
	case prefNotifications:
		return p.notificationRows(a)
	case prefStorage:
		return p.storageRows(a)
	case prefAbout:
		return p.aboutRows(a)
	}
	return p.appearanceRows(a)
}

// settingRow is a name and a sentence on the left, the control on the right.
func settingRow(a *App, name, about string, control W) W {
	th := a.th
	return func(gtx C) D {
		return layout.Inset{Top: 13, Bottom: 13}.Layout(gtx, func(gtx C) D {
			d := layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				flexed(func(gtx C) D {
					return col(gtx,
						rigid(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, name) }),
						rigid(func(gtx C) D {
							if about == "" {
								return D{}
							}
							return para(gtx, th, th.T.Detail, th.R.Fg2, 3, about)
						}),
					)
				}),
				hgap(21),
				rigid(control),
			)
			hairline(gtx, 0, gtx.Constraints.Max.X, d.Size.Y+gtx.Dp(12), th.R.Line())
			return d
		})
	}
}

func headRow(a *App, title, ordinal string) W {
	return func(gtx C) D {
		return layout.Inset{Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D { return sectionHead(gtx, a.th, title, ordinal) })
	}
}

func (p *settingsPage) appearanceRows(a *App) []W {
	th := a.th
	look := a.look
	p.design.Labels = []string{"Lithic", "GitHub", "Material 3", "Adwaita", "Fluent"}
	p.mode.Labels = []string{"System", "Dark", "Light"}
	p.source.Labels = []string{"Automatic", "Tendril", "Matugen", "Ryoku", "Custom"}
	p.motion.Labels = []string{"System", "Full", "Subtle", "Off"}
	p.export.Kind, p.export.Label, p.export.Small = kit.PlaqueQuiet, "Export theme", true
	p.importT.Kind, p.importT.Label, p.importT.Small = kit.PlaqueQuiet, "Import theme", true
	sourceNote := "Colours come from " + look.Source + "."
	if look.Note != "" {
		sourceNote += " " + look.Note
	}
	return []W{
		headRow(a, "Appearance", "01 / 07"),
		func(gtx C) D {
			return layout.Inset{Top: 12, Bottom: 12}.Layout(gtx, func(gtx C) D {
				return col(gtx,
					rigid(func(gtx C) D { return txt(gtx, th, th.T.Row, th.R.Fg, "Interface style") }),
					vgap(5),
					rigid(func(gtx C) D {
						return para(gtx, th, th.T.Detail, th.R.Fg2, 3, "Choose the geometry, typography and default colours. Changes apply immediately.")
					}),
					vgap(12),
					rigid(func(gtx C) D {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return p.design.Layout(gtx, th)
					}),
				)
			})
		},
		func(gtx C) D { return p.schemeRow(gtx, a) },
		settingRow(a, "Mode", "System follows the desktop's light or dark preference as it changes.", func(gtx C) D { return p.mode.Layout(gtx, th) }),
		settingRow(a, "Palette", sourceNote+" Automatic uses the selected style’s palette. Lithic can also follow Ryoku or Matugen.", func(gtx C) D { return p.source.Layout(gtx, th) }),
		settingRow(a, "Accent", "The colour of selection and the one primary action. Source keeps the palette's own.", func(gtx C) D { return p.swatchRow(gtx, a) }),
		settingRow(a, "Custom accent", "Any colour as #rrggbb. Tendril adjusts its lightness so text on it stays readable.", func(gtx C) D {
			return fixedWidth(gtx, gtx.Dp(160), func(gtx C) D { return p.accent.Layout(gtx, th) })
		}),
		settingRow(a, "High contrast", "Stronger edges and text for legibility.", func(gtx C) D { return p.contrast.Layout(gtx, th) }),
		settingRow(a, "Motion", "System honours the desktop's reduced motion setting. Off removes every animation.", func(gtx C) D { return p.motion.Layout(gtx, th) }),
		settingRow(a, "Interface scale", "Applies on top of your display's scale.", func(gtx C) D { return p.scale.Layout(gtx, th) }),
		settingRow(a, "Japanese glosses", "Shows the kanji beside each page name, as Ryoku does.", func(gtx C) D { return p.gloss.Layout(gtx, th) }),
		settingRow(a, "Matugen colours", "A Matugen JSON output file. Tendril watches it and recolours when it changes.", func(gtx C) D {
			return fixedWidth(gtx, gtx.Dp(280), func(gtx C) D { return p.matugen.Layout(gtx, th) })
		}),
		settingRow(a, "Themes", "A theme file holds these appearance settings, to share or keep.", func(gtx C) D {
			if p.export.Clicked(gtx) {
				p.exportTheme(a)
			}
			if p.importT.Clicked(gtx) {
				p.importTheme(a)
			}
			return layout.Flex{}.Layout(gtx,
				rigid(func(gtx C) D { return p.importT.Layout(gtx, th) }),
				rigid(func(gtx C) D { return p.export.Layout(gtx, th) }),
			)
		}),
		func(gtx C) D { return p.preview(gtx, a) },
	}
}

// swatchRow offers the preset accents as cut squares; the chosen one is
// ringed.
func (p *settingsPage) swatchRow(gtx C, a *App) D {
	th := a.th
	var children []layout.FlexChild
	for i, ac := range accents {
		i, ac := i, ac
		children = append(children, rigid(func(gtx C) D {
			c := &p.swatches[i]
			return c.Layout(gtx, func(gtx C) D {
				s := gtx.Dp(26)
				r := image.Rect(0, 0, s, s)
				ink := a.look.Roles.Sel
				if ac.hex != "" {
					if v, err := config.ParseHex(ac.hex); err == nil {
						ink = color4{R: v[0], G: v[1], B: v[2], A: 255}
					}
				}
				in := r.Inset(gtx.Dp(4))
				fillCut(gtx, th, in, th.Cut.Token, ink)
				if strings.EqualFold(a.settings.Appearance.Accent, ac.hex) {
					strokeCut(gtx, th, r, th.Cut.Small, th.R.Fg)
				} else if c.Hovered() {
					strokeCut(gtx, th, r, th.Cut.Small, th.R.Fg3)
				}
				if ac.hex == "" {
					// the source swatch carries a diagonal to say "from the palette"
					d := gtx.Dp(2)
					fillRect(gtx, image.Rect(in.Min.X, in.Max.Y-d, in.Max.X, in.Max.Y), th.R.Fg)
				}
				return D{Size: r.Size()}
			})
		}), hgap(4))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// preview shows the palette's roles as they are now.
func (p *settingsPage) preview(gtx C, a *App) D {
	th := a.th
	roles := []struct {
		name string
		ink  color4
	}{
		{"ground", th.R.Ground}, {"stone", th.R.Stone1}, {"slab", th.R.Slab}, {"field", th.R.Field},
		{"fg", th.R.Fg}, {"fg2", th.R.Fg2}, {"sel", th.R.Sel}, {"jade", th.R.Jade},
		{"lapis", th.R.Lapis}, {"amber", th.R.Amber}, {"jasper", th.R.Jasper},
	}
	return layout.Inset{Top: 21, Bottom: 34}.Layout(gtx, func(gtx C) D {
		w := gtx.Constraints.Max.X
		cell := (w - gtx.Dp(4)*(len(roles)-1)) / len(roles)
		for i, r := range roles {
			x := i * (cell + gtx.Dp(4))
			rr := image.Rect(x, 0, x+cell, gtx.Dp(34))
			fillCut(gtx, th, rr, th.Cut.Token, r.ink)
			strokeCut(gtx, th, rr, th.Cut.Token, th.R.Line())
			_, c := lift(gtx, func(gtx C) D { return txt(gtx, th, monoStyle(th, 9, 13), th.R.Fg3, r.name) })
			place(gtx, image.Pt(x, gtx.Dp(38)), c)
			_, c = lift(gtx, func(gtx C) D { return txt(gtx, th, monoStyle(th, 9, 13), th.R.Fg3, appearance.Hex(r.ink)) })
			place(gtx, image.Pt(x, gtx.Dp(51)), c)
		}
		return D{Size: image.Pt(w, gtx.Dp(66))}
	})
}

func (p *settingsPage) exportTheme(a *App) {
	ap := a.settings.Appearance
	go func() {
		dest, err := desktop.PickSave(a.ctx, "Export theme", "tendril-theme.json")
		if errors.Is(err, desktop.ErrNoPortal) {
			dest = uniquePath(filepath.Join(downloadsDir(), "tendril-theme.json"))
		} else if err != nil || dest == "" {
			return
		}
		data, err := appearance.Export("Tendril theme", ap)
		if err == nil {
			err = os.WriteFile(dest, data, 0o644)
		}
		a.post(func() {
			if err != nil {
				a.fail(err)
				return
			}
			a.notify("Theme saved to "+tildePath(dest), "", nil)
		})
	}()
}

func (p *settingsPage) importTheme(a *App) {
	go func() {
		paths, err := desktop.PickFiles(a.ctx, "Import a theme", false)
		if err != nil || len(paths) == 0 {
			if errors.Is(err, desktop.ErrNoPortal) {
				a.post(func() { a.fail(err) })
			}
			return
		}
		data, err := os.ReadFile(paths[0])
		a.post(func() {
			if err != nil {
				a.fail(err)
				return
			}
			before := a.settings.Appearance
			next, err := appearance.Import(data, before)
			if err != nil {
				a.fail(err)
				return
			}
			a.settings.Appearance = next
			a.saveSettings()
			p.inited = false
			a.notify("Theme applied", "Undo", func() {
				a.settings.Appearance = before
				a.saveSettings()
				p.inited = false
			})
		})
	}()
}

func (p *settingsPage) accountRows(a *App) []W {
	th := a.th
	rows := []W{headRow(a, "Accounts", "02 / 07")}
	s := a.session
	if s.noCLI {
		return append(rows, func(gtx C) D { return a.signin.layout(gtx, a) })
	}
	rows = append(rows, func(gtx C) D {
		return layout.Inset{Bottom: 13}.Layout(gtx, func(gtx C) D {
			return para(gtx, th, th.T.Detail, th.R.Fg2, 0, "Tendril uses the accounts the GitHub CLI holds. Their tokens stay in gh's store and in memory while Tendril runs; Tendril never writes them anywhere.")
		})
	})
	for _, acc := range s.accounts {
		acc := acc
		rows = append(rows, func(gtx C) D {
			if p.acctUse == nil {
				p.acctUse, p.acctOut = map[string]*kit.Plaque{}, map[string]*kit.Plaque{}
			}
			use, ok := p.acctUse[acc.Login]
			if !ok {
				use, p.acctOut[acc.Login] = &kit.Plaque{}, &kit.Plaque{}
				p.acctUse[acc.Login] = use
			}
			out := p.acctOut[acc.Login]
			use.Kind, use.Label, use.Small = kit.PlaqueLine, "Use", true
			out.Kind, out.Label, out.Small = kit.PlaqueQuiet, "Sign out", true
			if use.Clicked(gtx) && acc.OK() {
				a.switchAccount(acc.Login)
			}
			if out.Clicked(gtx) {
				login := acc.Login
				a.ask("Sign "+login+" out of the GitHub CLI?",
					"gh forgets this account's token. Other tools that use gh, git included, lose access with it until you sign in again.",
					"Sign out", true, "", func() {
						a.task("logout", func(ctx context.Context) (func(), error) {
							if err := auth.Logout(ctx, login); err != nil {
								return nil, err
							}
							return func() { a.tokens.Forget(); a.loadSession() }, nil
						})
					})
			}
			current := acc.Login == s.login
			tone, word := palette.Alive, "Signed in"
			if !acc.OK() {
				tone, word = palette.Failed, "Token invalid"
			}
			if current {
				word = "In use"
			}
			return settingRow(a, acc.Login, "Scopes: "+acc.Scopes, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					rigid(claimW(th, tone, word)),
					hgap(13),
					rigid(func(gtx C) D { return out.Layout(gtx, th) }),
					rigid(func(gtx C) D {
						if current || !acc.OK() {
							return D{}
						}
						return use.Layout(gtx, th)
					}),
				)
			})(gtx)
		})
	}
	p.addAcct.Kind, p.addAcct.Label = kit.PlaqueLine, "Add an account"
	rows = append(rows, func(gtx C) D {
		if p.addAcct.Clicked(gtx) {
			a.signin.start(a)
		}
		if a.signin.device != nil || a.signin.starting {
			return layout.Inset{Top: 13}.Layout(gtx, func(gtx C) D { return a.signin.devicePanel(gtx, a) })
		}
		return layout.Inset{Top: 21}.Layout(gtx, func(gtx C) D { return p.addAcct.Layout(gtx, th) })
	})
	return rows
}

func (p *settingsPage) integrationRows(a *App) []W {
	th := a.th
	field := func(f *kit.TextField) W {
		return func(gtx C) D { return fixedWidth(gtx, gtx.Dp(300), func(gtx C) D { return f.Layout(gtx, th) }) }
	}
	return []W{
		headRow(a, "Integrations", "03 / 07"),
		settingRow(a, "Discord rich presence", "Automatically connects to Discord when enabled. Never shares repository names, branches, filenames or account details. "+a.rpc.status, func(g C) D { return p.discordToggle.Layout(g, th) }),
		settingRow(a, "CI watch", "Automatically follow GitHub Actions runs for the exact commit after a push.", func(g C) D { return p.ciToggle.Layout(g, th) }),
		settingRow(a, "Editor", "Opens repositories and files. {path} is replaced by the path; otherwise it is added at the end. Empty uses $VISUAL, $EDITOR, then a known editor.", field(&p.editor)),
		settingRow(a, "Terminal", "Opens a terminal in a repository. Empty uses $TERMINAL, then a known terminal.", field(&p.terminal)),
		settingRow(a, "Clone folder", "Where new clones go unless you choose another folder.", field(&p.cloneDir)),
		settingRow(a, "Git", "Tendril runs your installed git for every repository operation.", func(gtx C) D {
			v := p.gitVer
			if v == "" {
				v = "not found"
			}
			return txt(gtx, th, monoStyle(th, 11, 16), th.R.Fg2, v)
		}),
	}
}

func (p *settingsPage) notificationRows(a *App) []W {
	th := a.th
	return []W{
		headRow(a, "Notifications", "05 / 07"),
		settingRow(a, "Desktop notifications", "A build of yours fails, or someone asks for your review.", func(gtx C) D { return p.notify.Layout(gtx, th) }),
		settingRow(a, "While hidden", "Keep checking while Tendril's window is not focused. Off, Tendril makes no requests until you come back.", func(gtx C) D { return p.hidden.Layout(gtx, th) }),
		settingRow(a, "Check every", "How often the dashboard refreshes. Unchanged answers cost nothing against your rate limit.", func(gtx C) D { return p.refresh.Layout(gtx, th) }),
	}
}

func (p *settingsPage) storageRows(a *App) []W {
	th := a.th
	p.clearHTTP.Kind, p.clearHTTP.Label, p.clearHTTP.Small = kit.PlaqueQuiet, "Clear", true
	p.clearImg.Kind, p.clearImg.Label, p.clearImg.Small = kit.PlaqueQuiet, "Clear", true
	p.clearLogs.Kind, p.clearLogs.Label, p.clearLogs.Small = kit.PlaqueQuiet, "Clear", true
	return []W{
		headRow(a, "Storage", "06 / 07"),
		func(gtx C) D {
			return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D {
				return para(gtx, th, th.T.Detail, th.R.Fg2, 0, "Tendril keeps GitHub answers, avatars and job logs on this computer so it starts fast and works offline. They are readable only by you and hold no tokens.")
			})
		},
		settingRow(a, "GitHub answers", tildePath(filepath.Join(xdg.StateDir(), "tendril.db"))+" · at most 64 MB of cached answers, oldest first out.", func(gtx C) D {
			if p.clearHTTP.Clicked(gtx) {
				a.task("clear-cache", func(ctx context.Context) (func(), error) {
					err := a.store.CacheClear(ctx)
					return func() { a.notify("Cached answers cleared", "", nil) }, err
				})
			}
			return p.clearHTTP.Layout(gtx, th)
		}),
		settingRow(a, "Avatars", tildePath(filepath.Join(xdg.CacheDir(), "images")), func(gtx C) D {
			if p.clearImg.Clicked(gtx) {
				go func() {
					err := os.RemoveAll(filepath.Join(xdg.CacheDir(), "images"))
					a.post(func() {
						if err != nil {
							a.fail(err)
						} else {
							a.notify("Avatars cleared", "", nil)
						}
					})
				}()
			}
			return p.clearImg.Layout(gtx, th)
		}),
		settingRow(a, "Job logs", tildePath(logDir())+" · logs unused for three days are removed.", func(gtx C) D {
			if p.clearLogs.Clicked(gtx) {
				a.actions.logs.close()
				go func() {
					logview.Prune(logDir(), 0)
					a.post(func() { a.notify("Job logs cleared", "", nil) })
				}()
			}
			return p.clearLogs.Layout(gtx, th)
		}),
	}
}

func (p *settingsPage) aboutRows(a *App) []W {
	th := a.th
	return []W{
		headRow(a, "About", "07 / 07"),
		func(gtx C) D {
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					rigid(func(gtx C) D { return a.brandMark(gtx, 56) }),
					hgap(21),
					flexed(func(gtx C) D {
						return col(gtx,
							rigid(func(gtx C) D { return txt(gtx, th, th.T.Sentence, th.R.Fg, "Tendril") }),
							rigid(func(gtx C) D {
								return txt(gtx, th, monoStyle(th, 11, 16), th.R.Fg2, "version "+a.opts.Version)
							}),
						)
					}),
				)
			})
		},
		func(gtx C) D {
			return layout.Inset{Top: 21}.Layout(gtx, func(gtx C) D {
				return para(gtx, th, th.T.Body, th.R.Fg2, 0, "A native GitHub client for Linux, written in Go with Gio. Free software under the GNU General Public License, version 3. The interface is drawn with Lithic, Ryoku Hyperion's design system, used under the same licence; the symbols are Google's Material Symbols under the Apache License 2.0; the fonts are Geologica and Martian Mono under the SIL Open Font License.")
			})
		},
		func(gtx C) D {
			return layout.Inset{Top: 21}.Layout(gtx, func(gtx C) D {
				return dataSheet(gtx, a, [][2]string{
					{"settings", tildePath(config.Path())},
					{"cache", tildePath(xdg.CacheDir())},
					{"state", tildePath(xdg.StateDir())},
					{"git", p.gitVer},
					{"palette", a.look.Source},
				})
			})
		},
	}
}

var _ = fmt.Sprint
