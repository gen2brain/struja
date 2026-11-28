package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/gen2brain/iup-go/iup"
	"github.com/gen2brain/struja"
)

type settings struct {
	StartHidden bool `json:"start_hidden"`
}

func settingsPath() string {
	return filepath.Join(iup.GetGlobal("CONFIGDIR"), "struja", "settings.json")
}

func loadSettings() settings {
	var s settings
	if data, err := os.ReadFile(settingsPath()); err == nil {
		json.Unmarshal(data, &s)
	}
	return s
}

func (s settings) save() error {
	if err := os.MkdirAll(filepath.Dir(settingsPath()), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(settingsPath(), data, 0o644)
}

func autostartPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "autostart", appID+".desktop")
}

func autostartEnabled() bool {
	_, err := os.Stat(autostartPath())
	return err == nil
}

func setAutostart(on bool) error {
	path := autostartPath()
	if path == "" {
		return errors.New("no configuration directory")
	}
	if !on {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	exe, err := executable()
	if err != nil {
		return err
	}
	entry := strings.Replace(desktopEntry, "\nExec=struja\n", "\nExec="+execQuote(exe)+"\n", 1) + "X-GNOME-Autostart-enabled=true\n"
	return writeFile(path, []byte(entry))
}

type settingsView struct {
	box, login, hidden, helper iup.Ihandle
}

func newSettingsView() *settingsView {
	v := &settingsView{}
	v.login = iup.Toggle("Start at login").SetAttributes("EXPAND=HORIZONTAL")
	v.login.SetCallback("ACTION", iup.ToggleActionFunc(func(_ iup.Ihandle, state int) int {
		if err := setAutostart(state == 1); err != nil {
			iup.MessageError(a.dlg, err.Error())
		}
		v.update()
		return iup.DEFAULT
	}))
	v.hidden = iup.Toggle("Start hidden in the tray").SetAttributes("EXPAND=HORIZONTAL")
	v.hidden.SetCallback("ACTION", iup.ToggleActionFunc(func(_ iup.Ihandle, state int) int {
		a.settings.StartHidden = state == 1
		if err := a.settings.save(); err != nil {
			iup.MessageError(a.dlg, err.Error())
		}
		return iup.DEFAULT
	}))
	startup := iup.Frame(iup.Vbox(v.login, v.hidden).SetAttributes("NMARGIN=6x6, NGAP=6")).SetAttribute("TITLE", "Startup")

	v.helper = iup.Label("").SetAttributes("SIZE=200x, EXPAND=HORIZONTAL, WORDWRAP=YES")
	helper := iup.Frame(iup.Vbox(v.helper).SetAttributes("NMARGIN=6x6")).SetAttribute("TITLE", "Helper")

	about := iup.Frame(iup.Vbox(iup.Label("Struja "+appVersion).SetAttributes("EXPAND=HORIZONTAL")).SetAttributes("NMARGIN=6x6")).SetAttribute("TITLE", "About")
	v.box = iup.Vbox(startup, helper, about).SetAttributes("NMARGIN=10x10, NGAP=10")
	return v
}

func (v *settingsView) update() {
	if v == nil {
		return
	}
	v.login.SetAttribute("VALUE", onOff(autostartEnabled()))
	v.hidden.SetAttribute("VALUE", onOff(a.settings.StartHidden))
	version, err := a.client.HelperVersion()
	switch {
	case err == nil:
		v.helper.SetAttribute("TITLE", "Installed, version "+version+". It reads the processor power and changes the charge limit, turbo, frequency limits and the fan.")
	case errors.Is(err, struja.ErrNoHelper):
		v.helper.SetAttribute("TITLE", "Not installed. The helper reads the processor power and changes the charge limit, turbo, frequency limits and the fan. Install it with: sudo struja install-helper")
	default:
		v.helper.SetAttribute("TITLE", helperMessage(err))
	}
}
