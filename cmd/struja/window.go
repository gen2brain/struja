package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/gen2brain/iup-go/iup"
	"github.com/gen2brain/struja"
)

type batteryHistory struct {
	name   string
	points []struja.HistoryPoint
}

type batteryView struct {
	box                         iup.Ihandle
	image, percent, state, rate iup.Ihandle
	kind, span, canvas          iup.Ihandle
	table, devices, limits      iup.Ihandle
	limitRows                   map[string][2]iup.Ihandle
	tableKey                    string
	cells                       map[string]iup.Ihandle
	history                     []batteryHistory
	fetched                     time.Time
}

var spans = []struct {
	title string
	d     time.Duration
}{{"1 hour", time.Hour}, {"6 hours", 6 * time.Hour}, {"24 hours", 24 * time.Hour}, {"7 days", 7 * 24 * time.Hour}}

func mainDialog() iup.Ihandle {
	a.battery = newBatteryView()
	a.displayTab = newDisplayView()
	a.performance = newPerformanceView()
	a.rulesTab = newRulesView()
	a.settingsTab = newSettingsView()
	tabs := iup.Tabs(a.battery.box, a.displayTab.box, a.performance.box, a.rulesTab.box, a.settingsTab.box)
	for i, title := range []string{"Battery", "Display", "Performance", "Rules", "Settings"} {
		tabs.SetAttribute("TABTITLE"+strconv.Itoa(i), title)
	}

	dlg := iup.Dialog(iup.Vbox(tabs).SetAttributes("NMARGIN=8x8")).SetAttributes(map[string]string{
		"TITLE": "Struja",
		"ICON":  "struja-app",
	})
	dlg.SetHandle("struja")
	dlg.SetCallback("CLOSE_CB", iup.CloseFunc(func(iup.Ihandle) int {
		hideDialog()
		return iup.IGNORE
	}))
	dlg.SetCallback("POSTMESSAGE_CB", iup.PostMessageFunc(func(_ iup.Ihandle, _ string, _ int, p any) int {
		if fn, ok := p.(func()); ok {
			fn()
		}
		return iup.DEFAULT
	}))
	dlg.SetCallback("K_ANY", iup.KAnyFunc(func(_ iup.Ihandle, key int) int {
		if key == iup.K_ESC {
			hideDialog()
		}
		return iup.DEFAULT
	}))
	return dlg
}

func dropdown(items ...string) iup.Ihandle {
	l := iup.List().SetAttributes("DROPDOWN=YES")
	for i, it := range items {
		l.SetAttribute(strconv.Itoa(i+1), it)
	}
	l.SetAttribute("VALUE", "1")
	return l
}

func listIndex(l iup.Ihandle) int {
	i, _ := strconv.Atoi(l.GetAttribute("VALUE"))
	return max(i-1, 0)
}

