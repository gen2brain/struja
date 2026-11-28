package main

import (
	"github.com/gen2brain/iup-go/iup"
	"github.com/gen2brain/struja"
)

type performanceView struct {
	box      iup.Ihandle
	profiles iup.Ihandle
	buttons  map[string]iup.Ihandle
	note     iup.Ihandle
	key      string
}

var degradedReasons = map[string]string{
	"lap-detected":               "the laptop is on a lap",
	"high-operating-temperature": "the temperature is high",
}

func newPerformanceView() *performanceView {
	v := &performanceView{buttons: map[string]iup.Ihandle{}}
	v.profiles = iup.Hbox().SetAttributes("NGAP=12")
	v.note = iup.Label("").SetAttributes("EXPAND=HORIZONTAL")
	frame := iup.Frame(iup.Vbox(iup.Radio(v.profiles), v.note).SetAttributes("NMARGIN=6x6, NGAP=6")).SetAttribute("TITLE", "Power profile")
	v.box = iup.Vbox(frame).SetAttributes("NMARGIN=10x10, NGAP=10")
	return v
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
		v.note.SetAttribute("TITLE", "power-profiles-daemon is not running.")
	case p.Degraded != "":
		reason := degradedReasons[p.Degraded]
		if reason == "" {
			reason = p.Degraded
		}
		v.note.SetAttribute("TITLE", "Performance is limited because "+reason+".")
	default:
		v.note.SetAttribute("TITLE", "")
	}
}
