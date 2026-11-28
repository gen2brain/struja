package struja

import (
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	upowerName   = "org.freedesktop.UPower"
	upowerPath   = dbus.ObjectPath("/org/freedesktop/UPower")
	upowerIface  = "org.freedesktop.UPower"
	deviceIface  = "org.freedesktop.UPower.Device"
	kbdPath      = dbus.ObjectPath("/org/freedesktop/UPower/KbdBacklight")
	kbdIface     = "org.freedesktop.UPower.KbdBacklight"
	displayAlias = dbus.ObjectPath("/org/freedesktop/UPower/devices/DisplayDevice")
)

// DeviceKind is the UPower device type.
type DeviceKind uint32

// Device kinds.
const (
	KindUnknown DeviceKind = iota
	KindLinePower
	KindBattery
	KindUPS
	KindMonitor
	KindMouse
	KindKeyboard
	KindPDA
	KindPhone
	KindMediaPlayer
	KindTablet
	KindComputer
	KindGamingInput
	KindPen
	KindTouchpad
	KindModem
	KindNetwork
	KindHeadset
	KindSpeakers
	KindHeadphones
	KindVideo
	KindOtherAudio
	KindRemoteControl
	KindPrinter
	KindScanner
	KindCamera
	KindWearable
	KindToy
	KindBluetoothGeneric
)

var kindNames = [...]string{
	"Unknown", "AC adapter", "Battery", "UPS", "Monitor", "Mouse", "Keyboard", "PDA", "Phone",
	"Media player", "Tablet", "Computer", "Game controller", "Pen", "Touchpad", "Modem", "Network",
	"Headset", "Speakers", "Headphones", "Video", "Audio device", "Remote control", "Printer",
	"Scanner", "Camera", "Wearable", "Toy", "Bluetooth device",
}

// String returns the name of the kind.
func (k DeviceKind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return kindNames[0]
}

// DeviceState is the charging state.
type DeviceState uint32

// Device states.
const (
	StateUnknown DeviceState = iota
	StateCharging
	StateDischarging
	StateEmpty
	StateFullyCharged
	StatePendingCharge
	StatePendingDischarge
)

var stateNames = [...]string{"Unknown", "Charging", "Discharging", "Empty", "Fully charged", "Not charging", "Waiting to discharge"}

// String returns the name of the state.
func (s DeviceState) String() string {
	if int(s) < len(stateNames) {
		return stateNames[s]
	}
	return stateNames[0]
}

// Device is a UPower power source or consumer.
type Device struct {
	Path        dbus.ObjectPath
	NativePath  string
	Vendor      string
	Model       string
	Kind        DeviceKind
	State       DeviceState
	PowerSupply bool
	Present     bool
	Online      bool

	Percentage       float64
	Energy           float64
	EnergyFull       float64
	EnergyFullDesign float64
	EnergyRate       float64
	Voltage          float64
	Temperature      float64
	Capacity         float64
	// ChargeCycles is -1 when the battery does not report it.
	ChargeCycles int32
	TimeToEmpty  time.Duration
	TimeToFull   time.Duration
	Updated      time.Time
	IconName     string

	ChargeThresholdSupported bool
	ChargeThresholdEnabled   bool
	ChargeStartThreshold     uint32
	ChargeEndThreshold       uint32
}

// Health returns the full charge capacity as a percentage of the design capacity, 0 when unknown.
func (d Device) Health() float64 {
	if d.Capacity > 0 {
		return d.Capacity
	}
	if d.EnergyFullDesign > 0 {
		return d.EnergyFull / d.EnergyFullDesign * 100
	}
	return 0
}

func deviceFrom(path dbus.ObjectPath, m map[string]dbus.Variant) Device {
	return Device{
		Path:                     path,
		NativePath:               value[string](m, "NativePath"),
		Vendor:                   value[string](m, "Vendor"),
		Model:                    value[string](m, "Model"),
		Kind:                     DeviceKind(value[uint32](m, "Type")),
		State:                    DeviceState(value[uint32](m, "State")),
		PowerSupply:              value[bool](m, "PowerSupply"),
		Present:                  value[bool](m, "IsPresent"),
		Online:                   value[bool](m, "Online"),
		Percentage:               value[float64](m, "Percentage"),
		Energy:                   value[float64](m, "Energy"),
		EnergyFull:               value[float64](m, "EnergyFull"),
		EnergyFullDesign:         value[float64](m, "EnergyFullDesign"),
		EnergyRate:               value[float64](m, "EnergyRate"),
		Voltage:                  value[float64](m, "Voltage"),
		Temperature:              value[float64](m, "Temperature"),
		Capacity:                 value[float64](m, "Capacity"),
		ChargeCycles:             value[int32](m, "ChargeCycles"),
		TimeToEmpty:              time.Duration(value[int64](m, "TimeToEmpty")) * time.Second,
		TimeToFull:               time.Duration(value[int64](m, "TimeToFull")) * time.Second,
		Updated:                  time.Unix(int64(value[uint64](m, "UpdateTime")), 0),
		IconName:                 value[string](m, "IconName"),
		ChargeThresholdSupported: value[bool](m, "ChargeThresholdSupported"),
		ChargeThresholdEnabled:   value[bool](m, "ChargeThresholdEnabled"),
		ChargeStartThreshold:     value[uint32](m, "ChargeStartThreshold"),
		ChargeEndThreshold:       value[uint32](m, "ChargeEndThreshold"),
	}
}

