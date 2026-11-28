package struja

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
)

var testSys = Sys{Root: "testdata/sys"}

func TestBacklights(t *testing.T) {
	bl, err := testSys.Backlights()
	if err != nil {
		t.Fatal(err)
	}
	if len(bl) != 1 || bl[0].Name != "intel_backlight" || bl[0].Type != "raw" || bl[0].Max != 19393 || bl[0].Percent() != 100 {
		t.Errorf("backlights = %+v", bl)
	}
}

func TestPeripherals(t *testing.T) {
	p := testSys.Peripherals()
	names := make([]string, 0, len(p))
	for _, d := range p {
		names = append(names, d.Name)
	}
	if len(p) != 1 || p[0].Name != "hidpp_battery_0" || p[0].Capacity != 55 || p[0].Model != "MX Master 3" {
		t.Errorf("peripherals = %+v", names)
	}
}

func TestFrequency(t *testing.T) {
	f, err := testSys.Frequency()
	if err != nil {
		t.Fatal(err)
	}
	if f.Driver != "intel_pstate" || len(f.CPUs) != 8 || f.Turbo == nil || !*f.Turbo {
		t.Fatalf("frequency = %+v", f)
	}
	c := f.CPUs[0]
	if c.Cur <= 0 || c.HWMax < c.HWMin || c.Governor == "" || c.EPP == "" {
		t.Errorf("cpu0 = %+v", c)
	}
	if !slices.Contains(f.Governors, "powersave") || !slices.Contains(f.EPPs, "balance_power") {
		t.Errorf("governors %v, EPPs %v", f.Governors, f.EPPs)
	}
}

func TestParseCPUList(t *testing.T) {
	if got := parseCPUList("0-3,5,7-8\n"); !slices.Equal(got, []int{0, 1, 2, 3, 5, 7, 8}) {
		t.Errorf("got %v", got)
	}
}

func TestLoad(t *testing.T) {
	times, err := testSys.CPUTimes()
	if err != nil {
		t.Fatal(err)
	}
	if len(times) != 9 || times[0].ID != -1 || times[8].ID != 7 {
		t.Fatalf("times = %+v", times)
	}
	later := slices.Clone(times)
	later[0].Busy += 30
	later[0].Idle += 70
	later[1].Busy += 100
	load := Load(times, later)
	if load[-1] != 30 || load[0] != 100 {
		t.Errorf("load = %v", load)
	}
	if _, ok := load[1]; ok {
		t.Errorf("unchanged CPU has a load: %v", load)
	}
}

func TestSensors(t *testing.T) {
	temps, fans := testSys.Sensors()
	var package0 bool
	for _, s := range temps {
		if s.Chip == "coretemp" && s.Label == "Package id 0" && s.Celsius > 0 {
			package0 = true
		}
	}
	if !package0 {
		t.Errorf("temps = %+v", temps)
	}
	if len(fans) == 0 || fans[0].Chip != "thinkpad" {
		t.Errorf("fans = %+v", fans)
	}
	fan, ok := testSys.ThinkPadFan()
	if !ok || !fan.Enabled || fan.Level != "auto" || fan.RPM <= 0 {
		t.Errorf("thinkpad fan = %+v %v", fan, ok)
	}
}

// testBus starts a private message bus and returns a server and a client connection to it.
func testBus(t *testing.T) (server, client *dbus.Conn) {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("dbus-daemon is not installed")
	}
	cmd := exec.Command("dbus-daemon", "--session", "--nofork", "--print-address=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	addr, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	connect := func() *dbus.Conn {
		c, err := dbus.Connect(strings.TrimSpace(addr))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	return connect(), connect()
}

type fakeUPower struct{ devices []dbus.ObjectPath }

func (f *fakeUPower) EnumerateDevices() ([]dbus.ObjectPath, *dbus.Error) { return f.devices, nil }
func (f *fakeUPower) GetDisplayDevice() (dbus.ObjectPath, *dbus.Error) {
	return "/org/freedesktop/UPower/devices/DisplayDevice", nil
}
func (f *fakeUPower) GetCriticalAction() (string, *dbus.Error) { return "HybridSleep", nil }

type historyPoint struct {
	Time  uint32
	Value float64
	State uint32
}

type fakeBattery struct {
	props     *prop.Properties
	threshold bool
}

