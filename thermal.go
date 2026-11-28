package struja

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Sensor is a hwmon temperature.
type Sensor struct {
	Chip    string
	Label   string
	Celsius float64
}

// Fan is a hwmon fan speed.
type Fan struct {
	Chip  string
	Label string
	RPM   int
}

// Sensors reads the hwmon temperatures and fans.
func (s Sys) Sensors() ([]Sensor, []Fan) {
	var temps []Sensor
	var fans []Fan
	for _, dir := range s.glob("sys/class/hwmon/hwmon*") {
		hw := filepath.Base(dir)
		chip, _ := s.read("sys/class/hwmon", hw, "name")
		for _, in := range s.glob("sys/class/hwmon", hw, "temp*_input") {
			v, err := s.readInt("sys/class/hwmon", hw, filepath.Base(in))
			if err != nil {
				continue
			}
			label := s.label(hw, strings.TrimSuffix(filepath.Base(in), "_input"))
			temps = append(temps, Sensor{Chip: chip, Label: label, Celsius: float64(v) / 1000})
		}
		for _, in := range s.glob("sys/class/hwmon", hw, "fan*_input") {
			v, err := s.readInt("sys/class/hwmon", hw, filepath.Base(in))
			if err != nil {
				continue
			}
			label := s.label(hw, strings.TrimSuffix(filepath.Base(in), "_input"))
			fans = append(fans, Fan{Chip: chip, Label: label, RPM: v})
		}
	}
	return temps, fans
}

func (s Sys) label(hw, sensor string) string {
	if l, err := s.read("sys/class/hwmon", hw, sensor+"_label"); err == nil && l != "" {
		return l
	}
	return sensor
}

// ThinkPadFan is the state of /proc/acpi/ibm/fan.
type ThinkPadFan struct {
	Enabled bool
	RPM     int
	// Level is "auto", "disengaged", "full-speed" or "0" to "7".
	Level string
	// Settable is true when thinkpad_acpi was loaded with fan_control=1.
	Settable bool
}

// ThinkPadFan reads the ThinkPad fan; ok is false on other machines.
func (s Sys) ThinkPadFan() (fan ThinkPadFan, ok bool) {
	f, err := os.Open(s.path("proc/acpi/ibm/fan"))
	if err != nil {
		return ThinkPadFan{}, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		key, val, found := strings.Cut(sc.Text(), ":")
		if !found {
			continue
		}
		val = strings.TrimSpace(val)
		switch strings.TrimSpace(key) {
		case "status":
			fan.Enabled = val == "enabled"
		case "speed":
			fan.RPM, _ = strconv.Atoi(val)
		case "level":
			fan.Level = val
		case "commands":
			if strings.HasPrefix(val, "level") {
				fan.Settable = true
			}
		}
	}
	return fan, true
}
