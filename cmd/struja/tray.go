package main

import (
	_ "embed"
	"fmt"
	"image"
	"math"
	"strings"

	"github.com/gen2brain/folio/raster"
	"github.com/gen2brain/folio/svg"
	"github.com/gen2brain/iup-go/iup"
	"github.com/gen2brain/struja"
)

//go:embed images/struja.svg
var svgApp []byte

func renderSVG(data []byte, size int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	d, err := svg.Load(data)
	if err != nil {
		return dst
	}
	defer d.Close()
	p, err := d.Page(0)
	if err != nil {
		return dst
	}
	b := p.Bounds()
	s := float32(size) / (b.X1 - b.X0)
	_ = p.RenderTo(dst, raster.Matrix{A: s, D: s, E: -b.X0 * s, F: -b.Y0 * s}, &svg.Options{Alpha: true})
	return dst
}

func loadAppIcon() {
	iup.ImageFromImage(renderSVG(svgApp, 64)).SetHandle("struja-app")
	iup.SetGlobal("ICON", "struja-app")
}

// levelColor returns the fill color for a charge percentage.
func levelColor(percent float64) string {
	switch {
	case percent <= 10:
		return "#e5534b"
	case percent <= 25:
		return "#e3b341"
	}
	return "#57c76b"
}

// batterySVG draws a vertical battery filled to percent, with a bolt when charging.
func batterySVG(percent float64, charging, present bool) []byte {
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">`)
	b.WriteString(`<g stroke="#000" stroke-opacity="0.45" stroke-width="9" fill="none"><rect x="16" y="11" width="32" height="50" rx="6"/><rect x="26" y="4" width="12" height="7" rx="2"/></g>`)
	b.WriteString(`<rect x="26" y="4" width="12" height="7" rx="2" fill="#f0f3f6"/>`)
	b.WriteString(`<rect x="16" y="11" width="32" height="50" rx="6" fill="#000" fill-opacity="0.25" stroke="#f0f3f6" stroke-width="4.5"/>`)
	if present {
		p := math.Max(0, math.Min(percent, 100))
		h := 39 * p / 100
		if p > 0 {
			h = math.Max(h, 3)
		}
		fmt.Fprintf(&b, `<rect x="22.5" y="%.2f" width="19" height="%.2f" rx="2" fill="%s"/>`, 55.5-h, h, levelColor(p))
	} else {
		b.WriteString(`<path d="M24 24L40 48M40 24L24 48" stroke="#e5534b" stroke-width="5" stroke-linecap="round"/>`)
	}
	if charging {
		b.WriteString(`<path d="M35 15L22 38H31L27.5 57L42.5 31H33.5Z" fill="#ffd33d" stroke="#1f2328" stroke-width="2.5" stroke-linejoin="round"/>`)
	}
	b.WriteString(`</svg>`)
	return []byte(b.String())
}

func charging(d struja.Device, onBattery bool) bool {
	return d.State == struja.StateCharging || (!onBattery && d.State == struja.StatePendingCharge)
}

var trayImageSeq int

func newTray() iup.Ihandle {
	t := iup.Tray()
	if t.GetAttribute("AVAILABLE") == "NO" {
		t.Destroy()
		return 0
	}
	t.SetCallback("TRAYCLICK_CB", iup.TrayClickFunc(func(_ iup.Ihandle, but, pressed, _ int) int {
		if but == 1 && pressed == 1 {
			toggleDialog()
		}
		return iup.DEFAULT
	}))
	return t
}

func (a *app) updateTray() {
	if a.tray == 0 {
		return
	}
	d := a.display
	trayImageSeq++
	name := fmt.Sprintf("struja-tray-%d", trayImageSeq%2)
	if old := iup.GetHandle(name); old != 0 {
		iup.SetHandle(name, 0)
		defer old.Destroy()
	}
	iup.ImageFromImage(renderSVG(batterySVG(d.Percentage, charging(d, a.onBattery), d.Present || len(a.batteries) > 0), 64)).SetHandle(name)
	a.tray.SetAttribute("IMAGE", name)
	a.tray.SetAttribute("TIP", a.trayTip())
	a.buildTrayMenu()
	a.tray.SetAttribute("VISIBLE", "YES")
}