func newBatteryView() *batteryView {
	v := &batteryView{cells: map[string]iup.Ihandle{}, limitRows: map[string][2]iup.Ihandle{}, tableKey: "-"}
	v.image = iup.Label("")
	v.percent = iup.Label("").SetAttributes("FONTSTYLE=Bold, FONTSIZE=26, EXPAND=HORIZONTAL")
	v.state = iup.Label("").SetAttributes("EXPAND=HORIZONTAL")
	v.rate = iup.Label("").SetAttributes("EXPAND=HORIZONTAL")
	summary := iup.Hbox(v.image, iup.Vbox(v.percent, v.state, v.rate).SetAttributes("NGAP=2")).SetAttributes("NGAP=12, ALIGNMENT=ACENTER")

	titles := make([]string, len(spans))
	for i, s := range spans {
		titles[i] = s.title
	}
	v.kind = dropdown("Charge", "Power")
	v.span = dropdown(titles...)
	v.span.SetAttribute("VALUE", "3")
	v.canvas = iup.Canvas().SetAttributes("SIZE=300x70, BORDER=NO, EXPAND=YES")
	v.canvas.SetCallback("ACTION", iup.ActionFunc(func(ih iup.Ihandle) int {
		v.draw(ih)
		return iup.DEFAULT
	}))
	changed := iup.ListActionFunc(func(_ iup.Ihandle, _ string, _, state int) int {
		if state == 1 {
			v.fetched = time.Time{}
			v.update()
		}
		return iup.DEFAULT
	})
	v.kind.SetCallback("ACTION", changed)
	v.span.SetCallback("ACTION", changed)
	history := iup.Frame(iup.Vbox(
		iup.Hbox(iup.Label("Show"), v.kind, iup.Label("over the last"), v.span).SetAttributes("NGAP=6, ALIGNMENT=ACENTER"),
		v.canvas,
	).SetAttributes("NMARGIN=6x6, NGAP=6")).SetAttribute("TITLE", "History")

	v.table = iup.Frame(iup.Vbox().SetAttributes("NMARGIN=6x6")).SetAttribute("TITLE", "Batteries")
	v.devices = iup.Label("").SetAttributes("EXPAND=HORIZONTAL")
	devices := iup.Frame(iup.Vbox(v.devices).SetAttributes("NMARGIN=6x6")).SetAttribute("TITLE", "Other devices")

	v.limits = iup.Frame(iup.Vbox().SetAttributes("NMARGIN=6x6, NGAP=6")).SetAttribute("TITLE", "Charge limit")
	v.box = iup.Vbox(summary, history, v.table, v.limits, devices).SetAttributes("NMARGIN=10x10, NGAP=10")
	return v
}

var batteryRows = []string{"Charge", "State", "Health", "Cycles", "Energy", "Design capacity", "Voltage", "Charge limit", "Model"}

func (v *batteryView) rebuildTable(batteries []struja.Device) {
	key := ""
	for _, b := range batteries {
		key += string(b.Path) + ";"
	}
	if key == v.tableKey {
		return
	}
	v.tableKey = key
	box := iup.GetChild(v.table, 0)
	for child := iup.GetChild(box, 0); child != 0; child = iup.GetChild(box, 0) {
		child.Destroy()
	}
	clear(v.cells)
	if len(batteries) == 0 {
		iup.Append(box, iup.Label("No battery").SetAttributes("EXPAND=HORIZONTAL"))
	} else {
		grid := iup.GridBox().SetAttributes(fmt.Sprintf("NUMDIV=%d, SIZELIN=-1, SIZECOL=-1, NGAPLIN=4, NGAPCOL=16", len(batteries)+1))
		iup.Append(grid, iup.Label(""))
		for _, b := range batteries {
			iup.Append(grid, iup.Label(b.NativePath).SetAttribute("FONTSTYLE", "Bold"))
		}
		for _, row := range batteryRows {
			iup.Append(grid, iup.Label(row+":"))
			for _, b := range batteries {
				cell := iup.Label("").SetAttribute("EXPAND", "HORIZONTAL")
				v.cells[string(b.Path)+"/"+row] = cell
				iup.Append(grid, cell)
			}
		}
		iup.Append(box, grid)
	}
	v.rebuildLimits(batteries)
	if iup.GetDialog(v.box) != 0 && v.box.GetAttribute("WID") != "" {
		iup.Map(box)
		iup.Map(iup.GetChild(v.limits, 0))
		iup.Refresh(v.box)
	}
}

