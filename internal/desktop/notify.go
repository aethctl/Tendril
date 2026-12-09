package desktop

import (
	"context"
	"sync"

	"github.com/godbus/dbus/v5"
)

// Notifier sends desktop notifications and reports which were clicked.
type Notifier struct {
	mu      sync.Mutex
	conn    *dbus.Conn
	actions map[uint32]func()
}

// NewNotifier connects to the notification service. It returns nil when there
// is none, and every method on a nil Notifier does nothing.
func NewNotifier(ctx context.Context) *Notifier {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil
	}
	n := &Notifier{conn: conn, actions: map[uint32]func(){}}
	_ = conn.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.Notifications"), dbus.WithMatchMember("ActionInvoked"))
	_ = conn.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.Notifications"), dbus.WithMatchMember("NotificationClosed"))
	ch := make(chan *dbus.Signal, 8)
	conn.Signal(ch)
	go func() {
		defer conn.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case sig := <-ch:
				if sig == nil || len(sig.Body) < 1 {
					continue
				}
				id, _ := sig.Body[0].(uint32)
				n.mu.Lock()
				fn := n.actions[id]
				delete(n.actions, id)
				n.mu.Unlock()
				if fn != nil && sig.Name == "org.freedesktop.Notifications.ActionInvoked" {
					fn()
				}
			}
		}
	}()
	return n
}

// Notify shows a notification. onOpen, when set, runs if the user clicks it.
func (n *Notifier) Notify(title, body string, urgent bool, onOpen func()) {
	if n == nil {
		return
	}
	var actions []string
	if onOpen != nil {
		actions = []string{"default", "Open"}
	}
	urgency := byte(1)
	if urgent {
		urgency = 2
	}
	hints := map[string]dbus.Variant{
		"urgency":       dbus.MakeVariant(urgency),
		"desktop-entry": dbus.MakeVariant("dev.tendril.Tendril"),
	}
	obj := n.conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications")
	var id uint32
	err := obj.Call("org.freedesktop.Notifications.Notify", 0, "Tendril", uint32(0), "dev.tendril.Tendril", title, body, actions, hints, int32(-1)).Store(&id)
	if err == nil && onOpen != nil {
		n.mu.Lock()
		n.actions[id] = onOpen
		n.mu.Unlock()
	}
}