// Device reads the device at path.
func (c *Client) Device(path dbus.ObjectPath) (Device, error) {
	m, err := getAll(c.object(upowerName, path), deviceIface)
	if err != nil {
		return Device{}, serviceError(err)
	}
	return deviceFrom(path, m), nil
}

// Devices reads every device UPower knows.
func (c *Client) Devices() ([]Device, error) {
	var paths []dbus.ObjectPath
	if err := c.object(upowerName, upowerPath).Call(upowerIface+".EnumerateDevices", 0).Store(&paths); err != nil {
		return nil, serviceError(err)
	}
	devices := make([]Device, 0, len(paths))
	for _, p := range paths {
		d, err := c.Device(p)
		if err != nil {
			return nil, err
		}
		devices = append(devices, d)
	}
	return devices, nil
}

// DisplayDevice reads the composite battery UPower shows for the whole system.
func (c *Client) DisplayDevice() (Device, error) {
	var path dbus.ObjectPath
	if err := c.object(upowerName, upowerPath).Call(upowerIface+".GetDisplayDevice", 0).Store(&path); err != nil {
		path = displayAlias
	}
	return c.Device(path)
}

// OnBattery reports whether the system runs on battery.
func (c *Client) OnBattery() (bool, error) {
	v, err := getProp[bool](c.object(upowerName, upowerPath), upowerIface, "OnBattery")
	return v, serviceError(err)
}

// Lid reports whether the laptop has a lid and whether it is closed.
func (c *Client) Lid() (present, closed bool, err error) {
	m, err := getAll(c.object(upowerName, upowerPath), upowerIface)
	if err != nil {
		return false, false, serviceError(err)
	}
	return value[bool](m, "LidIsPresent"), value[bool](m, "LidIsClosed"), nil
}

// CriticalAction returns what UPower does at the critical battery level: PowerOff, Hibernate or HybridSleep.
func (c *Client) CriticalAction() (string, error) {
	var action string
	err := c.object(upowerName, upowerPath).Call(upowerIface+".GetCriticalAction", 0).Store(&action)
	return action, serviceError(err)
}

// HistoryKind selects the series GetHistory returns.
type HistoryKind string

// History kinds.
const (
	HistoryCharge HistoryKind = "charge"
	HistoryRate   HistoryKind = "rate"
)

// HistoryPoint is one sample of a device history.
type HistoryPoint struct {
	Time  time.Time
	Value float64
	State DeviceState
}

// History returns at most points samples of the last span of a device, oldest first, without the empty records UPower inserts.
func (c *Client) History(path dbus.ObjectPath, kind HistoryKind, span time.Duration, points uint32) ([]HistoryPoint, error) {
	var raw []struct {
		Time  uint32
		Value float64
		State uint32
	}
	err := c.object(upowerName, path).Call(deviceIface+".GetHistory", 0, string(kind), uint32(span/time.Second), points).Store(&raw)
	if err != nil {
		return nil, serviceError(err)
	}
	out := make([]HistoryPoint, 0, len(raw))
	for i := len(raw) - 1; i >= 0; i-- {
		r := raw[i]
		if r.State == uint32(StateUnknown) && r.Value == 0 {
			continue
		}
		out = append(out, HistoryPoint{Time: time.Unix(int64(r.Time), 0), Value: r.Value, State: DeviceState(r.State)})
	}
	return out, nil
}

// EnableChargeThreshold turns the configured charge limit of a battery on or off.
func (c *Client) EnableChargeThreshold(path dbus.ObjectPath, on bool) error {
	return serviceError(c.object(upowerName, path).Call(deviceIface+".EnableChargeThreshold", 0, on).Err)
}

// KeyboardBacklight returns the keyboard backlight level and its maximum; max is 0 without one.
func (c *Client) KeyboardBacklight() (level, max int, err error) {
	obj := c.object(upowerName, kbdPath)
	var m int32
	if err := obj.Call(kbdIface+".GetMaxBrightness", 0).Store(&m); err != nil {
		return 0, 0, serviceError(err)
	}
	var l int32
	if err := obj.Call(kbdIface+".GetBrightness", 0).Store(&l); err != nil {
		return 0, 0, serviceError(err)
	}
	return int(l), int(m), nil
}

// SetKeyboardBacklight sets the keyboard backlight level.
func (c *Client) SetKeyboardBacklight(level int) error {
	return serviceError(c.object(upowerName, kbdPath).Call(kbdIface+".SetBrightness", 0, int32(level)).Err)
}