func (v *batteryView) rebuildLimits(batteries []struja.Device) {
	box := iup.GetChild(v.limits, 0)
	for child := iup.GetChild(box, 0); child != 0; child = iup.GetChild(box, 0) {
		child.Destroy()
	}
	clear(v.limitRows)
	for _, b := range batteries {
		if _, _, ok := a.sys.ChargeThresholds(b.NativePath); !ok {
			continue
		}
		name := b.NativePath
		start := iup.Text().SetAttributes("SPIN=YES, SPINMIN=0, SPINMAX=99, VISIBLECOLUMNS=3")
		end := iup.Text().SetAttributes("SPIN=YES, SPINMIN=1, SPINMAX=100, VISIBLECOLUMNS=3")
		apply := iup.Button("Apply").SetAttributes("PADDING=8x2")
		apply.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
			s, _ := strconv.Atoi(start.GetAttribute("VALUE"))
			e, _ := strconv.Atoi(end.GetAttribute("VALUE"))
			a.setChargeLimit(name, s, e)
			return iup.DEFAULT
		}))
		none := iup.Button("No limit").SetAttributes("PADDING=8x2")
		none.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
			a.setChargeLimit(name, 0, 100)
			return iup.DEFAULT
		}))
		v.limitRows[name] = [2]iup.Ihandle{start, end}
		iup.Append(box, iup.Hbox(iup.Label(name+": start charging below"), start, iup.Label("%, stop at"), end, iup.Label("%"), apply, none).
			SetAttributes("NGAP=6, ALIGNMENT=ACENTER"))
	}
	if len(v.limitRows) == 0 {
		iup.Append(box, iup.Label("The batteries have no charge thresholds.").SetAttributes("EXPAND=HORIZONTAL"))
	}
}

func (a *app) setChargeLimit(battery string, start, end int) {
	if err := a.client.SetChargeThresholds(battery, start, end); err != nil {
		iup.MessageError(a.dlg, helperMessage(err))
	}
	a.refresh()
}

func (a *app) chargeLimit(b struja.Device) string {
	start, end, ok := a.sys.ChargeThresholds(b.NativePath)
	switch {
	case ok && (start > 0 || end < 100):
		if start > 0 {
			return fmt.Sprintf("%d%% to %d%%", start, end)
		}
		return fmt.Sprintf("up to %d%%", end)
	case b.ChargeThresholdSupported && b.ChargeThresholdEnabled:
		return fmt.Sprintf("%d%% to %d%%", b.ChargeStartThreshold, b.ChargeEndThreshold)
	case ok || b.ChargeThresholdSupported:
		return "Off"
	}
	return "Not supported"
}

