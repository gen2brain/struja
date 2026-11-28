package main

import (
	"fmt"
	"math"
	"strconv"

	"github.com/gen2brain/iup-go/iup"
	"github.com/gen2brain/struja"
)

type displayView struct {
	box                        iup.Ihandle
	screen, screenValue        iup.Ihandle
	keyboard, keyboardValue    iup.Ihandle
	keyboardFrame              iup.Ihandle
	awakeScreen, awakeSleep    iup.Ihandle
	backlight                  struja.Backlight
	hasBacklight               bool
	keyboardLevel, keyboardMax int
}

func newDisplayView() *displayView {
	v := &displayView{}
	v.screen = iup.Val("HORIZONTAL").SetAttributes("EXPAND=HORIZONTAL, STEP=0.05, PAGESTEP=0.1")
	v.screenValue = iup.Label("100%").SetAttributes("SIZE=24x")
	v.screen.SetCallback("VALUECHANGED_CB", iup.ValueChangedFunc(func(ih iup.Ihandle) int {
		v.setScreen(float64(ih.GetFloat("VALUE")))
		return iup.DEFAULT
	}))
	screen := iup.Frame(iup.Hbox(iup.Label("Brightness"), v.screen, v.screenValue).
		SetAttributes("NMARGIN=6x6, NGAP=8, ALIGNMENT=ACENTER")).SetAttribute("TITLE", "Screen")

	v.keyboard = iup.Val("HORIZONTAL").SetAttributes("EXPAND=HORIZONTAL")
	v.keyboardValue = iup.Label("Off").SetAttributes("SIZE=24x")
	v.keyboard.SetCallback("VALUECHANGED_CB", iup.ValueChangedFunc(func(ih iup.Ihandle) int {
		v.setKeyboard(int(math.Round(float64(ih.GetFloat("VALUE")))))
		return iup.DEFAULT
	}))
	v.keyboardFrame = iup.Frame(iup.Hbox(iup.Label("Backlight"), v.keyboard, v.keyboardValue).
		SetAttributes("NMARGIN=6x6, NGAP=8, ALIGNMENT=ACENTER")).SetAttribute("TITLE", "Keyboard")

	v.awakeScreen = iup.Toggle("Keep the screen on").SetAttributes("EXPAND=HORIZONTAL")
	v.awakeSleep = iup.Toggle("Do not suspend automatically").SetAttributes("EXPAND=HORIZONTAL")
	for _, t := range []iup.Ihandle{v.awakeScreen, v.awakeSleep} {
		t.SetCallback("ACTION", iup.ToggleActionFunc(func(iup.Ihandle, int) int {
			a.setKeepAwake(v.awakeScreen.GetAttribute("VALUE") == "ON", v.awakeSleep.GetAttribute("VALUE") == "ON")
			return iup.DEFAULT
		}))
	}
	awake := iup.Frame(iup.Vbox(v.awakeScreen, v.awakeSleep).SetAttributes("NMARGIN=6x6, NGAP=6")).SetAttribute("TITLE", "Keep awake")

	v.box = iup.Vbox(screen, v.keyboardFrame, awake).SetAttributes("NMARGIN=10x10, NGAP=10")
	return v
}

func (v *displayView) setScreen(percent float64) {
	if !v.hasBacklight {
		return
	}
	value := max(int(math.Round(percent/100*float64(v.backlight.Max))), max(v.backlight.Max/100, 1))
	if err := a.client.SetBacklight(v.backlight.Name, value); err != nil {
		v.screenValue.SetAttribute("TITLE", "-")
		v.screen.SetAttribute("TIP", err.Error())
		return
	}
	v.backlight.Brightness = value
	v.screenValue.SetAttribute("TITLE", fmt.Sprintf("%.0f%%", v.backlight.Percent()))
}

func (v *displayView) setKeyboard(level int) {
	level = min(max(level, 0), v.keyboardMax)
	v.keyboard.SetAttribute("VALUE", strconv.Itoa(level))
	if level == v.keyboardLevel {
		return
	}
	if err := a.client.SetKeyboardBacklight(level); err != nil {
		v.keyboard.SetAttribute("TIP", err.Error())
		return
	}
	v.keyboardLevel = level
	v.keyboardValue.SetAttribute("TITLE", keyboardTitle(level, v.keyboardMax))
}

func keyboardTitle(level, max int) string {
	if level == 0 {
		return "Off"
	}
	return fmt.Sprintf("%d of %d", level, max)
}

// updateScreen reads the screen backlight, which changes with the brightness keys without any signal.
func (v *displayView) updateScreen() {
	bl, err := a.sys.Backlights()
	v.hasBacklight = err == nil && len(bl) > 0
	v.screen.SetAttribute("ACTIVE", yesNo(v.hasBacklight))
	if !v.hasBacklight {
		v.screenValue.SetAttribute("TITLE", "-")
		return
	}
	v.backlight = bl[0]
	v.screen.SetAttribute("MAX", "100")
	v.screen.SetAttribute("VALUE", strconv.FormatFloat(v.backlight.Percent(), 'f', 1, 64))
	v.screenValue.SetAttribute("TITLE", fmt.Sprintf("%.0f%%", v.backlight.Percent()))
}

func (v *displayView) update() {
	if v == nil {
		return
	}
	v.updateScreen()
	level, maxLevel, err := a.client.KeyboardBacklight()
	has := err == nil && maxLevel > 0
	setShown(v.keyboardFrame, has)
	if has {
		v.keyboardLevel, v.keyboardMax = level, maxLevel
		v.keyboard.SetAttribute("MAX", strconv.Itoa(maxLevel))
		v.keyboard.SetAttribute("STEP", strconv.FormatFloat(1/float64(maxLevel), 'g', -1, 64))
		v.keyboard.SetAttribute("PAGESTEP", strconv.FormatFloat(1/float64(maxLevel), 'g', -1, 64))
		v.keyboard.SetAttribute("VALUE", strconv.Itoa(level))
		v.keyboardValue.SetAttribute("TITLE", keyboardTitle(level, maxLevel))
	}
	v.awakeScreen.SetAttribute("VALUE", onOff(a.keepScreen))
	v.awakeSleep.SetAttribute("VALUE", onOff(a.keepSleep))
}

func yesNo(b bool) string {
	if b {
		return "YES"
	}
	return "NO"
}

// setShown shows h, or hides it and takes it out of the layout.
func setShown(h iup.Ihandle, on bool) {
	if h.GetAttribute("FLOATING") == yesNo(!on) {
		return
	}
	h.SetAttribute("VISIBLE", yesNo(on))
	h.SetAttribute("FLOATING", yesNo(!on))
	iup.Refresh(h)
}

func onOff(b bool) string {
	if b {
		return "ON"
	}
	return "OFF"
}

// setKeepAwake holds a logind inhibitor for what is asked and releases it otherwise.
func (a *app) setKeepAwake(screen, sleep bool) {
	if a.inhibit != nil {
		a.inhibit.Close()
		a.inhibit = nil
	}
	a.keepScreen, a.keepSleep = screen, sleep
	what := ""
	switch {
	case screen && sleep:
		what = "idle:sleep"
	case screen:
		what = "idle"
	case sleep:
		what = "sleep"
	}
	if what != "" {
		f, err := a.client.Inhibit(what, "Struja", "Kept awake from Struja", "block")
		if err != nil {
			a.keepScreen, a.keepSleep = false, false
			iup.MessageError(a.dlg, "Cannot keep the system awake: "+err.Error())
		} else {
			a.inhibit = f
		}
	}
	a.displayTab.update()
	a.updateTray()
}
