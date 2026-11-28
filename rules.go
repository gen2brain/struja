package struja

import (
	"bufio"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Trigger is the event a rule waits for.
type Trigger string

// Triggers.
const (
	// BatteryBelow fires when the battery discharges to Value percent or less.
	BatteryBelow Trigger = "battery-below"
	// BatteryAbove fires when the battery charges to Value percent or more.
	BatteryAbove Trigger = "battery-above"
	// ACConnected fires when the AC adapter is plugged in.
	ACConnected Trigger = "ac-connected"
	// ACDisconnected fires when the AC adapter is unplugged.
	ACDisconnected Trigger = "ac-disconnected"
	// OnBatteryFor fires after Value minutes on battery.
	OnBatteryFor Trigger = "on-battery-for"
	// TemperatureAbove fires when the hottest sensor reaches Value degrees Celsius.
	TemperatureAbove Trigger = "temperature-above"
	// LidClosed fires when the lid closes.
	LidClosed Trigger = "lid-closed"
	// LidOpened fires when the lid opens.
	LidOpened Trigger = "lid-opened"
	// Resumed fires after the system wakes from sleep.
	Resumed Trigger = "resumed"
)

// Triggers lists every trigger in the order a user picks from.
var Triggers = []Trigger{BatteryBelow, BatteryAbove, ACConnected, ACDisconnected, OnBatteryFor, TemperatureAbove, LidClosed, LidOpened, Resumed}

// HasValue reports whether the trigger takes a Value.
func (t Trigger) HasValue() bool {
	switch t {
	case BatteryBelow, BatteryAbove, OnBatteryFor, TemperatureAbove:
		return true
	}
	return false
}

// Rule is a trigger and what to do when it fires.
type Rule struct {
	Name    string  `json:"name"`
	Enabled bool    `json:"enabled"`
	Trigger Trigger `json:"trigger"`
	Value   float64 `json:"value,omitzero"`

	// Notify is a notification message.
	Notify string `json:"notify,omitempty"`
	// Command runs with sh -c.
	Command string `json:"command,omitempty"`
	// Profile is a power profile to switch to.
	Profile string `json:"profile,omitempty"`
	// Brightness is a screen brightness in percent, 0 to leave it.
	Brightness int `json:"brightness,omitzero"`
	// System is the action that ends the rule: Suspend, Hibernate or PowerOff.
	System Action `json:"system,omitempty"`
}

// RuleSet is a named list of rules; one set is active at a time.
type RuleSet struct {
	Name  string `json:"name"`
	Rules []Rule `json:"rules"`
}

// PowerState is the system state rules are evaluated against.
type PowerState struct {
	Time        time.Time
	Percent     float64
	Charging    bool
	OnBattery   bool
	LidClosed   bool
	Temperature float64
	// Resumed is true for the first state after the system woke up.
	Resumed bool
}

const (
	levelHysteresis       = 1
	temperatureHysteresis = 5
)

// Engine fires each rule once per crossing of its value and arms it again after the state moves back.
// Battery levels compare the percentage rounded as it is shown.
type Engine struct {
	armed        map[int]bool
	prev         *PowerState
	onBatterySet time.Time
}

// Reset forgets the previous state, for a new rule set.
func (e *Engine) Reset() {
	e.armed = nil
	e.prev = nil
}

// Evaluate returns the indexes of the enabled rules that fire for state.
func (e *Engine) Evaluate(rules []Rule, state PowerState) []int {
	if e.armed == nil {
		e.armed = map[int]bool{}
	}
	if state.OnBattery && (e.prev == nil || !e.prev.OnBattery) {
		e.onBatterySet = state.Time
	}
	percent := math.Round(state.Percent)
	var fired []int
	for i, r := range rules {
		armed, seen := e.armed[i]
		if !seen {
			armed = true
		}
		fire := false
		level := func(in, rearm bool) {
			switch {
			case in:
				fire, armed = armed, false
			case rearm:
				armed = true
			}
		}
		switch r.Trigger {
		case BatteryBelow:
			level(state.OnBattery && !state.Charging && percent <= r.Value,
				!state.OnBattery || percent > r.Value+levelHysteresis)
		case BatteryAbove:
			level(state.Charging && percent >= r.Value,
				!state.Charging || percent < r.Value-levelHysteresis)
		case OnBatteryFor:
			level(state.OnBattery && state.Time.Sub(e.onBatterySet) >= time.Duration(r.Value*float64(time.Minute)),
				!state.OnBattery)
		case TemperatureAbove:
			level(state.Temperature >= r.Value, state.Temperature < r.Value-temperatureHysteresis)
		case ACConnected:
			fire = e.prev != nil && e.prev.OnBattery && !state.OnBattery
		case ACDisconnected:
			fire = e.prev != nil && !e.prev.OnBattery && state.OnBattery
		case LidClosed:
			fire = e.prev != nil && !e.prev.LidClosed && state.LidClosed
		case LidOpened:
			fire = e.prev != nil && e.prev.LidClosed && !state.LidClosed
		case Resumed:
			fire = state.Resumed
		}
		e.armed[i] = armed
		if fire && r.Enabled {
			fired = append(fired, i)
		}
	}
	prev := state
	e.prev = &prev
	return fired
}

// UPowerPolicy holds the battery levels and the critical action UPower is configured with.
type UPowerPolicy struct {
	UsePercentage bool
	Low           float64
	Critical      float64
	Action        float64
	// CriticalAction is PowerOff, Hibernate, HybridSleep, Suspend or Auto.
	CriticalAction string
}

// UPowerPolicy reads /etc/UPower/UPower.conf and its UPower.d drop-ins.
func (s Sys) UPowerPolicy() (UPowerPolicy, error) {
	p := UPowerPolicy{UsePercentage: true, Low: 20, Critical: 5, Action: 2, CriticalAction: "HybridSleep"}
	files := []string{s.path("etc/UPower/UPower.conf")}
	dropins, _ := filepath.Glob(s.path("etc/UPower/UPower.d/*.conf"))
	slices.Sort(dropins)
	files = append(files, dropins...)
	read := false
	for _, name := range files {
		f, err := os.Open(name)
		if err != nil {
			continue
		}
		read = true
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			key, value, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
			if !ok || strings.HasPrefix(key, "#") {
				continue
			}
			value = strings.TrimSpace(value)
			number, _ := strconv.ParseFloat(value, 64)
			switch strings.TrimSpace(key) {
			case "UsePercentageForPolicy":
				p.UsePercentage = value == "true"
			case "PercentageLow":
				p.Low = number
			case "PercentageCritical":
				p.Critical = number
			case "PercentageAction":
				p.Action = number
			case "CriticalPowerAction":
				p.CriticalAction = value
			}
		}
		f.Close()
	}
	if !read {
		return p, os.ErrNotExist
	}
	return p, nil
}
