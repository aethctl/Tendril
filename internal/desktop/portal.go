// Package desktop integrates Tendril with the Linux desktop through freedesktop
// standards: the settings portal for light or dark, accent and reduced
// motion; notifications; and opening links, folders, editors and terminals.
package desktop

import (
	"context"
	"image/color"
	"os"
	"os/exec"
	"strings"

	"github.com/aethctl/tendril/internal/appearance"
	"github.com/godbus/dbus/v5"
)

const (
	portalDest = "org.freedesktop.portal.Desktop"
	portalPath = "/org/freedesktop/portal/desktop"
	settingsIf = "org.freedesktop.portal.Settings"
)

func readSetting(conn *dbus.Conn, ns, key string) (dbus.Variant, bool) {
	obj := conn.Object(portalDest, portalPath)
	var v dbus.Variant
	if err := obj.Call(settingsIf+".ReadOne", 0, ns, key).Store(&v); err == nil {
		return v, true
	}
	// older portals only have Read, which wraps the value once more
	if err := obj.Call(settingsIf+".Read", 0, ns, key).Store(&v); err == nil {
		if inner, ok := v.Value().(dbus.Variant); ok {
			return inner, true
		}
		return v, true
	}
	return dbus.Variant{}, false
}

// ReadSystem asks the desktop for its colour scheme, accent and animation
// preference. Anything it cannot learn is left nil.
func ReadSystem() appearance.System {
	var sys appearance.System
	conn, err := dbus.SessionBus()
	if err == nil {
		if v, ok := readSetting(conn, "org.freedesktop.appearance", "color-scheme"); ok {
			if n, ok := v.Value().(uint32); ok && n != 0 {
				dark := n == 1
				sys.Dark = &dark
			}
		}
		if v, ok := readSetting(conn, "org.freedesktop.appearance", "accent-color"); ok {
			sys.Accent = accentFrom(v)
		}
		if v, ok := readSetting(conn, "org.gnome.desktop.interface", "enable-animations"); ok {
			if on, ok := v.Value().(bool); ok {
				reduce := !on
				sys.Reduce = &reduce
			}
		}
	}
	if sys.Dark == nil {
		sys.Dark = gsettingsDark()
	}
	return sys
}

func accentFrom(v dbus.Variant) *color.NRGBA {
	var rgb []float64
	switch t := v.Value().(type) {
	case []interface{}:
		for _, x := range t {
			if f, ok := x.(float64); ok {
				rgb = append(rgb, f)
			}
		}
	case []float64:
		rgb = t
	}
	if len(rgb) != 3 {
		return nil
	}
	for _, f := range rgb {
		if f < 0 || f > 1 {
			return nil // out of range means "no accent"
		}
	}
	return &color.NRGBA{R: uint8(rgb[0]*255 + 0.5), G: uint8(rgb[1]*255 + 0.5), B: uint8(rgb[2]*255 + 0.5), A: 255}
}

// gsettingsDark is a fallback for desktops without the settings portal.
func gsettingsDark() *bool {
	if strings.HasSuffix(os.Getenv("GTK_THEME"), ":dark") {
		t := true
		return &t
	}
	out, err := exec.Command("gsettings", "get", "org.gnome.desktop.interface", "color-scheme").Output()
	if err != nil {
		return nil
	}
	s := strings.Trim(strings.TrimSpace(string(out)), "'")
	switch s {
	case "prefer-dark":
		t := true
		return &t
	case "prefer-light":
		f := false
		return &f
	}
	return nil
}

// WatchSystem calls fn whenever the portal reports a relevant change, until
// ctx ends. It returns at once when there is no session bus.
func WatchSystem(ctx context.Context, fn func(appearance.System)) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return
	}
	defer conn.Close()
	if err := conn.AddMatchSignal(dbus.WithMatchInterface(settingsIf), dbus.WithMatchMember("SettingChanged")); err != nil {
		return
	}
	ch := make(chan *dbus.Signal, 8)
	conn.Signal(ch)
	for {
		select {
		case <-ctx.Done():
			return
		case sig := <-ch:
			if sig == nil || len(sig.Body) < 2 {
				continue
			}
			ns, _ := sig.Body[0].(string)
			if ns == "org.freedesktop.appearance" || ns == "org.gnome.desktop.interface" {
				fn(ReadSystem())
			}
		}
	}
}
