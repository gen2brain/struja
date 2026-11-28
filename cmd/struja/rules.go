package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gen2brain/iup-go/iup"
	"github.com/gen2brain/struja"
)

type ruleConfig struct {
	Active string           `json:"active"`
	Sets   []struja.RuleSet `json:"sets"`
}

func defaultRules() ruleConfig {
	return ruleConfig{Active: "Default", Sets: []struja.RuleSet{{Name: "Default", Rules: []struja.Rule{
		{Name: "Low battery", Enabled: true, Trigger: struja.BatteryBelow, Value: 10, Notify: "The battery is low."},
		{Name: "Critical battery", Enabled: true, Trigger: struja.BatteryBelow, Value: 5, Notify: "The battery is almost empty, plug in the charger."},
	}}}}
}

func rulesPath() string {
	return filepath.Join(iup.GetGlobal("CONFIGDIR"), "struja", "rules.json")
}

func loadRules() ruleConfig {
	data, err := os.ReadFile(rulesPath())
	if err != nil {
		return defaultRules()
	}
	var c ruleConfig
	if err := json.Unmarshal(data, &c); err != nil || len(c.Sets) == 0 {
		return defaultRules()
	}
	return c
}

func (c ruleConfig) save() error {
	if err := os.MkdirAll(filepath.Dir(rulesPath()), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := rulesPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, rulesPath())
}

func (c *ruleConfig) active() *struja.RuleSet {
	for i := range c.Sets {
		if c.Sets[i].Name == c.Active {
			return &c.Sets[i]
		}
	}
	return &c.Sets[0]
}

var triggerTitles = map[struja.Trigger]string{
	struja.BatteryBelow:     "Battery at or below",
	struja.BatteryAbove:     "Battery charged to",
	struja.ACConnected:      "Charger plugged in",
	struja.ACDisconnected:   "Charger unplugged",
	struja.OnBatteryFor:     "On battery for",
	struja.TemperatureAbove: "Temperature at or above",
	struja.LidClosed:        "Lid closed",
	struja.LidOpened:        "Lid opened",
	struja.Resumed:          "Woke from sleep",
}

func triggerUnit(t struja.Trigger) string {
	switch t {
	case struja.OnBatteryFor:
		return "minutes"
	case struja.TemperatureAbove:
		return "°C"
	}
	return "%"
}

var systemActions = []struja.Action{"", struja.Suspend, struja.Hibernate, struja.PowerOff}

var systemTitles = map[struja.Action]string{"": "Nothing", struja.Suspend: "Suspend", struja.Hibernate: "Hibernate", struja.PowerOff: "Power off"}

// describe summarizes a rule in one line, "Battery at or below 10%: notify, suspend".
func describe(r struja.Rule) string {
	s := triggerTitles[r.Trigger]
	if r.Trigger.HasValue() {
		unit := triggerUnit(r.Trigger)
		if unit == "%" {
			s += fmt.Sprintf(" %g%%", r.Value)
		} else {
			s += fmt.Sprintf(" %g %s", r.Value, unit)
		}
	}
	var acts []string
	if r.Notify != "" {
		acts = append(acts, "notify")
	}
	if r.Command != "" {
		acts = append(acts, "run "+r.Command)
	}
	if r.Profile != "" {
		acts = append(acts, strings.ToLower(profileTitle(r.Profile)))
	}
	if r.Brightness > 0 {
		acts = append(acts, fmt.Sprintf("brightness %d%%", r.Brightness))
	}
	if r.System != "" {
		acts = append(acts, strings.ToLower(systemTitles[r.System]))
	}
	if len(acts) > 0 {
		s += ": " + strings.Join(acts, ", ")
	}
	return s
}

// powerState collects what the rules look at.
func (a *app) powerState() struja.PowerState {
	_, closed, _ := a.client.Lid()
	st := struja.PowerState{
		Time:      time.Now(),
		Percent:   a.display.Percentage,
		Charging:  a.display.State == struja.StateCharging,
		OnBattery: a.onBattery,
		LidClosed: closed,
		Resumed:   a.resumed,
	}
	temps, _ := a.sys.Sensors()
	for _, t := range temps {
		st.Temperature = max(st.Temperature, t.Celsius)
	}
	a.resumed = false
	return st
}

// runRules evaluates the active rule set and runs the rules that fire.
func (a *app) runRules() {
	if !a.display.Present && len(a.batteries) == 0 {
		return
	}
	set := a.rules.active()
	st := a.powerState()
	for _, i := range a.engine.Evaluate(set.Rules, st) {
		a.runRule(set.Rules[i], st)
	}
}

