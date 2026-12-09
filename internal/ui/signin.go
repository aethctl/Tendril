package ui

import (
	"context"
	"os"
	"strings"
	"time"

	"gioui.org/layout"

	"github.com/aethctl/tendril/internal/auth"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

// signinPage brings someone from nothing to signed in: install gh if it is
// missing, then GitHub's device flow through gh, which keeps the token.
type signinPage struct {
	device   *auth.Device
	starting bool
	err      string
	begin    kit.Plaque
	openWeb  kit.Plaque
	copyCode kit.Plaque
	cancel   kit.Plaque
	recheck  kit.Plaque
	stop     context.CancelFunc
}

// start runs gh's device flow. gh prints a one-time code; the user enters
// it on github.com; gh stores the token in its own keyring-backed store.
func (s *signinPage) start(a *App) {
	if s.starting || s.device != nil {
		return
	}
	s.starting, s.err = true, ""
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Minute)
	s.stop = cancel
	go func() {
		d, err := auth.StartDevice(ctx)
		a.post(func() {
			s.starting = false
			if err != nil {
				cancel()
				s.err = sentence(err.Error())
				return
			}
			s.device = d
		})
		if err != nil {
			return
		}
		err = d.Wait(ctx)
		a.post(func() {
			cancel()
			s.device = nil
			if err != nil {
				if ctx.Err() == nil {
					s.err = sentence(err.Error())
				}
				return
			}
			a.notify("Signed in to GitHub", "", nil)
			a.settings.Account = ""
			a.loadSession()
		})
	}()
}

func (s *signinPage) abort() {
	if s.stop != nil {
		s.stop()
	}
	s.device, s.starting = nil, false
}

func (s *signinPage) layout(gtx C, a *App) D {
	th := a.th
	sess := a.session
	return layout.Center.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(560))
		return col(gtx,
			rigid(func(gtx C) D { return a.brandMark(gtx, 48) }),
			vgap(21),
			rigid(func(gtx C) D {
				title := "Sign in to GitHub"
				switch {
				case sess.noCLI:
					title = "Tendril needs the GitHub CLI"
				case sess.expired:
					title = "Your GitHub sign-in expired"
				}
				return txt(gtx, th, sized(th.T.Sentence, 28, 36), th.R.Fg, title)
			}),
			vgap(8),
			rigid(func(gtx C) D {
				body := "Tendril signs in through the GitHub CLI, so your token stays in gh's store and is never written by Tendril. It asks for gh's usual access plus workflow, to re-run Actions, and notifications, to read your inbox."
				switch {
				case sess.noCLI:
					body = "Tendril uses gh for signing in and for git's access to private repositories. Install it with your package manager, then check again."
				case sess.expired:
					body = "GitHub no longer accepts the token gh holds for " + sess.login + ". It may have been revoked or expired. Sign in again to continue; nothing else is lost."
				case sess.err != nil:
					body = "gh reported a problem: " + sentence(sess.err.Error())
				}
				return para(gtx, th, th.T.Body, th.R.Fg2, 0, body)
			}),
			vgap(21),
			rigid(func(gtx C) D {
				if sess.noCLI {
					return s.installHelp(gtx, a)
				}
				if s.device != nil || s.starting {
					return s.devicePanel(gtx, a)
				}
				s.begin.Kind, s.begin.Label = kit.PlaqueGold, "Sign in with GitHub"
				if s.begin.Clicked(gtx) {
					s.start(a)
				}
				return s.begin.Layout(gtx, th)
			}),
			rigid(func(gtx C) D {
				if s.err == "" {
					return D{}
				}
				return layout.Inset{Top: 13}.Layout(gtx, func(gtx C) D { return para(gtx, th, th.T.Detail, th.R.Jasper, 0, s.err) })
			}),
		)
	})
}