func (f *fakeBattery) GetHistory(kind string, span, resolution uint32) ([]historyPoint, *dbus.Error) {
	if kind != "charge" || span != 3600 || resolution != 3 {
		return nil, dbus.MakeFailedError(os.ErrInvalid)
	}
	return []historyPoint{{3000, 80, 2}, {2500, 0, 0}, {2000, 85, 2}, {1000, 90, 2}}, nil
}

func (f *fakeBattery) EnableChargeThreshold(on bool) *dbus.Error {
	f.threshold = on
	f.props.SetMust(deviceIface, "ChargeThresholdEnabled", on)
	return nil
}

type fakeKeyboard struct {
	conn  *dbus.Conn
	level int32
}

func (f *fakeKeyboard) GetBrightness() (int32, *dbus.Error)    { return f.level, nil }
func (f *fakeKeyboard) GetMaxBrightness() (int32, *dbus.Error) { return 2, nil }
func (f *fakeKeyboard) SetBrightness(v int32) *dbus.Error {
	f.level = v
	f.conn.Emit(kbdPath, kbdIface+".BrightnessChanged", v)
	return nil
}

type fakeManager struct{ suspended bool }

func (f *fakeManager) CanSuspend() (string, *dbus.Error)   { return "yes", nil }
func (f *fakeManager) CanHibernate() (string, *dbus.Error) { return "na", nil }
func (f *fakeManager) Suspend(interactive bool) *dbus.Error {
	f.suspended = true
	return nil
}
func (f *fakeManager) Inhibit(what, who, why, mode string) (dbus.UnixFD, *dbus.Error) {
	r, w, err := os.Pipe()
	if err != nil {
		return 0, dbus.MakeFailedError(err)
	}
	w.Close()
	return dbus.UnixFD(r.Fd()), nil
}

type fakeSession struct{ calls []string }

func (f *fakeSession) SetBrightness(subsystem, name string, value uint32) *dbus.Error {
	f.calls = append(f.calls, subsystem+"/"+name+"="+strconv.FormatUint(uint64(value), 10))
	return nil
}

type fakes struct {
	battery  *fakeBattery
	keyboard *fakeKeyboard
	manager  *fakeManager
	session  *fakeSession
	profiles *prop.Properties
	server   *dbus.Conn
}

const batteryPath = dbus.ObjectPath("/org/freedesktop/UPower/devices/battery_BAT0")

func startFakes(t *testing.T, server *dbus.Conn) *fakes {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{upowerName, "org.freedesktop.UPower.PowerProfiles", logindName} {
		reply, err := server.RequestName(name, dbus.NameFlagDoNotQueue)
		if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
			t.Fatalf("request %s: %v %v", name, reply, err)
		}
	}
	f := &fakes{server: server}

	must(server.Export(&fakeUPower{devices: []dbus.ObjectPath{batteryPath, "/org/freedesktop/UPower/devices/line_power_AC"}}, upowerPath, upowerIface))
	_, err := prop.Export(server, upowerPath, prop.Map{upowerIface: {
		"OnBattery":    {Value: true, Emit: prop.EmitTrue},
		"LidIsPresent": {Value: true, Emit: prop.EmitTrue},
		"LidIsClosed":  {Value: false, Emit: prop.EmitTrue},
	}})
	must(err)

	battery := map[string]*prop.Prop{
		"NativePath": {Value: "BAT0"}, "Vendor": {Value: "Sunwoda"}, "Model": {Value: "5B10W51816"},
		"Type": {Value: uint32(2)}, "State": {Value: uint32(2)}, "PowerSupply": {Value: true}, "IsPresent": {Value: true},
		"Percentage": {Value: 96.0, Emit: prop.EmitTrue}, "Energy": {Value: 40.58}, "EnergyFull": {Value: 42.1}, "EnergyFullDesign": {Value: 57.0},
		"EnergyRate": {Value: 7.5}, "Voltage": {Value: 16.326}, "Capacity": {Value: 73.8596}, "ChargeCycles": {Value: int32(389)},
		"TimeToEmpty": {Value: int64(19476)}, "TimeToFull": {Value: int64(0)}, "UpdateTime": {Value: uint64(1795860422)},
		"IconName": {Value: "battery-full-symbolic"}, "ChargeThresholdSupported": {Value: true},
		"ChargeThresholdEnabled": {Value: false, Emit: prop.EmitTrue}, "ChargeStartThreshold": {Value: uint32(75)}, "ChargeEndThreshold": {Value: uint32(80)},
	}
	props, err := prop.Export(server, batteryPath, prop.Map{deviceIface: battery})
	must(err)
	f.battery = &fakeBattery{props: props}
	must(server.Export(f.battery, batteryPath, deviceIface))
	_, err = prop.Export(server, "/org/freedesktop/UPower/devices/line_power_AC", prop.Map{deviceIface: {
		"NativePath": {Value: "AC"}, "Type": {Value: uint32(1)}, "Online": {Value: false}, "PowerSupply": {Value: true},
	}})
	must(err)
	_, err = prop.Export(server, displayAlias, prop.Map{deviceIface: battery})
	must(err)

	f.keyboard = &fakeKeyboard{conn: server, level: 1}
	must(server.Export(f.keyboard, kbdPath, kbdIface))

	profile := func(name string) map[string]dbus.Variant {
		return map[string]dbus.Variant{"Profile": dbus.MakeVariant(name), "CpuDriver": dbus.MakeVariant("intel_pstate"), "PlatformDriver": dbus.MakeVariant("platform_profile")}
	}
	f.profiles, err = prop.Export(server, "/org/freedesktop/UPower/PowerProfiles", prop.Map{"org.freedesktop.UPower.PowerProfiles": {
		"ActiveProfile":       {Value: "balanced", Writable: true, Emit: prop.EmitTrue},
		"Profiles":            {Value: []map[string]dbus.Variant{profile(ProfilePowerSaver), profile(ProfileBalanced), profile(ProfilePerformance)}},
		"PerformanceDegraded": {Value: ""},
	}})
	must(err)

	f.manager = &fakeManager{}
	must(server.Export(f.manager, logindPath, managerIface))
	f.session = &fakeSession{}
	graphical := dbus.ObjectPath("/org/freedesktop/login1/session/_37")
	must(server.Export(f.session, graphical, sessionIface))
	_, err = prop.Export(server, userSelf, prop.Map{userIface: {
		"Display": {Value: struct {
			ID   string
			Path dbus.ObjectPath
		}{"7", graphical}},
	}})
	must(err)
	return f
}

