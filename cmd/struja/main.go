package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/gen2brain/iup-go/iup"
	"github.com/gen2brain/struja"
)

const appID = "io.github.gen2brain.struja"

var appVersion string

type app struct {
	client *struja.Client
	sys    struja.Sys

	display     struja.Device
	batteries   []struja.Device
	onBattery   bool
	profiles    struja.Profiles
	peripherals []struja.Peripheral
	err         error
	helperErr   error
	helperBusy  bool
	pending     bool
	canSleep    map[struja.Action]bool

	inhibit               *os.File
	keepScreen, keepSleep bool

	settings settings
	rules    ruleConfig
	engine   struja.Engine
	resumed  bool

	dlg, tray, timer, poll iup.Ihandle
	battery                *batteryView
	displayTab             *displayView
	performance            *performanceView
	rulesTab               *rulesView
	settingsTab            *settingsView
}

var a = &app{sys: struja.Host}

func init() {
	iup.EntryPoint(main)
	if appVersion != "" {
		return
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		appVersion = info.Main.Version
		for _, kv := range info.Settings {
			if kv.Key == "vcs.revision" && kv.Value != "" {
				appVersion = kv.Value[:min(len(kv.Value), 7)]
			}
		}
	}
}

func main() {
	parseFlags()

	iup.Open()
	defer iup.Close()

	iup.SetGlobal("APPNAME", "struja")
	iup.SetGlobal("APPID", appID)
	iup.SetGlobal("UTF8MODE", "YES")

	c, err := struja.Connect()
	if err != nil {
		iup.Message("Struja", "Cannot connect to the system bus: "+err.Error())
		return
	}
	defer c.Close()
	a.client = c

	a.rules = loadRules()
	a.settings = loadSettings()
	loadAppIcon()
	a.dlg = mainDialog()
	a.tray = newTray()
	if a.tray != 0 {
		iup.SetGlobal("LOCKLOOP", "YES")
	}
	a.timer = iup.Timer().SetAttribute("TIME", "30000")
	a.timer.SetCallback("ACTION_CB", iup.TimerActionFunc(func(iup.Ihandle) int {
		a.refresh()
		return iup.DEFAULT
	}))

	a.poll = iup.Timer().SetAttribute("TIME", "1000")
	a.poll.SetCallback("ACTION_CB", iup.TimerActionFunc(func(iup.Ihandle) int {
		if dialogVisible() {
			a.displayTab.updateScreen()
			a.performance.sampleNow()
			a.performance.updateControls()
		}
		return iup.DEFAULT
	}))
	a.canSleep = map[struja.Action]bool{}
	for _, act := range []struja.Action{struja.Suspend, struja.Hibernate} {
		answer, err := c.Can(act)
		a.canSleep[act] = err == nil && (answer == "yes" || answer == "challenge")
	}

	a.refresh()
	if a.settings.StartHidden && a.tray != 0 {
		iup.Map(a.dlg)
	} else {
		iup.ShowXY(a.dlg, iup.CENTER, iup.CENTER)
	}
	a.rulesTab.update()
	a.settingsTab.update()
	a.timer.SetAttribute("RUN", "YES")
	a.poll.SetAttribute("RUN", "YES")
	a.watch()
	iup.MainLoop()
}

func parseFlags() {
	name := filepath.Base(os.Args[0])
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s [<command>]\n\nCommands:\n", name)
		for _, c := range [][2]string{
			{"install", "Add Struja to the desktop menu"},
			{"uninstall", "Remove Struja from the desktop menu"},
			{"install-helper", "Install the root helper (run with sudo)"},
			{"uninstall-helper", "Remove the root helper (run with sudo)"},
			{"version", "Print version"},
		} {
			fmt.Fprintf(os.Stderr, "\n  %s\n    \t%s\n", c[0], c[1])
		}
		fmt.Fprintln(os.Stderr)
	}
	flag.Parse()
	if flag.NArg() == 0 {
		return
	}
	var err error
	switch flag.Arg(0) {
	case "version":
		fmt.Println(name, appVersion)
	case "install":
		err = install()
	case "uninstall":
		err = uninstall()
	case "install-helper":
		err = runHelper("install")
	case "uninstall-helper":
		err = runHelper("uninstall")
	default:
		flag.Usage()
		os.Exit(1)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// runOnMain runs fn on the main loop; safe from any goroutine.
func runOnMain(fn func()) {
	iup.PostMessage(a.dlg, "run", 0, fn)
}

// helperCall runs call off the main loop, as polkit may ask for a password, then reports its error and runs done.
func (a *app) helperCall(call func() error, done func()) {
	if a.helperBusy {
		return
	}
	a.helperBusy = true
	go func() {
		err := call()
		runOnMain(func() {
			a.helperBusy = false
			if err != nil {
				iup.MessageError(a.dlg, helperMessage(err))
			}
			done()
		})
	}()
}

// watch refreshes on every change the services report, at most once per main loop turn.
func (a *app) watch() {
	events, err := a.client.Watch(context.Background())
	if err != nil {
		log.Println(err)
		return
	}
	go func() {
		for e := range events {
			if e.Kind == struja.EventSleep && !e.Sleeping {
				runOnMain(func() { a.resumed = true })
			}
			runOnMain(func() {
				if a.pending {
					return
				}
				a.pending = true
				runOnMain(func() {
					a.pending = false
					a.refresh()
				})
			})
		}
	}()
}

// refresh reads the state of every service and updates the views.
func (a *app) refresh() {
	a.err = nil
	devices, err := a.client.Devices()
	if err != nil {
		a.err = err
	}
	a.batteries = a.batteries[:0]
	for _, d := range devices {
		if d.Kind == struja.KindBattery && d.PowerSupply {
			a.batteries = append(a.batteries, d)
		}
	}
	if d, err := a.client.DisplayDevice(); err == nil {
		a.display = d
	}
	a.onBattery, _ = a.client.OnBattery()
	a.profiles, _ = a.client.Profiles()
	a.peripherals = a.sys.Peripherals()

	a.battery.update()
	a.displayTab.update()
	a.performance.update()
	iup.Refresh(a.dlg)
	a.updateTray()
	a.runRules()
}

func (a *app) quit() {
	if a.tray != 0 {
		a.tray.SetAttribute("VISIBLE", "NO")
	}
	iup.ExitLoop()
}

func formatDuration(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	h, m := int(d.Hours()), int(d.Minutes())%60
	if h == 0 {
		return fmt.Sprintf("%d min", m)
	}
	return fmt.Sprintf("%d h %02d min", h, m)
}

// summary describes the system battery in one line, "75%, discharging, 3 h 10 min left".
func (a *app) summary() string {
	d := a.display
	if !d.Present && len(a.batteries) == 0 {
		return "No battery"
	}
	s := fmt.Sprintf("%.0f%%, %s", d.Percentage, d.State)
	switch {
	case d.State == struja.StateDischarging && d.TimeToEmpty > 0:
		s += ", " + formatDuration(d.TimeToEmpty) + " left"
	case d.State == struja.StateCharging && d.TimeToFull > 0:
		s += ", full in " + formatDuration(d.TimeToFull)
	}
	return s
}
