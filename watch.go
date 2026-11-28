package struja

import (
	"context"
	"strings"

	"github.com/godbus/dbus/v5"
)

// EventKind says what changed.
type EventKind int

// Event kinds.
const (
	// EventDevice is a property change of a UPower device; Path names it.
	EventDevice EventKind = iota
	// EventDevices is a device added or removed.
	EventDevices
	// EventPower is a change of OnBattery or the lid.
	EventPower
	// EventProfile is a power profile change.
	EventProfile
	// EventKeyboard is a keyboard backlight change.
	EventKeyboard
	// EventSleep is the system going to sleep (Sleeping true) or waking up.
	EventSleep
)

// Event is a change reported by one of the services.
type Event struct {
	Kind     EventKind
	Path     dbus.ObjectPath
	Sleeping bool
}

// Watch reports changes until ctx is done; the channel is closed then.
func (c *Client) Watch(ctx context.Context) (<-chan Event, error) {
	matches := [][]dbus.MatchOption{
		{dbus.WithMatchSender(upowerName), dbus.WithMatchInterface(propertiesIface), dbus.WithMatchMember("PropertiesChanged"), dbus.WithMatchPathNamespace(upowerPath)},
		{dbus.WithMatchSender(upowerName), dbus.WithMatchInterface(upowerIface)},
		{dbus.WithMatchSender(upowerName), dbus.WithMatchInterface(kbdIface)},
		{dbus.WithMatchSender(logindName), dbus.WithMatchInterface(managerIface), dbus.WithMatchMember("PrepareForSleep")},
	}
	for _, s := range profileServices {
		matches = append(matches, []dbus.MatchOption{dbus.WithMatchSender(s.name), dbus.WithMatchInterface(propertiesIface), dbus.WithMatchMember("PropertiesChanged")})
	}
	for _, m := range matches {
		if err := c.conn.AddMatchSignalContext(ctx, m...); err != nil {
			return nil, err
		}
	}

	signals := make(chan *dbus.Signal, 32)
	c.conn.Signal(signals)
	out := make(chan Event, 32)
	go func() {
		defer close(out)
		defer c.conn.RemoveSignal(signals)
		for {
			select {
			case <-ctx.Done():
				return
			case s, ok := <-signals:
				if !ok {
					return
				}
				if e, ok := eventFrom(s); ok {
					select {
					case out <- e:
					case <-ctx.Done():
						return
					}
				}
			}
		}
	}()
	return out, nil
}

func eventFrom(s *dbus.Signal) (Event, bool) {
	iface, member, _ := cutLast(s.Name)
	switch {
	case iface == propertiesIface && member == "PropertiesChanged":
		changed := ""
		if len(s.Body) > 0 {
			changed, _ = s.Body[0].(string)
		}
		switch {
		case changed == deviceIface:
			return Event{Kind: EventDevice, Path: s.Path}, true
		case changed == upowerIface:
			return Event{Kind: EventPower, Path: s.Path}, true
		case strings.HasSuffix(changed, ".PowerProfiles"):
			return Event{Kind: EventProfile, Path: s.Path}, true
		}
	case iface == upowerIface && (member == "DeviceAdded" || member == "DeviceRemoved"):
		return Event{Kind: EventDevices, Path: s.Path}, true
	case iface == kbdIface:
		return Event{Kind: EventKeyboard, Path: s.Path}, true
	case iface == managerIface && member == "PrepareForSleep":
		sleeping := false
		if len(s.Body) > 0 {
			sleeping, _ = s.Body[0].(bool)
		}
		return Event{Kind: EventSleep, Sleeping: sleeping}, true
	}
	return Event{}, false
}

func cutLast(name string) (string, string, bool) {
	i := strings.LastIndexByte(name, '.')
	if i < 0 {
		return "", name, false
	}
	return name[:i], name[i+1:], true
}