func (a *app) trayTip() string {
	lines := []string{"Battery " + a.summary()}
	if r := a.display.EnergyRate; r > 0 {
		lines = append(lines, fmt.Sprintf("Power %.1f W", r))
	}
	if a.profiles.Active != "" {
		lines = append(lines, "Profile "+profileTitle(a.profiles.Active))
	}
	return strings.Join(lines, "\n")
}

var profileTitles = map[string]string{
	struja.ProfilePowerSaver:  "Power saver",
	struja.ProfileBalanced:    "Balanced",
	struja.ProfilePerformance: "Performance",
}

func profileTitle(name string) string {
	if t, ok := profileTitles[name]; ok {
		return t
	}
	return name
}

var trayMenuKey string

func (a *app) buildTrayMenu() {
	key := fmt.Sprint(a.profiles.Active, a.keepScreen, a.keepSleep, a.displayTab.hasBacklight)
	for _, p := range a.profiles.All {
		key += "," + p.Name
	}
	if key == trayMenuKey && iup.GetHandle("struja-traymenu") != 0 {
		return
	}
	trayMenuKey = key
	old := iup.GetHandle("struja-traymenu")

	items := []iup.Ihandle{menuItem("Show or Hide", toggleDialog), iup.MenuSeparator()}
	for _, p := range a.profiles.All {
		it := menuItem(profileTitle(p.Name), func() { a.setProfile(p.Name) })
		if p.Name == a.profiles.Active {
			it.SetAttribute("VALUE", "ON")
		}
		items = append(items, it)
	}
	if len(a.profiles.All) > 0 {
		items = append(items, iup.MenuSeparator())
	}
	if a.displayTab.hasBacklight {
		var levels []iup.Ihandle
		for _, pct := range []int{25, 50, 75, 100} {
			levels = append(levels, menuItem(fmt.Sprintf("%d%%", pct), func() {
				a.displayTab.updateScreen()
				a.displayTab.setScreen(float64(pct))
			}))
		}
		items = append(items, iup.Submenu("Brightness", iup.Menu(levels...)))
	}
	screen := menuItem("Keep the screen on", func() { a.setKeepAwake(!a.keepScreen, a.keepSleep) })
	screen.SetAttribute("VALUE", onOff(a.keepScreen))
	sleep := menuItem("Do not suspend automatically", func() { a.setKeepAwake(a.keepScreen, !a.keepSleep) })
	sleep.SetAttribute("VALUE", onOff(a.keepSleep))
	items = append(items, screen, sleep, iup.MenuSeparator())
	if a.canSleep[struja.Suspend] {
		items = append(items, menuItem("Suspend", func() { a.sleep(struja.Suspend) }))
	}
	if a.canSleep[struja.Hibernate] {
		items = append(items, menuItem("Hibernate", func() { a.sleep(struja.Hibernate) }))
	}
	items = append(items, menuItem("Quit", a.quit))
	m := iup.Menu(items...)
	m.SetHandle("struja-traymenu")
	iup.Map(m)
	a.tray.SetAttribute("MENU", "struja-traymenu")
	if old != 0 {
		old.Destroy()
	}
}

func menuItem(title string, fn func()) iup.Ihandle {
	return iup.MenuItem(title).SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		fn()
		return iup.DEFAULT
	}))
}

func (a *app) sleep(action struja.Action) {
	if err := a.client.Do(action, true); err != nil {
		iup.MessageError(a.dlg, err.Error())
	}
}

func (a *app) setProfile(name string) {
	if err := a.client.SetProfile(name); err != nil {
		iup.MessageError(a.dlg, err.Error())
	}
	a.refresh()
}

func dialogVisible() bool {
	return a.dlg.GetAttribute("VISIBLE") == "YES"
}

func toggleDialog() {
	if dialogVisible() {
		hideDialog()
	} else {
		iup.ShowXY(a.dlg, iup.CENTER, iup.CENTER)
	}
}

func hideDialog() {
	if a.tray == 0 {
		a.quit()
		return
	}
	iup.Hide(a.dlg)
}