func (a *app) runRule(r struja.Rule, st struja.PowerState) {
	log.Printf("rule %q fired", r.Name)
	if r.Notify != "" {
		n := iup.Notify()
		n.SetAttribute("TITLE", r.Name)
		n.SetAttribute("BODY", r.Notify)
		n.SetAttribute("ICON", "struja-app")
		n.SetCallback("DISMISS_CB", iup.NotifyDismissFunc(func(ih iup.Ihandle, _ int) int {
			ih.Destroy()
			return iup.DEFAULT
		}))
		n.SetAttribute("SHOW", "YES")
	}
	if r.Command != "" {
		cmd := exec.Command("sh", "-c", r.Command)
		state := map[struja.DeviceState]string{
			struja.StateCharging:      "charging",
			struja.StateDischarging:   "discharging",
			struja.StateFullyCharged:  "full",
			struja.StatePendingCharge: "not-charging",
		}[a.display.State]
		if state == "" {
			state = "unknown"
		}
		cmd.Env = append(os.Environ(),
			"STRUJA_RULE="+r.Name,
			"STRUJA_PERCENT="+strconv.Itoa(int(st.Percent)),
			"STRUJA_STATE="+state,
			"STRUJA_ON_BATTERY="+map[bool]string{true: "1", false: "0"}[st.OnBattery],
		)
		if err := cmd.Start(); err != nil {
			log.Printf("rule %q: %v", r.Name, err)
		} else {
			go cmd.Wait()
		}
	}
	if r.Profile != "" {
		if err := a.client.SetProfile(r.Profile); err != nil {
			log.Printf("rule %q: %v", r.Name, err)
		}
	}
	if r.Brightness > 0 {
		a.displayTab.updateScreen()
		a.displayTab.setScreen(float64(r.Brightness))
	}
	if r.System != "" {
		if err := a.client.Do(r.System, false); err != nil {
			log.Printf("rule %q: %v", r.Name, err)
		}
	}
}

type rulesView struct {
	box, sets, list, policy iup.Ihandle
}

func newRulesView() *rulesView {
	v := &rulesView{}
	v.sets = iup.List().SetAttributes("DROPDOWN=YES, EXPAND=HORIZONTAL")
	v.sets.SetCallback("ACTION", iup.ListActionFunc(func(_ iup.Ihandle, text string, _, state int) int {
		if state == 1 && text != a.rules.Active {
			a.rules.Active = text
			a.rulesChanged()
		}
		return iup.DEFAULT
	}))
	newSet := button("New", func() {
		if name, ok := askName("New rule set", ""); ok {
			a.rules.Sets = append(a.rules.Sets, struja.RuleSet{Name: name})
			a.rules.Active = name
			a.rulesChanged()
		}
	})
	rename := button("Rename", func() {
		set := a.rules.active()
		if name, ok := askName("Rename rule set", set.Name); ok {
			set.Name = name
			a.rules.Active = name
			a.rulesChanged()
		}
	})
	remove := button("Delete", func() {
		if len(a.rules.Sets) < 2 {
			iup.MessageError(a.dlg, "The last rule set cannot be deleted.")
			return
		}
		a.rules.Sets = slices.DeleteFunc(a.rules.Sets, func(s struja.RuleSet) bool { return s.Name == a.rules.Active })
		a.rules.Active = a.rules.Sets[0].Name
		a.rulesChanged()
	})
	sets := iup.Hbox(iup.Label("Rule set"), v.sets, newSet, rename, remove).SetAttributes("NGAP=6, ALIGNMENT=ACENTER")

	v.list = iup.List().SetAttributes("EXPAND=YES, VISIBLELINES=8")
	v.list.SetCallback("DBLCLICK_CB", iup.DblclickFunc(func(iup.Ihandle, int, string) int {
		v.edit()
		return iup.DEFAULT
	}))
	buttons := iup.Vbox(
		button("Add", func() {
			r := struja.Rule{Name: "New rule", Enabled: true, Trigger: struja.BatteryBelow, Value: 15}
			if editRule(&r) {
				set := a.rules.active()
				set.Rules = append(set.Rules, r)
				a.rulesChanged()
			}
		}),
		button("Edit", v.edit),
		button("Remove", func() {
			if i := listIndex(v.list); i < len(a.rules.active().Rules) && v.list.GetAttribute("VALUE") != "0" {
				set := a.rules.active()
				set.Rules = slices.Delete(set.Rules, i, i+1)
				a.rulesChanged()
			}
		}),
		button("Up", func() { v.move(-1) }),
		button("Down", func() { v.move(1) }),
	).SetAttributes("NGAP=4, NORMALIZESIZE=HORIZONTAL")
	rules := iup.Frame(iup.Hbox(v.list, buttons).SetAttributes("NMARGIN=6x6, NGAP=6")).SetAttribute("TITLE", "Rules")

	v.policy = iup.Label("").SetAttributes("SIZE=200x, EXPAND=HORIZONTAL, WORDWRAP=YES")
	v.box = iup.Vbox(sets, rules, v.policy).SetAttributes("NMARGIN=10x10, NGAP=10")
	return v
}

