package struja

import (
	"github.com/godbus/dbus/v5"
)

var profileServices = []struct {
	name string
	path dbus.ObjectPath
}{
	{"org.freedesktop.UPower.PowerProfiles", "/org/freedesktop/UPower/PowerProfiles"},
	{"net.hadess.PowerProfiles", "/net/hadess/PowerProfiles"},
}

// Power profiles.
const (
	ProfilePowerSaver  = "power-saver"
	ProfileBalanced    = "balanced"
	ProfilePerformance = "performance"
)

// Profile is a power profile and the drivers that apply it.
type Profile struct {
	Name           string
	CPUDriver      string
	PlatformDriver string
}

// Profiles is the state of power-profiles-daemon.
type Profiles struct {
	Active string
	All    []Profile
	// Degraded names why performance is limited, such as "lap-detected" or "high-operating-temperature".
	Degraded string
}

func (c *Client) profileObject() (dbus.BusObject, string, error) {
	var last error
	for _, s := range profileServices {
		iface := s.name
		obj := c.object(s.name, s.path)
		if _, err := obj.GetProperty(iface + ".ActiveProfile"); err != nil {
			last = err
			continue
		}
		return obj, iface, nil
	}
	return nil, "", serviceError(last)
}

// Profiles reads the power profiles.
func (c *Client) Profiles() (Profiles, error) {
	obj, iface, err := c.profileObject()
	if err != nil {
		return Profiles{}, err
	}
	m, err := getAll(obj, iface)
	if err != nil {
		return Profiles{}, serviceError(err)
	}
	p := Profiles{
		Active:   value[string](m, "ActiveProfile"),
		Degraded: value[string](m, "PerformanceDegraded"),
	}
	for _, e := range value[[]map[string]dbus.Variant](m, "Profiles") {
		p.All = append(p.All, Profile{
			Name:           value[string](e, "Profile"),
			CPUDriver:      value[string](e, "CpuDriver"),
			PlatformDriver: value[string](e, "PlatformDriver"),
		})
	}
	return p, nil
}

// SetProfile switches the active power profile.
func (c *Client) SetProfile(name string) error {
	obj, iface, err := c.profileObject()
	if err != nil {
		return err
	}
	return serviceError(obj.SetProperty(iface+".ActiveProfile", dbus.MakeVariant(name)))
}
