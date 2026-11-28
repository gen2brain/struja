package main

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gen2brain/iup-go/iup"
	"github.com/gen2brain/struja"
)

const sampleCount = 120

type sample struct {
	t     time.Time
	load  float64
	watts float64
}

type performanceView struct {
	box      iup.Ihandle
	profiles iup.Ihandle
	buttons  map[string]iup.Ihandle
	note     iup.Ihandle
	key      string

	info, cores, graph, graphTitle iup.Ihandle
	temps                          [3]iup.Ihandle
	turbo, minMHz, maxMHz, apply   iup.Ihandle
	reset, fan, fanFrame, helper   iup.Ihandle

	freq          struja.Frequency
	times         []struja.CPUTimes
	load          map[int]float64
	meter         struja.PowerMeter
	watts         map[string]float64
	samples       []sample
	helperChecked time.Time
}

var degradedReasons = map[string]string{
	"lap-detected":               "the laptop is on a lap",
	"high-operating-temperature": "the temperature is high",
}

var fanLevels = []string{"auto", "1", "2", "3", "4", "5", "6", "7", "full-speed"}

func fanTitle(level string) string {
	switch level {
	case "auto":
		return "Automatic"
	case "full-speed":
		return "Full speed"
	case "disengaged":
		return "Disengaged"
	}
	return "Level " + level
}

func newPerformanceView() *performanceView {
	v := &performanceView{buttons: map[string]iup.Ihandle{}}
	v.profiles = iup.Hbox().SetAttributes("NGAP=12")
	v.note = iup.Label("").SetAttributes("EXPAND=HORIZONTAL")
	profile := iup.Frame(iup.Vbox(iup.Hbox(iup.Radio(v.profiles), iup.Fill()), v.note).SetAttributes("NMARGIN=6x6, NGAP=6")).SetAttribute("TITLE", "Power profile")

	v.info = iup.Label("").SetAttributes("SIZE=100x, EXPAND=HORIZONTAL, ELLIPSIS=YES")
	v.cores = iup.Canvas().SetAttributes("SIZE=300x32, BORDER=NO, EXPAND=HORIZONTAL")
	v.cores.SetCallback("ACTION", iup.ActionFunc(func(ih iup.Ihandle) int {
		v.drawCores(ih)
		return iup.DEFAULT
	}))
	v.graphTitle = iup.Label("").SetAttributes("EXPAND=HORIZONTAL")
	v.graph = iup.Canvas().SetAttributes("SIZE=300x36, BORDER=NO, EXPAND=YES")
	v.graph.SetCallback("ACTION", iup.ActionFunc(func(ih iup.Ihandle) int {
		v.drawGraph(ih)
		return iup.DEFAULT
	}))
	processor := iup.Frame(iup.Vbox(v.info, v.cores, v.graphTitle, v.graph).SetAttributes("NMARGIN=6x6, NGAP=6")).SetAttribute("TITLE", "Processor")

	for i := range v.temps {
		v.temps[i] = iup.Label("").SetAttributes("EXPAND=HORIZONTAL")
	}
	temps := iup.Frame(iup.Hbox(v.temps[:]...).SetAttributes("NMARGIN=6x6, NGAP=12, HOMOGENEOUS=YES")).SetAttribute("TITLE", "Temperatures")

	v.turbo = iup.Toggle("Turbo")
	v.turbo.SetCallback("ACTION", iup.ToggleActionFunc(func(_ iup.Ihandle, state int) int {
		a.helperCall(func() error { return a.client.SetTurbo(state == 1) }, v.readBack)
		return iup.DEFAULT
	}))
	v.minMHz = iup.Text().SetAttributes("SPIN=YES, SPININC=100, VISIBLECOLUMNS=5")
	v.maxMHz = iup.Text().SetAttributes("SPIN=YES, SPININC=100, VISIBLECOLUMNS=5")
	v.apply = iup.Button("Apply").SetAttributes("PADDING=8x2")
	v.apply.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		lo, _ := strconv.Atoi(v.minMHz.GetAttribute("VALUE"))
		hi, _ := strconv.Atoi(v.maxMHz.GetAttribute("VALUE"))
		a.helperCall(func() error { return a.client.SetFrequencyLimits(lo, hi) }, v.readBack)
		return iup.DEFAULT
	}))
	v.reset = iup.Button("Full range").SetAttributes("PADDING=8x2")
	v.reset.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		if len(v.freq.CPUs) > 0 {
			c := v.freq.CPUs[0]
			a.helperCall(func() error { return a.client.SetFrequencyLimits(c.HWMin, c.HWMax) }, v.readBack)
		}
		return iup.DEFAULT
	}))
	v.fan = dropdown(func() []string {
		titles := make([]string, len(fanLevels))
		for i, l := range fanLevels {
			titles[i] = fanTitle(l)
		}
		return titles
	}()...)
	v.fan.SetCallback("ACTION", iup.ListActionFunc(func(_ iup.Ihandle, _ string, item, state int) int {
		if state == 1 && item >= 1 && item <= len(fanLevels) {
			level := fanLevels[item-1]
			a.helperCall(func() error { return a.client.SetFanLevel(level) }, v.readBack)
		}
		return iup.DEFAULT
	}))
	v.fanFrame = iup.Hbox(iup.Label("Fan"), v.fan).SetAttributes("NGAP=8, ALIGNMENT=ACENTER")
	v.helper = iup.Label("").SetAttributes("SIZE=200x, EXPAND=HORIZONTAL, WORDWRAP=YES")
	controls := iup.Frame(iup.Vbox(
		iup.Hbox(iup.Label("Frequency from"), v.minMHz, iup.Label("to"), v.maxMHz, iup.Label("MHz"), v.apply, v.reset, iup.Fill()).SetAttributes("NGAP=6, ALIGNMENT=ACENTER"),
		iup.Hbox(v.turbo, v.fanFrame).SetAttributes("NGAP=24, ALIGNMENT=ACENTER"),
		v.helper,
	).SetAttributes("NMARGIN=6x6, NGAP=8")).SetAttribute("TITLE", "Settings")

	v.box = iup.Vbox(profile, processor, temps, controls).SetAttributes("NMARGIN=8x8, NGAP=8")
	return v
}