func button(title string, fn func()) iup.Ihandle {
	return iup.Button(title).SetAttributes("PADDING=8x2").SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		fn()
		return iup.DEFAULT
	}))
}

func askName(title, name string) (string, bool) {
	v, ret := iup.GetText(title, name, 64)
	v = strings.TrimSpace(v)
	if ret != 1 || v == "" {
		return "", false
	}
	if v != name && slices.ContainsFunc(a.rules.Sets, func(s struja.RuleSet) bool { return s.Name == v }) {
		iup.MessageError(a.dlg, "A rule set named "+v+" exists.")
		return "", false
	}
	return v, true
}

func (v *rulesView) edit() {
	set := a.rules.active()
	i := listIndex(v.list)
	if v.list.GetAttribute("VALUE") == "0" || i >= len(set.Rules) {
		return
	}
	r := set.Rules[i]
	if editRule(&r) {
		set.Rules[i] = r
		a.rulesChanged()
		v.list.SetAttribute("VALUE", strconv.Itoa(i+1))
	}
}

func (v *rulesView) move(delta int) {
	set := a.rules.active()
	i := listIndex(v.list)
	j := i + delta
	if v.list.GetAttribute("VALUE") == "0" || j < 0 || j >= len(set.Rules) {
		return
	}
	set.Rules[i], set.Rules[j] = set.Rules[j], set.Rules[i]
	a.rulesChanged()
	v.list.SetAttribute("VALUE", strconv.Itoa(j+1))
}

func (v *rulesView) update() {
	if v == nil {
		return
	}
	v.sets.SetAttribute("REMOVEITEM", "ALL")
	for i, s := range a.rules.Sets {
		v.sets.SetAttribute("APPENDITEM", s.Name)
		if s.Name == a.rules.Active {
			v.sets.SetAttribute("VALUE", strconv.Itoa(i+1))
		}
	}
	sel := v.list.GetAttribute("VALUE")
	v.list.SetAttribute("REMOVEITEM", "ALL")
	for _, r := range a.rules.active().Rules {
		item := r.Name + ": " + describe(r)
		if !r.Enabled {
			item = "(off) " + item
		}
		v.list.SetAttribute("APPENDITEM", item)
	}
	v.list.SetAttribute("VALUE", sel)

	p, err := a.sys.UPowerPolicy()
	if err != nil {
		v.policy.SetAttribute("TITLE", "")
		return
	}
	text := fmt.Sprintf("UPower warns at %g%% and %g%% and runs %s at %g%% on its own.", p.Low, p.Critical, p.CriticalAction, p.Action)
	for _, r := range a.rules.active().Rules {
		if r.Enabled && r.Trigger == struja.BatteryBelow && r.Value <= p.Action {
			text += fmt.Sprintf(" The rule %q at %g%% comes too late.", r.Name, r.Value)
		}
	}
	v.policy.SetAttribute("TITLE", text)
}

// rulesChanged saves the rules, restarts the engine for them and shows them.
func (a *app) rulesChanged() {
	if err := a.rules.save(); err != nil {
		iup.MessageError(a.dlg, err.Error())
	}
	a.engine.Reset()
	a.rulesTab.update()
}

