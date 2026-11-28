package struja

import (
	"os"

	"github.com/godbus/dbus/v5"
)

const (
	logindName    = "org.freedesktop.login1"
	logindPath    = dbus.ObjectPath("/org/freedesktop/login1")
	managerIface  = "org.freedesktop.login1.Manager"
	sessionIface  = "org.freedesktop.login1.Session"
	sessionAlias  = dbus.ObjectPath("/org/freedesktop/login1/session/auto")
	userSelf      = dbus.ObjectPath("/org/freedesktop/login1/user/self")
	userIface     = "org.freedesktop.login1.User"
	backlightType = "backlight"
	ledsType      = "leds"
)

// Action is a logind power action.
type Action string

// Power actions.
const (
	Suspend              Action = "Suspend"
	Hibernate            Action = "Hibernate"
	SuspendThenHibernate Action = "SuspendThenHibernate"
	PowerOff             Action = "PowerOff"
	Reboot               Action = "Reboot"
)

// Can reports whether action is possible: "yes", "no", "challenge" (needs authorization) or "na".
func (c *Client) Can(action Action) (string, error) {
	var answer string
	err := c.object(logindName, logindPath).Call(managerIface+".Can"+string(action), 0).Store(&answer)
	return answer, serviceError(err)
}

// Do starts action; interactive allows an authorization prompt.
func (c *Client) Do(action Action, interactive bool) error {
	return serviceError(c.object(logindName, logindPath).Call(managerIface+"."+string(action), 0, interactive).Err)
}

// Inhibit blocks what ("idle", "sleep", "shutdown", "handle-lid-switch", colon separated) until the returned file is closed.
// Mode is "block" or "delay".
func (c *Client) Inhibit(what, who, why, mode string) (*os.File, error) {
	var fd dbus.UnixFD
	if err := c.object(logindName, logindPath).Call(managerIface+".Inhibit", 0, what, who, why, mode).Store(&fd); err != nil {
		return nil, serviceError(err)
	}
	return os.NewFile(uintptr(fd), "inhibit"), nil
}

// SetBacklight sets a /sys/class/backlight device of the current session's seat without root.
func (c *Client) SetBacklight(name string, brightness int) error {
	return c.setBrightness(backlightType, name, brightness)
}

// SetLED sets a /sys/class/leds device, such as a keyboard backlight, without root.
func (c *Client) SetLED(name string, brightness int) error {
	return c.setBrightness(ledsType, name, brightness)
}

// session returns the user's graphical session, or the caller's own session when there is none.
func (c *Client) session() dbus.ObjectPath {
	v, err := c.object(logindName, userSelf).GetProperty(userIface + ".Display")
	if err == nil {
		if display, ok := v.Value().([]any); ok && len(display) == 2 {
			if p, ok := display[1].(dbus.ObjectPath); ok && p != "/" && p.IsValid() {
				return p
			}
		}
	}
	return sessionAlias
}

func (c *Client) setBrightness(subsystem, name string, brightness int) error {
	return serviceError(c.object(logindName, c.session()).Call(sessionIface+".SetBrightness", 0, subsystem, name, uint32(max(brightness, 0))).Err)
}