// readBack reads the settings back after a helper call.
func (v *performanceView) readBack() {
	v.sampleNow()
	v.updateControls()
}

func helperMessage(err error) string {
	switch {
	case errors.Is(err, struja.ErrNoHelper):
		return "The helper is not installed. Install it with: sudo struja install-helper"
	case errors.Is(err, struja.ErrAuthenticationRequired):
		return "This needs a password, but no polkit authentication agent is running."
	case errors.Is(err, struja.ErrNotAuthorized):
		return "Not authorized."
	case errors.Is(err, struja.ErrNotSupported):
		return "This processor has no power counters."
	}
	return err.Error()
}

func (v *performanceView) rebuild(p struja.Profiles) {
	key := ""
	for _, pr := range p.All {
		key += pr.Name + ","
	}
	if key == v.key {
		return
	}
	v.key = key
	for child := iup.GetChild(v.profiles, 0); child != 0; child = iup.GetChild(v.profiles, 0) {
		child.Destroy()
	}
	clear(v.buttons)
	for _, pr := range p.All {
		t := iup.Toggle(profileTitle(pr.Name))
		t.SetCallback("ACTION", iup.ToggleActionFunc(func(_ iup.Ihandle, state int) int {
			if state == 1 && pr.Name != a.profiles.Active {
				a.setProfile(pr.Name)
			}
			return iup.DEFAULT
		}))
		v.buttons[pr.Name] = t
		iup.Append(v.profiles, t)
	}
	if v.box.GetAttribute("WID") != "" {
		iup.Map(v.profiles)
		iup.Refresh(v.box)
	}
}