func TestServices(t *testing.T) {
	server, conn := testBus(t)
	f := startFakes(t, server)
	c := NewClient(conn)

	devices, err := c.Devices()
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 2 {
		t.Fatalf("devices = %+v", devices)
	}
	b := devices[0]
	if b.Kind != KindBattery || b.State != StateDischarging || b.Percentage != 96 || b.ChargeCycles != 389 ||
		b.TimeToEmpty != 19476*time.Second || b.ChargeEndThreshold != 80 || b.Health() < 73 || b.Health() > 74 {
		t.Errorf("battery = %+v", b)
	}
	if devices[1].Kind != KindLinePower || devices[1].Kind.String() != "AC adapter" {
		t.Errorf("ac = %+v", devices[1])
	}
	if d, err := c.DisplayDevice(); err != nil || d.Percentage != 96 {
		t.Errorf("display device = %+v, %v", d, err)
	}
	if on, err := c.OnBattery(); err != nil || !on {
		t.Errorf("on battery = %v, %v", on, err)
	}
	if present, closed, err := c.Lid(); err != nil || !present || closed {
		t.Errorf("lid = %v %v %v", present, closed, err)
	}
	if a, err := c.CriticalAction(); err != nil || a != "HybridSleep" {
		t.Errorf("critical action = %q, %v", a, err)
	}

	h, err := c.History(batteryPath, HistoryCharge, time.Hour, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(h) != 3 || h[0].Value != 90 || !h[0].Time.Before(h[2].Time) || h[0].State != StateDischarging {
		t.Errorf("history = %+v", h)
	}

	if err := c.EnableChargeThreshold(batteryPath, true); err != nil || !f.battery.threshold {
		t.Errorf("charge threshold: %v %v", err, f.battery.threshold)
	}

	if level, max, err := c.KeyboardBacklight(); err != nil || level != 1 || max != 2 {
		t.Errorf("keyboard = %d/%d %v", level, max, err)
	}
	if err := c.SetKeyboardBacklight(2); err != nil || f.keyboard.level != 2 {
		t.Errorf("set keyboard: %v %d", err, f.keyboard.level)
	}

	p, err := c.Profiles()
	if err != nil {
		t.Fatal(err)
	}
	if p.Active != ProfileBalanced || len(p.All) != 3 || p.All[0].Name != ProfilePowerSaver || p.All[0].CPUDriver != "intel_pstate" {
		t.Errorf("profiles = %+v", p)
	}
	if err := c.SetProfile(ProfilePerformance); err != nil {
		t.Fatal(err)
	}
	if v := f.profiles.GetMust("org.freedesktop.UPower.PowerProfiles", "ActiveProfile"); v != ProfilePerformance {
		t.Errorf("active profile = %v", v)
	}

	if a, err := c.Can(Suspend); err != nil || a != "yes" {
		t.Errorf("can suspend = %q, %v", a, err)
	}
	if err := c.Do(Suspend, false); err != nil || !f.manager.suspended {
		t.Errorf("suspend: %v %v", err, f.manager.suspended)
	}
	inhibit, err := c.Inhibit("idle:sleep", "struja", "test", "block")
	if err != nil {
		t.Fatal(err)
	}
	inhibit.Close()
	if err := c.SetBacklight("intel_backlight", 9000); err != nil {
		t.Fatal(err)
	}
	if err := c.SetLED("tpacpi::kbd_backlight", 1); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.session.calls, []string{"backlight/intel_backlight=9000", "leds/tpacpi::kbd_backlight=1"}) {
		t.Errorf("brightness calls = %v", f.session.calls)
	}
}

