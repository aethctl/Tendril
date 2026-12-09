package desktop

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/url"
	"strings"

	"github.com/godbus/dbus/v5"
)

// ErrNoPortal means the desktop has no file chooser portal.
var ErrNoPortal = errors.New("no file chooser is available; type the path instead")

// PickFolder asks the desktop's file chooser for a folder.
func PickFolder(ctx context.Context, title string) (string, error) {
	paths, err := choose(ctx, "OpenFile", title, map[string]dbus.Variant{"directory": dbus.MakeVariant(true)})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// PickFiles asks the desktop's file chooser for one or more files.
func PickFiles(ctx context.Context, title string, multiple bool) ([]string, error) {
	return choose(ctx, "OpenFile", title, map[string]dbus.Variant{"multiple": dbus.MakeVariant(multiple)})
}

// PickSave asks where to save a file named name.
func PickSave(ctx context.Context, title, name string) (string, error) {
	paths, err := choose(ctx, "SaveFile", title, map[string]dbus.Variant{"current_name": dbus.MakeVariant(name)})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

func choose(ctx context.Context, method, title string, opts map[string]dbus.Variant) ([]string, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, ErrNoPortal
	}
	defer conn.Close()
	token := fmt.Sprintf("tendril%d", rand.Uint32())
	opts["handle_token"] = dbus.MakeVariant(token)
	sender := strings.ReplaceAll(strings.TrimPrefix(conn.Names()[0], ":"), ".", "_")
	expected := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" + sender + "/" + token)
	if err := conn.AddMatchSignal(dbus.WithMatchObjectPath(expected), dbus.WithMatchInterface("org.freedesktop.portal.Request"), dbus.WithMatchMember("Response")); err != nil {
		return nil, ErrNoPortal
	}
	ch := make(chan *dbus.Signal, 1)
	conn.Signal(ch)
	obj := conn.Object(portalDest, portalPath)
	var handle dbus.ObjectPath
	if err := obj.CallWithContext(ctx, "org.freedesktop.portal.FileChooser."+method, 0, "", title, opts).Store(&handle); err != nil {
		return nil, ErrNoPortal
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case sig := <-ch:
			if sig == nil || (sig.Path != handle && sig.Path != expected) || len(sig.Body) < 2 {
				continue
			}
			if code, _ := sig.Body[0].(uint32); code != 0 {
				return nil, nil // cancelled
			}
			results, _ := sig.Body[1].(map[string]dbus.Variant)
			uris, _ := results["uris"].Value().([]string)
			var paths []string
			for _, u := range uris {
				if parsed, err := url.Parse(u); err == nil && parsed.Scheme == "file" {
					paths = append(paths, parsed.Path)
				}
			}
			return paths, nil
		}
	}
}