func (v *performanceView) update() {
	if v == nil {
		return
	}
	p := a.profiles
	v.rebuild(p)
	if t := v.buttons[p.Active]; t != 0 {
		t.SetAttribute("VALUE", "ON")
	}
	switch {
	case len(p.All) == 0:
		v.note.SetAttribute("TITLE", "Neither power-profiles-daemon nor tuned-ppd is running.")
	case p.Degraded != "":
		reason := degradedReasons[p.Degraded]
		if reason == "" {
			reason = p.Degraded
		}
		v.note.SetAttribute("TITLE", "Performance is limited because "+reason+".")
	default:
		v.note.SetAttribute("TITLE", "")
	}
	setShown(v.note, v.note.GetAttribute("TITLE") != "")
	v.sampleNow()
	v.updateControls()
}

// sampleNow reads frequencies, load, power and temperatures and redraws the processor views.
func (v *performanceView) sampleNow() {
	if f, err := a.sys.Frequency(); err == nil {
		v.freq = f
	}
	times, err := a.sys.CPUTimes()
	if err == nil {
		if v.times != nil {
			v.load = struja.Load(v.times, times)
		}
		v.times = times
	}
	if a.helperErr == nil || !errors.Is(a.helperErr, struja.ErrNoHelper) || time.Since(v.helperChecked) > time.Minute {
		v.helperChecked = time.Now()
		counters, err := a.client.Energy()
		a.helperErr = err
		if err == nil {
			v.watts = v.meter.Update(counters, time.Now())
		}
	}

	s := sample{t: time.Now(), load: v.load[-1], watts: math.NaN()}
	if w, ok := v.watts["package-0"]; ok {
		s.watts = w
	}
	v.samples = append(v.samples, s)
	if len(v.samples) > sampleCount {
		v.samples = slices.Delete(v.samples, 0, len(v.samples)-sampleCount)
	}

	var info []string
	if v.freq.Driver != "" {
		info = append(info, v.freq.Driver)
	}
	if len(v.freq.CPUs) > 0 {
		c := v.freq.CPUs[0]
		if c.Governor != "" {
			info = append(info, "governor "+c.Governor)
		}
		if c.EPP != "" {
			info = append(info, "energy preference "+strings.ReplaceAll(c.EPP, "_", " "))
		}
		if v.hasFrequency() {
			total := 0
			for _, cpu := range v.freq.CPUs {
				total += cpu.Cur
			}
			info = append(info, fmt.Sprintf("average %.2f GHz", float64(total)/float64(len(v.freq.CPUs))/1000))
		}
	}
	if l, ok := v.load[-1]; ok && !math.IsNaN(s.watts) {
		info = append(info, fmt.Sprintf("load %.0f%%", l))
	}
	v.info.SetAttribute("TITLE", strings.Join(info, ", "))
	setShown(v.info, len(info) > 0)

	if !math.IsNaN(s.watts) {
		title := fmt.Sprintf("Package power %.1f W", s.watts)
		if w, ok := v.watts["psys"]; ok {
			title += fmt.Sprintf(", platform %.1f W", w)
		}
		v.graphTitle.SetAttribute("TITLE", title)
	} else {
		v.graphTitle.SetAttribute("TITLE", fmt.Sprintf("Load %.0f%%", s.load))
	}

	v.updateTemps()
	iup.Redraw(v.cores, 0)
	iup.Redraw(v.graph, 0)
}

func (v *performanceView) hasFrequency() bool {
	return slices.ContainsFunc(v.freq.CPUs, func(c struja.CPU) bool { return c.HWMax > 0 })
}

func sensorTitle(s struja.Sensor) string {
	switch {
	case s.Chip == "coretemp" && strings.HasPrefix(s.Label, "Package"):
		return "Processor"
	case s.Chip == "k10temp" && s.Label == "Tctl":
		return "Processor"
	case s.Chip == "nvme":
		return "SSD"
	case strings.HasPrefix(s.Chip, "pch_"):
		return "Chipset"
	case s.Chip == "acpitz":
		return "System"
	case s.Chip == "thinkpad":
		return "ThinkPad " + s.Label
	}
	return s.Chip + " " + s.Label
}