// devicePanel shows the one-time code and where to enter it.
func (s *signinPage) devicePanel(gtx C, a *App) D {
	th := a.th
	if s.device == nil {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			rigid(func(gtx C) D { w := kit.Working{Active: true, Size: 20}; return w.Layout(gtx, th) }),
			hgap(13),
			rigid(func(gtx C) D { return txt(gtx, th, th.T.Detail, th.R.Fg2, "Asking GitHub for a code") }),
		)
	}
	d := s.device
	s.openWeb.Kind, s.openWeb.Label = kit.PlaqueGold, "Open github.com"
	s.copyCode.Kind, s.copyCode.Label = kit.PlaqueQuiet, "Copy code"
	s.cancel.Kind, s.cancel.Label = kit.PlaqueQuiet, "Cancel"
	if s.openWeb.Clicked(gtx) {
		openURL(a, d.URL)
	}
	if s.copyCode.Clicked(gtx) {
		copyText(gtx, d.Code)
		a.notify("Code copied", "", nil)
	}
	if s.cancel.Clicked(gtx) {
		s.abort()
	}
	return kit.TonedSlabContent(gtx, th, palette.Becoming, func(gtx C) D {
		return col(gtx,
			rigid(func(gtx C) D { return caps(gtx, th, th.T.MonoSm, th.R.Fg2, 1.2, "Your one-time code") }),
			vgap(8),
			rigid(func(gtx C) D { return kit.LayoutTracked(gtx, th, monoStyle(th, 34, 44), th.R.Fg, 0.2, d.Code) }),
			vgap(8),
			rigid(func(gtx C) D {
				return para(gtx, th, th.T.Detail, th.R.Fg2, 0, "Enter it at "+strings.TrimPrefix(d.URL, "https://")+". This page continues by itself once GitHub confirms.")
			}),
			vgap(13),
			rigid(func(gtx C) D {
				return layout.Flex{}.Layout(gtx,
					rigid(func(gtx C) D { return s.openWeb.Layout(gtx, th) }),
					hgap(4),
					rigid(func(gtx C) D { return s.copyCode.Layout(gtx, th) }),
					hgap(4),
					rigid(func(gtx C) D { return s.cancel.Layout(gtx, th) }),
				)
			}),
		)
	})
}

// installHelp names the package for the distribution Tendril runs on.
func (s *signinPage) installHelp(gtx C, a *App) D {
	th := a.th
	cmd := installCommand()
	s.recheck.Kind, s.recheck.Label = kit.PlaqueGold, "Check again"
	s.copyCode.Kind, s.copyCode.Label = kit.PlaqueQuiet, "Copy command"
	if s.recheck.Clicked(gtx) {
		a.loadSession()
	}
	if s.copyCode.Clicked(gtx) {
		copyText(gtx, cmd)
		a.notify("Command copied", "", nil)
	}
	return col(gtx,
		rigid(func(gtx C) D {
			return kit.TonedSlabContent(gtx, th, palette.Idle, func(gtx C) D {
				return txt(gtx, th, monoStyle(th, 13, 20), th.R.Fg, cmd)
			})
		}),
		vgap(13),
		rigid(func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				rigid(func(gtx C) D { return s.recheck.Layout(gtx, th) }),
				hgap(4),
				rigid(func(gtx C) D { return s.copyCode.Layout(gtx, th) }),
			)
		}),
	)
}

// installCommand reads /etc/os-release for the right package command.
func installCommand() string {
	data, _ := os.ReadFile("/etc/os-release")
	id := strings.ToLower(string(data))
	has := func(s string) bool {
		return strings.Contains(id, "id="+s) || strings.Contains(id, "id_like="+s) || strings.Contains(id, "id_like=\""+s) || strings.Contains(id, " "+s)
	}
	switch {
	case has("nixos"):
		return "nix profile install nixpkgs#gh   # or add gh to environment.systemPackages"
	case has("arch"):
		return "sudo pacman -S github-cli"
	case has("fedora"):
		return "sudo dnf install gh"
	case has("debian"), has("ubuntu"):
		return "sudo apt install gh"
	case has("opensuse"), has("suse"):
		return "sudo zypper install gh"
	}
	return "Install gh from https://cli.github.com"
}
