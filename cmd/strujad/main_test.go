package main

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gen2brain/struja"
	"github.com/godbus/dbus/v5"
)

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

type fakeAuthority struct {
	denied    map[string]bool
	challenge bool
	senders   []string
}

func (f *fakeAuthority) check(sender, action string) (bool, bool, error) {
	f.senders = append(f.senders, sender)
	return !f.denied[action], f.denied[action] && f.challenge, nil
}

func testRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"sys/class/power_supply/BAT0/type":                           "Battery",
		"sys/class/power_supply/BAT0/charge_control_start_threshold": "0",
		"sys/class/power_supply/BAT0/charge_control_end_threshold":   "100",
		"sys/class/power_supply/hid-mouse/type":                      "Battery",
		"sys/class/power_supply/hid-mouse/scope":                     "Device",
		"sys/class/power_supply/AC/type":                             "Mains",
		"sys/devices/system/cpu/intel_pstate/no_turbo":               "0",
		"proc/acpi/ibm/fan":                                          "status: enabled\nlevel: auto\n",
		"sys/class/powercap/intel-rapl:0/name":                       "package-0",
		"sys/class/powercap/intel-rapl:0/energy_uj":                  "1000000",
		"sys/class/powercap/intel-rapl:0/max_energy_range_uj":        "262143328850",
		"sys/class/powercap/intel-rapl:0:0/name":                     "core",
		"sys/class/powercap/intel-rapl:0:0/energy_uj":                "400000",
		"sys/class/powercap/intel-rapl:0:0/max_energy_range_uj":      "262143328850",
		"sys/class/powercap/intel-rapl:1/name":                       "psys",
		"sys/class/powercap/intel-rapl:1/energy_uj":                  "3000000",
		"sys/class/powercap/intel-rapl:1/max_energy_range_uj":        "262143328850",
	}
	for _, cpu := range []string{"cpu0", "cpu1"} {
		for f, v := range map[string]string{"cpuinfo_min_freq": "400000", "cpuinfo_max_freq": "4800000", "scaling_min_freq": "400000", "scaling_max_freq": "4800000"} {
			files["sys/devices/system/cpu/"+cpu+"/cpufreq/"+f] = v
		}
	}
	for p, v := range files {
		path := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func read(t *testing.T, root, p string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, p))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func startHelper(t *testing.T) (*struja.Client, *fakeAuthority, string, *helper) {
	t.Helper()
	server, conn := testBus(t)
	root := testRoot(t)
	auth := &fakeAuthority{denied: map[string]bool{}}
	h := newHelper(server, root, auth)
	if err := h.serve(); err != nil {
		t.Fatal(err)
	}
	return struja.NewClient(conn), auth, root, h
}

func TestVersionAndEnergy(t *testing.T) {
	c, auth, _, _ := startHelper(t)
	if _, err := c.HelperVersion(); err != nil {
		t.Fatal(err)
	}
	counters, err := c.Energy()
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, e := range counters {
		names = append(names, e.Name)
	}
	if strings.Join(names, ",") != "package-0,package-0/core,psys" || counters[0].Energy != 1000000 || counters[0].Max != 262143328850 {
		t.Errorf("counters = %+v", counters)
	}
	if len(auth.senders) == 0 || !strings.HasPrefix(auth.senders[0], ":") {
		t.Errorf("polkit was asked for %v", auth.senders)
	}
}

