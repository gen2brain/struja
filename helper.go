package struja

import (
	"errors"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	helperName  = "io.github.gen2brain.struja.Helper1"
	helperPath  = dbus.ObjectPath("/io/github/gen2brain/struja/Helper1")
	helperIface = helperName
)

var (
	// ErrNoHelper is returned when the root helper is not installed.
	ErrNoHelper = errors.New("struja: the helper is not installed")
	// ErrNotAuthorized is returned when polkit refuses a helper call.
	ErrNotAuthorized = errors.New("struja: not authorized")
	// ErrNotSupported is returned when the hardware lacks what a helper call needs.
	ErrNotSupported = errors.New("struja: not supported by this hardware")
	// ErrAuthenticationRequired is returned when a helper call needs a password and no polkit authentication agent runs.
	ErrAuthenticationRequired = errors.New("struja: authentication required, but no authentication agent is running")
)

func helperError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(serviceError(err), ErrNoService) {
		return ErrNoHelper
	}
	if dbusErr, ok := errors.AsType[dbus.Error](err); ok {
		switch dbusErr.Name {
		case helperIface + ".Error.NotAuthorized":
			return ErrNotAuthorized
		case helperIface + ".Error.AuthenticationRequired":
			return ErrAuthenticationRequired
		case helperIface + ".Error.NotSupported":
			return ErrNotSupported
		}
	}
	return err
}

func (c *Client) helper() dbus.BusObject {
	return c.object(helperName, helperPath)
}

// HelperVersion returns the version of the installed root helper, starting it if needed.
func (c *Client) HelperVersion() (string, error) {
	var v string
	err := c.helper().Call(helperIface+".Version", 0).Store(&v)
	return v, helperError(err)
}

// EnergyCounter is a RAPL domain counter in microjoules; it wraps around at Max.
type EnergyCounter struct {
	Name   string
	Energy uint64
	Max    uint64
}

// Energy reads the RAPL energy counters through the helper.
func (c *Client) Energy() ([]EnergyCounter, error) {
	var out []EnergyCounter
	err := c.helper().Call(helperIface+".Energy", 0).Store(&out)
	return out, helperError(err)
}

// SetChargeThresholds sets the charge start and end thresholds of a battery, such as "BAT0", through the helper.
func (c *Client) SetChargeThresholds(battery string, start, end int) error {
	return helperError(c.helper().Call(helperIface+".SetChargeThresholds", 0, battery, uint32(start), uint32(end)).Err)
}

// SetTurbo turns the processor turbo on or off through the helper.
func (c *Client) SetTurbo(on bool) error {
	return helperError(c.helper().Call(helperIface+".SetTurbo", 0, on).Err)
}

// SetFrequencyLimits sets the minimum and maximum frequency of every CPU in MHz through the helper.
func (c *Client) SetFrequencyLimits(minMHz, maxMHz int) error {
	return helperError(c.helper().Call(helperIface+".SetFrequencyLimits", 0, uint32(minMHz), uint32(maxMHz)).Err)
}

// SetFanLevel sets the ThinkPad fan level (auto, full-speed, disengaged, 0 to 7) through the helper.
func (c *Client) SetFanLevel(level string) error {
	return helperError(c.helper().Call(helperIface+".SetFanLevel", 0, level).Err)
}

// PowerMeter turns successive energy readings into watts.
type PowerMeter struct {
	last map[string]EnergyCounter
	at   time.Time
}

// Update records counters read at now and returns the average power of each domain since the previous reading.
func (m *PowerMeter) Update(counters []EnergyCounter, now time.Time) map[string]float64 {
	out := map[string]float64{}
	elapsed := now.Sub(m.at).Seconds()
	if m.last != nil && elapsed > 0 {
		for _, c := range counters {
			prev, ok := m.last[c.Name]
			if !ok {
				continue
			}
			delta := c.Energy - prev.Energy
			if c.Energy < prev.Energy {
				delta = c.Max - prev.Energy + c.Energy
			}
			out[c.Name] = float64(delta) / 1e6 / elapsed
		}
	}
	m.last = make(map[string]EnergyCounter, len(counters))
	for _, c := range counters {
		m.last[c.Name] = c
	}
	m.at = now
	return out
}

// ChargeThresholds reads the charge start and end thresholds of a battery; ok is false when it has none.
func (s Sys) ChargeThresholds(battery string) (start, end int, ok bool) {
	end, err := s.readInt("sys/class/power_supply", battery, "charge_control_end_threshold")
	if err != nil {
		return 0, 0, false
	}
	start, err = s.readInt("sys/class/power_supply", battery, "charge_control_start_threshold")
	if err != nil {
		start = 0
	}
	return start, end, true
}