func (v *batteryView) update() {
	if v == nil {
		return
	}
	d := a.display
	present := d.Present || len(a.batteries) > 0
	img := "struja-gauge"
	if old := iup.GetHandle(img); old != 0 {
		iup.SetHandle(img, 0)
		defer old.Destroy()
	}
	scale := screenScale()
	iup.ImageFromImage(renderSVG(batterySVG(d.Percentage, charging(d, a.onBattery), present), int(math.Round(72*scale)))).
		SetAttribute("SCALE", strconv.FormatFloat(scale, 'g', -1, 64)).SetHandle(img)
	v.image.SetAttribute("IMAGE", img)

	if a.err != nil {
		v.percent.SetAttribute("TITLE", "-")
		v.state.SetAttribute("TITLE", a.err.Error())
		v.rate.SetAttribute("TITLE", "")
	} else if !present {
		v.percent.SetAttribute("TITLE", "No battery")
		v.state.SetAttribute("TITLE", "")
		v.rate.SetAttribute("TITLE", "On AC power")
	} else {
		v.percent.SetAttribute("TITLE", fmt.Sprintf("%.0f%%", d.Percentage))
		v.state.SetAttribute("TITLE", strings.TrimPrefix(a.summary(), fmt.Sprintf("%.0f%%, ", d.Percentage)))
		source := "On AC power"
		if a.onBattery {
			source = "On battery"
		}
		if d.EnergyRate > 0 {
			source += fmt.Sprintf(", %.1f W", d.EnergyRate)
		}
		v.rate.SetAttribute("TITLE", source)
	}

	v.rebuildTable(a.batteries)
	for _, b := range a.batteries {
		cycles := "Unknown"
		if b.ChargeCycles >= 0 {
			cycles = strconv.Itoa(int(b.ChargeCycles))
		}
		values := map[string]string{
			"Charge":          fmt.Sprintf("%.0f%%", b.Percentage),
			"State":           b.State.String(),
			"Health":          fmt.Sprintf("%.0f%%", b.Health()),
			"Cycles":          cycles,
			"Energy":          fmt.Sprintf("%.1f of %.1f Wh", b.Energy, b.EnergyFull),
			"Design capacity": fmt.Sprintf("%.1f Wh", b.EnergyFullDesign),
			"Voltage":         fmt.Sprintf("%.2f V", b.Voltage),
			"Charge limit":    a.chargeLimit(b),
			"Model":           strings.TrimSpace(b.Vendor + " " + b.Model),
		}
		for row, val := range values {
			if cell := v.cells[string(b.Path)+"/"+row]; cell != 0 {
				cell.SetAttribute("TITLE", val)
			}
		}
	}

	for name, row := range v.limitRows {
		if start, end, ok := a.sys.ChargeThresholds(name); ok && iup.GetFocus() != row[0] && iup.GetFocus() != row[1] {
			row[0].SetAttribute("VALUE", strconv.Itoa(start))
			row[1].SetAttribute("VALUE", strconv.Itoa(end))
		}
	}

	var lines []string
	for _, p := range a.peripherals {
		line := strings.TrimSpace(p.Manufacturer + " " + p.Model)
		if line == "" {
			line = p.Name
		}
		switch {
		case p.Capacity >= 0:
			line += fmt.Sprintf(": %d%%", p.Capacity)
		case p.Level != "":
			line += ": " + p.Level
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		lines = []string{"None"}
	}
	v.devices.SetAttribute("TITLE", strings.Join(lines, "\n"))

	if time.Since(v.fetched) > time.Minute {
		kind := struja.HistoryCharge
		if listIndex(v.kind) == 1 {
			kind = struja.HistoryRate
		}
		v.history = v.history[:0]
		for _, b := range a.batteries {
			points, _ := a.client.History(b.Path, kind, spans[listIndex(v.span)].d, 240)
			v.history = append(v.history, batteryHistory{name: b.NativePath, points: points})
		}
		v.fetched = time.Now()
	}
	iup.Redraw(v.canvas, 0)
}

func parseRGB(s string) (r, g, b int) {
	fmt.Sscanf(s, "%d %d %d", &r, &g, &b)
	return
}

func (v *batteryView) draw(ih iup.Ihandle) {
	iup.DrawBegin(ih)
	defer iup.DrawEnd(ih)
	w, h := iup.DrawGetSize(ih)
	iup.DrawParentBackground(ih)

	fg := iup.GetGlobal("DLGFGCOLOR")
	r, g, b := parseRGB(fg)
	faint := fmt.Sprintf("%d %d %d 60", r, g, b)
	dim := fmt.Sprintf("%d %d %d 160", r, g, b)
	ih.SetAttribute("DRAWFONT", "")
	_, th := iup.DrawGetTextSize(ih, "0")

	power := listIndex(v.kind) == 1
	top := 0.0
	for _, bh := range v.history {
		for _, p := range bh.points {
			top = max(top, p.Value)
		}
	}
	unit := "%"
	if power {
		unit = " W"
		top = math.Max(5, math.Ceil(top/5)*5)
	} else {
		top = 100
	}
	label := func(val float64) string { return fmt.Sprintf("%.0f%s", val, unit) }
	lw, _ := iup.DrawGetTextSize(ih, label(top))
	left, right, bottom, topY := lw+8, w-8, h-th-6, th/2+2

	ih.SetAttribute("DRAWSTYLE", "STROKE")
	ih.SetAttribute("DRAWLINEWIDTH", "1")
	ih.SetAttribute("DRAWTEXTALIGNMENT", "ARIGHT")
	for i := 0; i <= 4; i++ {
		val := top * float64(i) / 4
		y := bottom - int(float64(bottom-topY)*float64(i)/4)
		ih.SetAttribute("DRAWCOLOR", faint)
		iup.DrawLine(ih, left, y, right, y)
		ih.SetAttribute("DRAWCOLOR", dim)
		iup.DrawText(ih, label(val), 0, y-th/2, lw, th)
	}

	span := spans[listIndex(v.span)].d
	now := time.Now()
	start := now.Add(-span)
	layout := "15:04"
	if span > 24*time.Hour {
		layout = "Jan 2"
	}
	ih.SetAttribute("DRAWCOLOR", dim)
	ih.SetAttribute("DRAWTEXTALIGNMENT", "ALEFT")
	iup.DrawText(ih, start.Format(layout), left, bottom+4, -1, -1)
	ih.SetAttribute("DRAWTEXTALIGNMENT", "ARIGHT")
	iup.DrawText(ih, "Now", left, bottom+4, right-left, th)

	x := func(t time.Time) float64 {
		return float64(left) + float64(right-left)*float64(t.Sub(start))/float64(span)
	}
	y := func(val float64) float64 {
		return float64(bottom) - float64(bottom-topY)*math.Min(val/top, 1)
	}
	colors := []string{"87 199 107", "88 166 255", "227 179 65", "219 97 162"}
	if power {
		colors[0], colors[1] = colors[1], colors[0]
	}
	drawn := 0
	for i, bh := range v.history {
		var pts [][2]float64
		for _, p := range bh.points {
			if !p.Time.Before(start) {
				pts = append(pts, [2]float64{x(p.Time), y(p.Value)})
			}
		}
		if len(pts) > 0 && pts[len(pts)-1][0] < float64(right) {
			pts = append(pts, [2]float64{float64(right), pts[len(pts)-1][1]})
		}
		if len(pts) < 2 {
			continue
		}
		color := colors[i%len(colors)]
		path := func() {
			iup.DrawPathBegin(ih)
			iup.DrawPathMoveToF(ih, pts[0][0], pts[0][1])
			for _, p := range pts[1:] {
				iup.DrawPathLineToF(ih, p[0], p[1])
			}
		}
		if len(v.history) == 1 {
			path()
			iup.DrawPathLineToF(ih, pts[len(pts)-1][0], float64(bottom))
			iup.DrawPathLineToF(ih, pts[0][0], float64(bottom))
			iup.DrawPathClose(ih)
			iup.DrawSetSourceSolid(ih, color+" 60")
			iup.DrawPathFill(ih, iup.DRAW_RULE_WINDING)
		}
		path()
		ih.SetAttribute("DRAWLINEWIDTH", "2")
		iup.DrawSetSourceSolid(ih, color)
		iup.DrawPathStroke(ih)
		if len(v.history) > 1 {
			lx := left + 8 + drawn*70
			ih.SetAttribute("DRAWSTYLE", "FILL")
			ih.SetAttribute("DRAWCOLOR", color)
			iup.DrawRectangle(ih, lx, topY+th/2-2, lx+12, topY+th/2+2)
			ih.SetAttribute("DRAWCOLOR", dim)
			ih.SetAttribute("DRAWTEXTALIGNMENT", "ALEFT")
			iup.DrawText(ih, bh.name, lx+16, topY, -1, -1)
		}
		drawn++
	}
	if drawn == 0 {
		ih.SetAttribute("DRAWCOLOR", dim)
		ih.SetAttribute("DRAWTEXTALIGNMENT", "ACENTER")
		iup.DrawText(ih, "No history yet", left, (topY+bottom)/2-th/2, right-left, th)
	}
}

func screenScale() float64 {
	if s, err := strconv.ParseFloat(iup.GetGlobal("SCREENSCALE"), 64); err == nil && s > 0 {
		return s
	}
	return 1
}