func TestChargeThresholds(t *testing.T) {
	c, auth, root, _ := startHelper(t)
	start, end := "sys/class/power_supply/BAT0/charge_control_start_threshold", "sys/class/power_supply/BAT0/charge_control_end_threshold"
	if err := c.SetChargeThresholds("BAT0", 60, 80); err != nil {
		t.Fatal(err)
	}
	if read(t, root, start) != "60" || read(t, root, end) != "80" {
		t.Errorf("thresholds %s-%s", read(t, root, start), read(t, root, end))
	}
	if err := c.SetChargeThresholds("BAT0", 85, 90); err != nil {
		t.Fatal(err)
	}
	if read(t, root, start) != "85" || read(t, root, end) != "90" {
		t.Errorf("thresholds %s-%s", read(t, root, start), read(t, root, end))
	}
	for _, bad := range []struct {
		battery    string
		start, end int
	}{{"../../etc", 10, 20}, {"hid-mouse", 10, 20}, {"AC", 10, 20}, {"BAT0", 80, 70}, {"BAT0", 50, 101}, {"BAT9", 10, 20}} {
		if err := c.SetChargeThresholds(bad.battery, bad.start, bad.end); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	auth.denied[actionCharge] = true
	if err := c.SetChargeThresholds("BAT0", 40, 50); !errors.Is(err, struja.ErrNotAuthorized) {
		t.Errorf("denied call: %v", err)
	}
	if read(t, root, start) != "85" {
		t.Errorf("denied call changed the threshold to %s", read(t, root, start))
	}
	auth.challenge = true
	if err := c.SetChargeThresholds("BAT0", 40, 50); !errors.Is(err, struja.ErrAuthenticationRequired) {
		t.Errorf("call without an agent: %v", err)
	}
}

func TestCPU(t *testing.T) {
	c, _, root, _ := startHelper(t)
	if err := c.SetTurbo(false); err != nil {
		t.Fatal(err)
	}
	if v := read(t, root, "sys/devices/system/cpu/intel_pstate/no_turbo"); v != "1" {
		t.Errorf("no_turbo = %s", v)
	}
	if err := c.SetFrequencyLimits(800, 3000); err != nil {
		t.Fatal(err)
	}
	for _, cpu := range []string{"cpu0", "cpu1"} {
		lo, hi := read(t, root, "sys/devices/system/cpu/"+cpu+"/cpufreq/scaling_min_freq"), read(t, root, "sys/devices/system/cpu/"+cpu+"/cpufreq/scaling_max_freq")
		if lo != "800000" || hi != "3000000" {
			t.Errorf("%s limits %s-%s", cpu, lo, hi)
		}
	}
	if err := c.SetFrequencyLimits(4000, 9000); err != nil {
		t.Fatal(err)
	}
	if lo, hi := read(t, root, "sys/devices/system/cpu/cpu0/cpufreq/scaling_min_freq"), read(t, root, "sys/devices/system/cpu/cpu0/cpufreq/scaling_max_freq"); lo != "4000000" || hi != "4800000" {
		t.Errorf("clamped limits %s-%s", lo, hi)
	}
	if err := c.SetFrequencyLimits(3000, 1000); err == nil {
		t.Error("minimum above maximum accepted")
	}
}

func TestFan(t *testing.T) {
	c, _, root, _ := startHelper(t)
	if err := c.SetFanLevel("7"); err != nil {
		t.Fatal(err)
	}
	if v := read(t, root, "proc/acpi/ibm/fan"); v != "level 7" {
		t.Errorf("fan file = %q", v)
	}
	for _, bad := range []string{"8", "auto; reboot", "", "level auto"} {
		if err := c.SetFanLevel(bad); err == nil {
			t.Errorf("fan level %q accepted", bad)
		}
	}
}

func TestIdle(t *testing.T) {
	c, _, _, h := startHelper(t)
	done := make(chan struct{})
	go func() {
		h.waitIdle(200 * time.Millisecond)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("helper did not stop when idle")
	}
	if _, err := c.HelperVersion(); !errors.Is(err, struja.ErrNoHelper) {
		t.Errorf("after idle exit: %v", err)
	}
}

type fakePolkit struct {
	subject polkitSubject
	action  string
	flags   uint32
}

func (f *fakePolkit) CheckAuthorization(subject polkitSubject, action string, details map[string]string, flags uint32, cancel string) (polkitResult, *dbus.Error) {
	f.subject, f.action, f.flags = subject, action, flags
	return polkitResult{Authorized: action == actionRead, Challenge: action != actionRead, Details: map[string]string{}}, nil
}

func TestPolkitAuthority(t *testing.T) {
	server, conn := testBus(t)
	if _, err := server.RequestName("org.freedesktop.PolicyKit1", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	fake := &fakePolkit{}
	if err := server.Export(fake, "/org/freedesktop/PolicyKit1/Authority", "org.freedesktop.PolicyKit1.Authority"); err != nil {
		t.Fatal(err)
	}
	a := polkitAuthority{conn}
	ok, _, err := a.check(":1.42", actionRead)
	if err != nil || !ok {
		t.Fatalf("read: %v %v", ok, err)
	}
	if fake.subject.Kind != "system-bus-name" || fake.subject.Details["name"].Value() != ":1.42" || fake.flags != allowUserInteraction {
		t.Errorf("subject %+v flags %d", fake.subject, fake.flags)
	}
	if ok, challenge, err := a.check(":1.42", actionFan); err != nil || ok || !challenge {
		t.Errorf("fan: %v %v %v", ok, challenge, err)
	}
}

func TestNoHelper(t *testing.T) {
	_, conn := testBus(t)
	if _, err := struja.NewClient(conn).Energy(); !errors.Is(err, struja.ErrNoHelper) {
		t.Errorf("energy without the helper: %v", err)
	}
}
