package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/godbus/dbus/v5"
)

// Polkit actions.
const (
	actionRead   = "io.github.gen2brain.struja.read"
	actionCharge = "io.github.gen2brain.struja.charge"
	actionCPU    = "io.github.gen2brain.struja.cpu"
	actionFan    = "io.github.gen2brain.struja.fan"
)

var (
	errNotAuthorized = iface + ".Error.NotAuthorized"
	errAuthRequired  = iface + ".Error.AuthenticationRequired"
	errInvalid       = iface + ".Error.InvalidArgument"
	errNotSupported  = iface + ".Error.NotSupported"
	errFailed        = iface + ".Error.Failed"
)

func dbusError(name string, format string, a ...any) *dbus.Error {
	return dbus.NewError(name, []any{fmt.Sprintf(format, a...)})
}

func (h *helper) path(p ...string) string {
	return filepath.Join(append([]string{h.root}, p...)...)
}

func (h *helper) read(p ...string) (string, error) {
	b, err := os.ReadFile(h.path(p...))
	return strings.TrimSpace(string(b)), err
}

func (h *helper) write(value string, p ...string) *dbus.Error {
	f, err := os.OpenFile(h.path(p...), os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return dbusError(errNotSupported, "%s does not exist", filepath.Join(p...))
		}
		return dbusError(errFailed, "%v", err)
	}
	_, err = f.WriteString(value)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return dbusError(errFailed, "write %s: %v", filepath.Join(p...), err)
	}
	return nil
}

func (h *helper) authorize(sender dbus.Sender, action string) *dbus.Error {
	h.touch()
	ok, challenge, err := h.authority.check(string(sender), action)
	if err != nil {
		return dbusError(errFailed, "polkit: %v", err)
	}
	if !ok && challenge {
		return dbusError(errAuthRequired, "%s needs authentication and no authentication agent answered", action)
	}
	if !ok {
		return dbusError(errNotAuthorized, "not authorized for %s", action)
	}
	return nil
}

// Version returns the helper version.
func (h *helper) Version() (string, *dbus.Error) {
	h.touch()
	return version(), nil
}

// EnergyCounter is one RAPL domain: its name, the energy counter and the value it wraps at, in microjoules.
type EnergyCounter struct {
	Name   string
	Energy uint64
	Max    uint64
}

// Energy reads the RAPL energy counters of the top-level domains (packages and psys) and their subdomains.
func (h *helper) Energy(sender dbus.Sender) ([]EnergyCounter, *dbus.Error) {
	if err := h.authorize(sender, actionRead); err != nil {
		return nil, err
	}
	dirs, _ := filepath.Glob(h.path("sys/class/powercap/intel-rapl:*"))
	slices.Sort(dirs)
	var out []EnergyCounter
	for _, dir := range dirs {
		rel, _ := filepath.Rel(h.root, dir)
		name, err := h.read(rel, "name")
		if err != nil {
			continue
		}
		energy, err1 := h.read(rel, "energy_uj")
		maxRange, err2 := h.read(rel, "max_energy_range_uj")
		if err1 != nil || err2 != nil {
			continue
		}
		e, _ := strconv.ParseUint(energy, 10, 64)
		m, _ := strconv.ParseUint(maxRange, 10, 64)
		if parts := strings.Split(filepath.Base(dir), ":"); len(parts) > 2 {
			name = parentName(h, parts) + "/" + name
		}
		out = append(out, EnergyCounter{Name: name, Energy: e, Max: m})
	}
	if len(out) == 0 {
		return nil, dbusError(errNotSupported, "no RAPL energy counters")
	}
	return out, nil
}

func parentName(h *helper, parts []string) string {
	name, err := h.read("sys/class/powercap", strings.Join(parts[:len(parts)-1], ":"), "name")
	if err != nil {
		return strings.Join(parts[:len(parts)-1], ":")
	}
	return name
}