// editRule shows the rule editor; it returns true when the rule was changed.
func editRule(r *struja.Rule) bool {
	name := iup.Text().SetAttributes("EXPAND=HORIZONTAL")
	name.SetAttribute("VALUE", r.Name)
	enabled := iup.Toggle("Enabled").SetAttribute("VALUE", onOff(r.Enabled))

	titles := make([]string, len(struja.Triggers))
	for i, t := range struja.Triggers {
		titles[i] = triggerTitles[t]
	}
	trigger := dropdown(titles...)
	trigger.SetAttribute("VALUE", strconv.Itoa(max(slices.Index(struja.Triggers, r.Trigger), 0)+1))
	value := iup.Text().SetAttributes("SPIN=YES, SPINMIN=1, SPINMAX=200, VISIBLECOLUMNS=4")
	value.SetAttribute("VALUE", strconv.Itoa(int(r.Value)))
	unit := iup.Label("").SetAttributes("SIZE=40x")
	syncTrigger := func() {
		t := struja.Triggers[listIndex(trigger)]
		value.SetAttribute("ACTIVE", yesNo(t.HasValue()))
		unit.SetAttribute("TITLE", map[bool]string{true: triggerUnit(t), false: ""}[t.HasValue()])
	}
	trigger.SetCallback("ACTION", iup.ListActionFunc(func(iup.Ihandle, string, int, int) int {
		syncTrigger()
		return iup.DEFAULT
	}))
	syncTrigger()

	notify := iup.Text().SetAttributes("EXPAND=HORIZONTAL")
	notify.SetAttribute("VALUE", r.Notify)
	command := iup.Text().SetAttributes("EXPAND=HORIZONTAL")
	command.SetAttribute("VALUE", r.Command)
	profiles := []string{"", struja.ProfilePowerSaver, struja.ProfileBalanced, struja.ProfilePerformance}
	profile := dropdown("Keep", profileTitle(struja.ProfilePowerSaver), profileTitle(struja.ProfileBalanced), profileTitle(struja.ProfilePerformance))
	profile.SetAttribute("VALUE", strconv.Itoa(max(slices.Index(profiles, r.Profile), 0)+1))
	brightness := iup.Text().SetAttributes("SPIN=YES, SPINMIN=0, SPINMAX=100, VISIBLECOLUMNS=4")
	brightness.SetAttribute("VALUE", strconv.Itoa(r.Brightness))
	systemNames := make([]string, len(systemActions))
	for i, s := range systemActions {
		systemNames[i] = systemTitles[s]
	}
	system := dropdown(systemNames...)
	system.SetAttribute("VALUE", strconv.Itoa(max(slices.Index(systemActions, r.System), 0)+1))

	grid := iup.GridBox(
		iup.Label("Name:"), name,
		iup.Label("When:"), iup.Hbox(trigger, value, unit).SetAttributes("NGAP=6, ALIGNMENT=ACENTER"),
		iup.Label("Notify:"), notify,
		iup.Label("Run command:"), command,
		iup.Label("Power profile:"), profile,
		iup.Label("Brightness:"), iup.Hbox(brightness, iup.Label("% (0 keeps it)")).SetAttributes("NGAP=6, ALIGNMENT=ACENTER"),
		iup.Label("Then:"), system,
	).SetAttributes("NUMDIV=2, SIZELIN=-1, SIZECOL=-1, ALIGNMENTLIN=ACENTER, NGAPLIN=8, NGAPCOL=10, EXPANDCHILDREN=HORIZONTAL")

	changed := false
	ok := iup.Button("OK").SetAttributes("PADDING=12x2")
	cancel := iup.Button("Cancel").SetAttributes("PADDING=12x2")
	dlg := iup.Dialog(iup.Vbox(grid, enabled, iup.Hbox(iup.Fill(), ok, cancel).SetAttributes("NGAP=8")).
		SetAttributes("NMARGIN=14x14, NGAP=12")).SetAttributes(map[string]string{"TITLE": "Rule", "PARENTDIALOG": "struja"})
	dlg.SetAttributeHandle("DEFAULTENTER", ok)
	dlg.SetAttributeHandle("DEFAULTESC", cancel)
	cancel.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int { return iup.CLOSE }))
	ok.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		r.Name = strings.TrimSpace(name.GetAttribute("VALUE"))
		if r.Name == "" {
			r.Name = "Rule"
		}
		r.Enabled = enabled.GetAttribute("VALUE") == "ON"
		r.Trigger = struja.Triggers[listIndex(trigger)]
		r.Value = 0
		if r.Trigger.HasValue() {
			v, _ := strconv.Atoi(value.GetAttribute("VALUE"))
			r.Value = float64(v)
		}
		r.Notify = strings.TrimSpace(notify.GetAttribute("VALUE"))
		r.Command = strings.TrimSpace(command.GetAttribute("VALUE"))
		r.Profile = profiles[listIndex(profile)]
		r.Brightness, _ = strconv.Atoi(brightness.GetAttribute("VALUE"))
		r.System = systemActions[listIndex(system)]
		changed = true
		return iup.CLOSE
	}))
	iup.Popup(dlg, iup.CENTERPARENT, iup.CENTERPARENT)
	dlg.Destroy()
	return changed
}