func TestWatch(t *testing.T) {
	server, conn := testBus(t)
	f := startFakes(t, server)
	c := NewClient(conn)

	events, err := c.Watch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	next := func(want EventKind) Event {
		t.Helper()
		for {
			select {
			case e := <-events:
				if e.Kind == want {
					return e
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("no event %d", want)
			}
		}
	}

	f.battery.props.SetMust(deviceIface, "Percentage", 95.0)
	if e := next(EventDevice); e.Path != batteryPath {
		t.Errorf("device event path = %s", e.Path)
	}
	if err := c.SetProfile(ProfilePowerSaver); err != nil {
		t.Fatal(err)
	}
	next(EventProfile)
	if err := c.SetKeyboardBacklight(0); err != nil {
		t.Fatal(err)
	}
	next(EventKeyboard)
	server.Emit(logindPath, managerIface+".PrepareForSleep", true)
	if e := next(EventSleep); !e.Sleeping {
		t.Error("sleep event without Sleeping")
	}
}

func TestNoService(t *testing.T) {
	_, conn := testBus(t)
	c := NewClient(conn)
	if _, err := c.Devices(); err != ErrNoService {
		t.Errorf("devices without UPower: %v", err)
	}
	if _, err := c.Profiles(); err != ErrNoService {
		t.Errorf("profiles without the daemon: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	events, err := c.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	for range events {
	}
}

func TestPowerMeter(t *testing.T) {
	var m PowerMeter
	t0 := time.Unix(1000, 0)
	if w := m.Update([]EnergyCounter{{Name: "package-0", Energy: 1_000_000, Max: 10_000_000}}, t0); len(w) != 0 {
		t.Errorf("first reading = %v", w)
	}
	w := m.Update([]EnergyCounter{{Name: "package-0", Energy: 6_000_000, Max: 10_000_000}}, t0.Add(time.Second))
	if w["package-0"] != 5 {
		t.Errorf("power = %v", w)
	}
	w = m.Update([]EnergyCounter{{Name: "package-0", Energy: 1_000_000, Max: 10_000_000}}, t0.Add(2*time.Second))
	if w["package-0"] != 5 {
		t.Errorf("power across wraparound = %v", w)
	}
}

func TestChargeThresholdsRead(t *testing.T) {
	start, end, ok := testSys.ChargeThresholds("BAT0")
	if !ok || start != 0 || end != 100 {
		t.Errorf("thresholds %d-%d %v", start, end, ok)
	}
	if _, _, ok := testSys.ChargeThresholds("AC"); ok {
		t.Error("AC has thresholds")
	}
}

func TestEngine(t *testing.T) {
	rules := []Rule{
		{Name: "low", Enabled: true, Trigger: BatteryBelow, Value: 10},
		{Name: "full", Enabled: true, Trigger: BatteryAbove, Value: 80},
		{Name: "plugged", Enabled: true, Trigger: ACConnected},
		{Name: "unplugged", Enabled: true, Trigger: ACDisconnected},
		{Name: "long", Enabled: true, Trigger: OnBatteryFor, Value: 30},
		{Name: "hot", Enabled: true, Trigger: TemperatureAbove, Value: 90},
		{Name: "closed", Enabled: true, Trigger: LidClosed},
		{Name: "opened", Enabled: true, Trigger: LidOpened},
		{Name: "woke", Enabled: true, Trigger: Resumed},
		{Name: "off", Enabled: false, Trigger: BatteryBelow, Value: 50},
	}
	var e Engine
	t0 := time.Unix(0, 0)
	steps := []struct {
		state PowerState
		want  []string
	}{
		{PowerState{Time: t0, Percent: 60, Charging: true}, nil},
		{PowerState{Time: t0.Add(time.Minute), Percent: 60, OnBattery: true}, []string{"unplugged"}},
		{PowerState{Time: t0.Add(10 * time.Minute), Percent: 11, OnBattery: true}, nil},
		{PowerState{Time: t0.Add(20 * time.Minute), Percent: 10, OnBattery: true}, []string{"low"}},
		{PowerState{Time: t0.Add(25 * time.Minute), Percent: 9, OnBattery: true}, nil},
		{PowerState{Time: t0.Add(30 * time.Minute), Percent: 8, OnBattery: true}, nil},
		{PowerState{Time: t0.Add(31 * time.Minute), Percent: 8, OnBattery: true}, []string{"long"}},
		{PowerState{Time: t0.Add(32 * time.Minute), Percent: 10.5, OnBattery: true}, nil},
		{PowerState{Time: t0.Add(33 * time.Minute), Percent: 10, OnBattery: true}, nil},
		{PowerState{Time: t0.Add(34 * time.Minute), Percent: 12, OnBattery: true}, nil},
		{PowerState{Time: t0.Add(35 * time.Minute), Percent: 10, OnBattery: true}, []string{"low"}},
		{PowerState{Time: t0.Add(36 * time.Minute), Percent: 10, Charging: true}, []string{"plugged"}},
		{PowerState{Time: t0.Add(80 * time.Minute), Percent: 80, Charging: true}, []string{"full"}},
		{PowerState{Time: t0.Add(81 * time.Minute), Percent: 81, Charging: true}, nil},
		{PowerState{Time: t0.Add(82 * time.Minute), Percent: 81, OnBattery: true}, []string{"unplugged"}},
		{PowerState{Time: t0.Add(83 * time.Minute), Percent: 81, Charging: true}, []string{"full", "plugged"}},
		{PowerState{Time: t0.Add(84 * time.Minute), Percent: 81, Charging: true, Temperature: 95}, []string{"hot"}},
		{PowerState{Time: t0.Add(85 * time.Minute), Percent: 81, Charging: true, Temperature: 88}, nil},
		{PowerState{Time: t0.Add(86 * time.Minute), Percent: 81, Charging: true, Temperature: 91}, nil},
		{PowerState{Time: t0.Add(87 * time.Minute), Percent: 81, Charging: true, Temperature: 80}, nil},
		{PowerState{Time: t0.Add(88 * time.Minute), Percent: 81, Charging: true, Temperature: 90}, []string{"hot"}},
		{PowerState{Time: t0.Add(89 * time.Minute), Percent: 81, Charging: true, LidClosed: true}, []string{"closed"}},
		{PowerState{Time: t0.Add(90 * time.Minute), Percent: 81, Charging: true, Resumed: true}, []string{"opened", "woke"}},
		{PowerState{Time: t0.Add(91 * time.Minute), Percent: 81, Charging: true}, nil},
	}
	for i, st := range steps {
		var got []string
		for _, r := range e.Evaluate(rules, st.state) {
			got = append(got, rules[r].Name)
		}
		if !slices.Equal(got, st.want) {
			t.Errorf("step %d: fired %v, want %v", i, got, st.want)
		}
	}
	e.Reset()
	if got := e.Evaluate(rules, PowerState{Time: t0, Percent: 5, OnBattery: true}); len(got) != 1 || rules[got[0]].Name != "low" {
		t.Errorf("after reset: %v", got)
	}
	e.Reset()
	if got := e.Evaluate(rules, PowerState{Time: t0, Percent: 10.4, OnBattery: true}); len(got) != 1 || rules[got[0]].Name != "low" {
		t.Errorf("10.4%% shown as 10%%: %v", got)
	}
}

func TestUPowerPolicy(t *testing.T) {
	p, err := testSys.UPowerPolicy()
	if err != nil {
		t.Fatal(err)
	}
	if !p.UsePercentage || p.Low != 20 || p.Critical != 5 || p.Action != 3 || p.CriticalAction != "PowerOff" {
		t.Errorf("policy = %+v", p)
	}
	if _, err := (Sys{Root: t.TempDir()}).UPowerPolicy(); err == nil {
		t.Error("missing configuration read without error")
	}
}