var batteryName = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// SetChargeThresholds sets the charge start and end thresholds of a system battery, in percent.
func (h *helper) SetChargeThresholds(sender dbus.Sender, battery string, start, end uint32) *dbus.Error {
	if err := h.authorize(sender, actionCharge); err != nil {
		return err
	}
	if !batteryName.MatchString(battery) {
		return dbusError(errInvalid, "invalid battery name %q", battery)
	}
	if typ, _ := h.read("sys/class/power_supply", battery, "type"); typ != "Battery" {
		return dbusError(errInvalid, "%s is not a battery", battery)
	}
	if scope, _ := h.read("sys/class/power_supply", battery, "scope"); scope == "Device" {
		return dbusError(errInvalid, "%s is not a system battery", battery)
	}
	if end > 100 || start >= end {
		return dbusError(errInvalid, "thresholds %d-%d out of range", start, end)
	}
	startFile := []string{"sys/class/power_supply", battery, "charge_control_start_threshold"}
	endFile := []string{"sys/class/power_supply", battery, "charge_control_end_threshold"}
	cur, _ := h.read(endFile...)
	curEnd, _ := strconv.Atoi(cur)
	_, startErr := os.Stat(h.path(startFile...))
	setStart := func() *dbus.Error {
		if startErr != nil {
			return nil
		}
		return h.write(strconv.Itoa(int(start)), startFile...)
	}
	if int(start) >= curEnd {
		if err := h.write(strconv.Itoa(int(end)), endFile...); err != nil {
			return err
		}
		return setStart()
	}
	if err := setStart(); err != nil {
		return err
	}
	return h.write(strconv.Itoa(int(end)), endFile...)
}

// SetTurbo turns the processor turbo on or off.
func (h *helper) SetTurbo(sender dbus.Sender, on bool) *dbus.Error {
	if err := h.authorize(sender, actionCPU); err != nil {
		return err
	}
	if _, err := os.Stat(h.path("sys/devices/system/cpu/intel_pstate/no_turbo")); err == nil {
		return h.write(map[bool]string{true: "0", false: "1"}[on], "sys/devices/system/cpu/intel_pstate/no_turbo")
	}
	return h.write(map[bool]string{true: "1", false: "0"}[on], "sys/devices/system/cpu/cpufreq/boost")
}

// SetFrequencyLimits sets the scaling minimum and maximum of every CPU, in MHz, clamped to what the hardware allows.
func (h *helper) SetFrequencyLimits(sender dbus.Sender, minMHz, maxMHz uint32) *dbus.Error {
	if err := h.authorize(sender, actionCPU); err != nil {
		return err
	}
	if minMHz > maxMHz {
		return dbusError(errInvalid, "minimum %d MHz above maximum %d MHz", minMHz, maxMHz)
	}
	dirs, _ := filepath.Glob(h.path("sys/devices/system/cpu/cpu[0-9]*/cpufreq"))
	if len(dirs) == 0 {
		return dbusError(errNotSupported, "no cpufreq")
	}
	for _, dir := range dirs {
		rel, _ := filepath.Rel(h.root, dir)
		khz := func(f string) int {
			v, _ := h.read(rel, f)
			n, _ := strconv.Atoi(v)
			return n
		}
		lo, hi := khz("cpuinfo_min_freq"), khz("cpuinfo_max_freq")
		newMin := min(max(int(minMHz)*1000, lo), hi)
		newMax := min(max(int(maxMHz)*1000, lo), hi)
		writes := []func() *dbus.Error{
			func() *dbus.Error { return h.write(strconv.Itoa(newMin), rel, "scaling_min_freq") },
			func() *dbus.Error { return h.write(strconv.Itoa(newMax), rel, "scaling_max_freq") },
		}
		if newMin > khz("scaling_max_freq") {
			slices.Reverse(writes)
		}
		for _, w := range writes {
			if err := w(); err != nil {
				return err
			}
		}
	}
	return nil
}

var fanLevels = []string{"auto", "full-speed", "disengaged", "0", "1", "2", "3", "4", "5", "6", "7"}

// SetFanLevel sets the ThinkPad fan level: auto, full-speed, disengaged or 0 to 7.
func (h *helper) SetFanLevel(sender dbus.Sender, level string) *dbus.Error {
	if err := h.authorize(sender, actionFan); err != nil {
		return err
	}
	if !slices.Contains(fanLevels, level) {
		return dbusError(errInvalid, "invalid fan level %q", level)
	}
	return h.write("level "+level, "proc/acpi/ibm/fan")
}