func (v *performanceView) updateTemps() {
	temps, fans := a.sys.Sensors()
	var lines []string
	seen := map[string]bool{}
	for _, s := range temps {
		if s.Chip == "coretemp" && strings.HasPrefix(s.Label, "Core") {
			continue
		}
		title := sensorTitle(s)
		if seen[title] || s.Celsius <= 0 {
			continue
		}
		seen[title] = true
		lines = append(lines, fmt.Sprintf("%s: %.0f °C", title, s.Celsius))
	}
	for _, f := range fans {
		lines = append(lines, fmt.Sprintf("Fan: %d RPM", f.RPM))
	}
	if len(lines) == 0 {
		lines = []string{"No sensors"}
	}
	var cols [len(v.temps)][]string
	for i, l := range lines {
		cols[i%len(cols)] = append(cols[i%len(cols)], l)
	}
	for i, t := range v.temps {
		t.SetAttribute("TITLE", strings.Join(cols[i], "\n"))
	}
}

func (v *performanceView) updateControls() {
	ready := a.helperErr == nil
	switch {
	case a.helperErr == nil:
		v.helper.SetAttribute("TITLE", "")
	case errors.Is(a.helperErr, struja.ErrNoHelper):
		v.helper.SetAttribute("TITLE", "Install the helper to read the processor power and change these settings: sudo struja install-helper")
	default:
		ready = true
		v.helper.SetAttribute("TITLE", helperMessage(a.helperErr))
	}
	setShown(v.helper, a.helperErr != nil)
	ready = ready && !a.helperBusy

	v.turbo.SetAttribute("ACTIVE", yesNo(ready && v.freq.Turbo != nil))
	if v.freq.Turbo != nil {
		v.turbo.SetAttribute("VALUE", onOff(*v.freq.Turbo))
	}
	if len(v.freq.CPUs) > 0 {
		c := v.freq.CPUs[0]
		for _, t := range []iup.Ihandle{v.minMHz, v.maxMHz} {
			t.SetAttribute("SPINMIN", strconv.Itoa(c.HWMin))
			t.SetAttribute("SPINMAX", strconv.Itoa(c.HWMax))
		}
		if iup.GetFocus() != v.minMHz && iup.GetFocus() != v.maxMHz {
			v.minMHz.SetAttribute("VALUE", strconv.Itoa(c.Min))
			v.maxMHz.SetAttribute("VALUE", strconv.Itoa(c.Max))
		}
	}
	for _, h := range []iup.Ihandle{v.minMHz, v.maxMHz, v.apply, v.reset} {
		h.SetAttribute("ACTIVE", yesNo(ready && v.hasFrequency()))
	}

	fan, ok := a.sys.ThinkPadFan()
	setShown(v.fanFrame, ok && fan.Settable)
	v.fan.SetAttribute("ACTIVE", yesNo(ready))
	if i := slices.Index(fanLevels, fan.Level); i >= 0 {
		v.fan.SetAttribute("VALUE", strconv.Itoa(i+1))
	}
}

func (v *performanceView) colors() (fg, faint, dim string) {
	r, g, b := parseRGB(iup.GetGlobal("DLGFGCOLOR"))
	return fmt.Sprintf("%d %d %d", r, g, b), fmt.Sprintf("%d %d %d 50", r, g, b), fmt.Sprintf("%d %d %d 160", r, g, b)
}

// loadColor blends from blue at idle to orange at full load.
func loadColor(load float64) string {
	k := math.Max(0, math.Min(load/100, 1))
	return fmt.Sprintf("%.0f %.0f %.0f", 88+(240-88)*k, 166+(136-166)*k, 255+(62-255)*k)
}

