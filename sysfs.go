package struja

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Sys reads the kernel's sysfs and procfs under Root.
type Sys struct {
	Root string
}

// Host is the running system.
var Host = Sys{Root: "/"}

func (s Sys) path(p ...string) string {
	return filepath.Join(append([]string{s.Root}, p...)...)
}

func (s Sys) read(p ...string) (string, error) {
	b, err := os.ReadFile(s.path(p...))
	return strings.TrimSpace(string(b)), err
}

func (s Sys) readInt(p ...string) (int, error) {
	v, err := s.read(p...)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(v)
}

func (s Sys) glob(pattern ...string) []string {
	m, _ := filepath.Glob(s.path(pattern...))
	return m
}

// Backlight is a /sys/class/backlight device.
type Backlight struct {
	Name       string
	Type       string
	Brightness int
	Max        int
}

// Percent returns the brightness as a percentage of the maximum.
func (b Backlight) Percent() float64 {
	if b.Max <= 0 {
		return 0
	}
	return float64(b.Brightness) / float64(b.Max) * 100
}

var backlightOrder = map[string]int{"firmware": 0, "platform": 1, "raw": 2}

// Backlights lists the screen backlights, the one to control first: firmware, then platform, then raw.
func (s Sys) Backlights() ([]Backlight, error) {
	var out []Backlight
	for _, dir := range s.glob("sys/class/backlight/*") {
		name := filepath.Base(dir)
		b := Backlight{Name: name}
		b.Type, _ = s.read("sys/class/backlight", name, "type")
		var err error
		if b.Brightness, err = s.readInt("sys/class/backlight", name, "brightness"); err != nil {
			return nil, err
		}
		if b.Max, err = s.readInt("sys/class/backlight", name, "max_brightness"); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	slices.SortStableFunc(out, func(a, b Backlight) int {
		return cmp.Compare(backlightOrder[a.Type], backlightOrder[b.Type])
	})
	return out, nil
}

// Peripheral is the battery of a device such as a mouse, keyboard or phone, as the kernel reports it.
type Peripheral struct {
	Name         string
	Model        string
	Manufacturer string
	// Capacity is the charge in percent, -1 when the device reports a level only.
	Capacity int
	Level    string
	Status   string
}

// Peripherals lists the batteries of attached devices (power supplies with scope Device) that report a charge.
func (s Sys) Peripherals() []Peripheral {
	var out []Peripheral
	for _, dir := range s.glob("sys/class/power_supply/*") {
		name := filepath.Base(dir)
		read := func(f string) string {
			v, _ := s.read("sys/class/power_supply", name, f)
			return v
		}
		if read("scope") != "Device" || read("type") != "Battery" {
			continue
		}
		p := Peripheral{Name: name, Model: read("model_name"), Manufacturer: read("manufacturer"), Level: read("capacity_level"), Status: read("status"), Capacity: -1}
		if v, err := strconv.Atoi(read("capacity")); err == nil {
			p.Capacity = v
		}
		if p.Capacity < 0 && p.Level == "" {
			continue
		}
		out = append(out, p)
	}
	return out
}
