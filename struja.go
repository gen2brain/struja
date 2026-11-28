// Package struja reads and controls laptop power through the Linux desktop services: UPower for
// batteries and the keyboard backlight, power-profiles-daemon for power profiles and logind for
// the screen backlight, sleep and inhibitors. Sysfs is read for CPU frequency, load,
// temperatures and fans.
package struja

import (
	"errors"

	"github.com/godbus/dbus/v5"
)

const propertiesIface = "org.freedesktop.DBus.Properties"

// Client talks to the system services over D-Bus.
type Client struct {
	conn *dbus.Conn
}

// Connect connects to the system bus.
func Connect() (*Client, error) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	return &Client{conn: conn}, nil
}

// NewClient returns a client on an open connection.
func NewClient(conn *dbus.Conn) *Client {
	return &Client{conn: conn}
}

// Close closes the connection.
func (c *Client) Close() error {
	return c.conn.Close()
}

func (c *Client) object(dest string, path dbus.ObjectPath) dbus.BusObject {
	return c.conn.Object(dest, path)
}

func getAll(obj dbus.BusObject, iface string) (map[string]dbus.Variant, error) {
	var m map[string]dbus.Variant
	err := obj.Call(propertiesIface+".GetAll", 0, iface).Store(&m)
	return m, err
}

func getProp[T any](obj dbus.BusObject, iface, name string) (T, error) {
	var zero T
	v, err := obj.GetProperty(iface + "." + name)
	if err != nil {
		return zero, err
	}
	t, ok := v.Value().(T)
	if !ok {
		return zero, errors.New("struja: unexpected type of " + iface + "." + name)
	}
	return t, nil
}

func value[T any](m map[string]dbus.Variant, key string) T {
	var zero T
	v, ok := m[key]
	if !ok {
		return zero
	}
	t, _ := v.Value().(T)
	return t
}

// ErrNoService is returned when a service is not running on the system.
var ErrNoService = errors.New("struja: service is not available")

func serviceError(err error) error {
	if dbusErr, ok := errors.AsType[dbus.Error](err); ok {
		switch dbusErr.Name {
		case "org.freedesktop.DBus.Error.ServiceUnknown", "org.freedesktop.DBus.Error.NameHasNoOwner":
			return ErrNoService
		}
	}
	return err
}