func (v *performanceView) drawCores(ih iup.Ihandle) {
	iup.DrawBegin(ih)
	defer iup.DrawEnd(ih)
	iup.DrawParentBackground(ih)
	w, h := iup.DrawGetSize(ih)
	cpus := v.freq.CPUs
	if len(cpus) == 0 {
		return
	}
	_, faint, dim := v.colors()
	ih.SetAttribute("DRAWFONT", "")
	_, th := iup.DrawGetTextSize(ih, "0")
	slot := float64(w) / float64(len(cpus))
	top, bottom := 2, h-th-4
	for i, c := range cpus {
		x0 := int(float64(i)*slot + slot*0.15)
		x1 := int(float64(i+1)*slot - slot*0.15)
		ih.SetAttribute("DRAWSTYLE", "FILL")
		ih.SetAttribute("DRAWCOLOR", faint)
		iup.DrawRoundedRectangle(ih, x0, top, x1, bottom, 3)
		fill := v.load[c.ID] / 100
		label := fmt.Sprintf("%.0f%%", v.load[c.ID])
		if c.HWMax > 0 {
			fill = float64(c.Cur) / float64(c.HWMax)
			label = fmt.Sprintf("%.1f", float64(c.Cur)/1000)
		}
		bh := int(float64(bottom-top) * math.Min(fill, 1))
		ih.SetAttribute("DRAWCOLOR", loadColor(v.load[c.ID]))
		iup.DrawRoundedRectangle(ih, x0, bottom-max(bh, 2), x1, bottom, 3)
		ih.SetAttribute("DRAWCOLOR", dim)
		ih.SetAttribute("DRAWTEXTALIGNMENT", "ACENTER")
		iup.DrawText(ih, label, int(float64(i)*slot), bottom+2, int(slot), th)
	}
}

func (v *performanceView) drawGraph(ih iup.Ihandle) {
	iup.DrawBegin(ih)
	defer iup.DrawEnd(ih)
	iup.DrawParentBackground(ih)
	w, h := iup.DrawGetSize(ih)
	_, faint, _ := v.colors()
	ih.SetAttribute("DRAWSTYLE", "STROKE")
	ih.SetAttribute("DRAWLINEWIDTH", "1")
	ih.SetAttribute("DRAWCOLOR", faint)
	for i := 0; i <= 2; i++ {
		y := 2 + (h-4)*i/2
		iup.DrawLine(ih, 0, y, w, y)
	}
	if len(v.samples) < 2 {
		return
	}
	power := !math.IsNaN(v.samples[len(v.samples)-1].watts)
	value := func(s sample) float64 {
		if power {
			return s.watts
		}
		return s.load
	}
	top := 100.0
	if power {
		top = 5
		for _, s := range v.samples {
			if !math.IsNaN(s.watts) {
				top = math.Max(top, math.Ceil(s.watts/5)*5)
			}
		}
	}
	step := float64(w) / float64(sampleCount-1)
	x0 := float64(w) - step*float64(len(v.samples)-1)
	iup.DrawPathBegin(ih)
	started := false
	for i, s := range v.samples {
		val := value(s)
		if math.IsNaN(val) {
			continue
		}
		x := x0 + step*float64(i)
		y := float64(h-2) - float64(h-4)*math.Min(val/top, 1)
		if !started {
			iup.DrawPathMoveToF(ih, x, y)
			started = true
		} else {
			iup.DrawPathLineToF(ih, x, y)
		}
	}
	ih.SetAttribute("DRAWLINEWIDTH", "2")
	iup.DrawSetSourceSolid(ih, "240 136 62")
	iup.DrawPathStroke(ih)
	ih.SetAttribute("DRAWLINEWIDTH", "1")
	ih.SetAttribute("DRAWTEXTALIGNMENT", "ARIGHT")
	_, _, dim := v.colors()
	ih.SetAttribute("DRAWCOLOR", dim)
	unit := "%"
	if power {
		unit = " W"
	}
	label := fmt.Sprintf("%.0f%s", top, unit)
	_, th := iup.DrawGetTextSize(ih, label)
	iup.DrawText(ih, label, 0, 4, w-4, th)
}
