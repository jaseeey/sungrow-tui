package tui

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
)

// The smallest terminal the diagram fits in, and the widest battery text, which every box has room for.
const (
	flowMinWidth  = 77
	flowMinHeight = 22
	boxTextWidth  = 19
)

const idleWatts = 50 // meter noise below this is not worth animating

type node int

const (
	solar node = iota
	battery
	grid
	home
	nodeCount
)

// nodeView is one corner of the diagram. flow is positive when power runs towards the inverter.
type nodeView struct {
	title, field string
	color        lipgloss.Color
	flow         float64
	in, out      string // what the node is doing when power runs towards or away from the inverter
}

func (m model) nodes() [nodeCount]nodeView {
	d := m.metrics
	return [nodeCount]nodeView{
		solar:   {"Solar", "pv_power_w", solarColor, d.PVPowerW, "generating", "drawing"},
		battery: {"Battery", "battery_power_w", batteryColor, d.BatteryPowerW, "discharging", "charging"},
		grid:    {"Grid", "grid_power_w", gridColor, d.GridPowerW, "importing", "exporting"},
		home:    {"Home", "home_load_w", homeColor, -d.HomeLoadW, "supplying", "using"},
	}
}

// View draws the flow diagram, the details, or a plain list when the terminal is too small for the diagram.
func (m model) View() string {
	if m.quitting {
		return ""
	}
	width, height := m.size()
	switch {
	case m.showDetails:
		return m.listView(width, height, m.detailLines())
	case width < flowMinWidth || height < flowMinHeight:
		return m.listView(width, height, m.readingLines())
	}
	return m.flowView()
}

func (m model) size() (width, height int) {
	if m.width <= 0 || m.height <= 0 {
		return 80, 24
	}
	return m.width, m.height
}

func (m model) flowView() string {
	l := m.layout()
	c := newCanvas(l.width, l.height)
	m.drawHeader(c)
	for n, v := range m.nodes() {
		m.drawLine(c, l, node(n), v)
		m.drawNode(c, l, node(n), v)
	}
	c.text(l.hub.x, l.hub.y, "┼", dimColor)
	m.drawToday(c, l)
	if l.graphHeight > 0 {
		drawGraph(c, l.totalsTop()+3, l.graphHeight-1, m.history, m.graphWindow(), m.nodes())
	}
	if problems := m.problems(); len(problems) > 0 {
		c.text(0, l.height-2, problems[0], errorColor)
		if utf8.RuneCountInString(problems[0]) > l.width {
			c.text(l.width-1, l.height-2, "…", errorColor)
		}
	}
	m.drawKeys(c)
	return c.String()
}

func (m model) layout() layout {
	return layoutFor(m.size())
}

func (m model) drawHeader(c canvas) {
	width := len(c[0])
	c.text(0, 0, fmt.Sprintf("Sungrow  %s (unit %d)", m.host, m.unitID), textColor)
	status, color := "connecting…", dimColor
	switch {
	case m.isLive():
		status, color = "● live  "+m.lastUpdate.Format(time.TimeOnly), batteryColor
	case !m.lastUpdate.IsZero():
		status, color = "○ offline  last reading "+m.lastUpdate.Format(time.TimeOnly), errorColor
	case m.lastErr != nil:
		status, color = "○ offline  no reading yet", errorColor
	}
	status = "  " + status
	c.text(width-utf8.RuneCountInString(status), 0, status, color)
}

// isLive reports whether the last reading is recent enough to stand for what is happening now. A read can take several
// timeouts when some registers do not answer, so the next one is expected to take as long as the last.
func (m model) isLive() bool {
	return m.lastErr == nil && time.Since(m.lastUpdate) < m.staleAfter()
}

func (m model) staleAfter() time.Duration {
	return m.interval + m.lastTook + 2*m.timeout
}

func (m model) drawLine(c canvas, l layout, n node, v nodeView) {
	gap := dotGap(n)
	phase := int(m.phase[n])
	if v.flow > 0 {
		phase = -phase
	}
	for i, p := range l.linePath(n) {
		switch {
		case m.isFlowing(v) && (i+phase+phaseCycle)%gap == 0:
			c.text(p.x, p.y, "●", v.color)
		case isVertical(n):
			c.text(p.x, p.y, "│", dimColor)
		default:
			c.text(p.x, p.y, "─", dimColor)
		}
	}
}

func (m model) isFlowing(v nodeView) bool {
	return m.isLive() && math.Abs(v.flow) >= idleWatts
}

// dotGap is the distance between dots. Character cells are about twice as tall as they are wide.
func dotGap(n node) int {
	if isVertical(n) {
		return 3
	}
	return 6
}

func isVertical(n node) bool {
	return n == solar || n == home
}

func (m model) drawNode(c canvas, l layout, n node, v nodeView) {
	border, text := v.color, textColor
	if !m.isLive() {
		border, text = dimColor, dimColor
	}
	x, y := l.corner(n).x, l.corner(n).y
	c.text(x, y, "╭─ "+v.title+" "+strings.Repeat("─", l.boxWidth-5-len(v.title))+"╮", border)
	for row := 1; row < l.boxHeight-1; row++ {
		c.text(x, y+row, "│"+strings.Repeat(" ", l.boxWidth-2)+"│", border)
	}
	c.text(x, y+l.boxHeight-1, "╰"+strings.Repeat("─", l.boxWidth-2)+"╯", border)
	first, second := m.powerText(v), m.stateText(v)
	if n == battery {
		first, second = m.chargeText(l.boxWidth-2*l.padding()-len("100% ")), strings.TrimSpace(first+" "+second)
	}
	c.text(x+l.padding(), y+l.boxHeight/2-1, first, text)
	c.text(x+l.padding(), y+l.boxHeight/2, second, text)
}

func (m model) powerText(v nodeView) string {
	return m.metrics.Text(v.field, formatPower(math.Abs(v.flow)))
}

func (m model) stateText(v nodeView) string {
	switch {
	case !m.metrics.Valid[v.field]:
		return ""
	case math.Abs(v.flow) < idleWatts:
		return "idle"
	case v.flow > 0:
		return v.in
	}
	return v.out
}

func (m model) chargeText(barWidth int) string {
	soc := min(max(m.metrics.BatterySOCPercent, 0), 100)
	filled := int(math.Round(soc / 100 * float64(barWidth)))
	bar := strings.Repeat("█", filled) + strings.Repeat("░", barWidth-filled)
	return m.metrics.Text("battery_soc_percent", fmt.Sprintf("%.0f%% %s", soc, bar))
}

func formatPower(watts float64) string {
	if math.Abs(watts) >= 1000 {
		return fmt.Sprintf("%.1f kW", watts/1000)
	}
	return fmt.Sprintf("%.0f W", watts)
}

func (m model) drawToday(c canvas, l layout) {
	const labelWidth = 10
	top, columnWidth := l.totalsTop(), (l.width-labelWidth)/6
	color := textColor
	if !m.isLive() {
		color = dimColor
	}
	c.text(0, top, "Today", dimColor)
	c.text(0, top+1, "kWh", dimColor)
	for i, total := range m.todayTotals() {
		x := labelWidth + i*columnWidth
		c.text(x, top, total.label, dimColor)
		c.text(x, top+1, total.value, color)
	}
}

type labeled struct{ label, value string }

func (m model) todayTotals() []labeled {
	d := m.metrics
	energy := func(field string, kwh float64) string {
		return d.Text(field, fmt.Sprintf("%.1f", kwh))
	}
	return []labeled{
		{"Solar", energy("pv_today_kwh", d.PVTodayKWh)},
		{"Home", energy("home_today_kwh", d.HomeTodayKWh)},
		{"Charged", energy("battery_charge_today_kwh", d.BatteryChargeTodayKWh)},
		{"Discharged", energy("battery_discharge_today_kwh", d.BatteryDischargeTodayKWh)},
		{"Imported", energy("import_today_kwh", d.ImportTodayKWh)},
		{"Exported", energy("export_today_kwh", d.ExportTodayKWh)},
	}
}

// problems lists what went wrong with the last read, if anything.
func (m model) problems() []string {
	if m.lastErr != nil {
		return strings.Split(m.lastErr.Error(), "\n")
	}
	return m.metrics.Notes
}

func (m model) drawKeys(c canvas) {
	animation, details := "a pause", "d details"
	if m.isPaused {
		animation = "a animate"
	}
	if m.showDetails {
		details = "d diagram"
	}
	c.text(0, len(c)-1, strings.Join([]string{details, animation, "r refresh", "q quit"}, "   "), dimColor)
}

// listView draws labeled lines, centered and spaced out when there is room, with any problems in full above the keys.
func (m model) listView(width, height int, lines []labeled) string {
	const valueColumn, listWidth = 18, 38
	var problems []string
	if text := strings.Join(m.problems(), "\n"); text != "" {
		problems = strings.Split(lipgloss.NewStyle().Width(width).Render(text), "\n")
	}
	left, top, spacing := 0, 2, 1
	if room := height - len(problems) - 4; width >= flowMinWidth && room >= 2*len(lines) {
		left, top, spacing = (width-listWidth)/2, 2+(room-2*len(lines))/2, 2
	}
	c := newCanvas(width, height)
	m.drawHeader(c)
	for i, line := range lines {
		c.text(left, top+i*spacing, line.label, dimColor)
		c.text(left+valueColumn, top+i*spacing, line.value, textColor)
	}
	problemTop := max(top+len(lines)*spacing, height-1-len(problems))
	for i, problem := range problems {
		c.text(0, problemTop+i, problem, errorColor)
	}
	c.text(0, height-1, strings.Repeat(" ", width), textColor)
	m.drawKeys(c)
	return c.String()
}

func (m model) readingLines() []labeled {
	var lines []labeled
	for _, v := range m.nodes() {
		lines = append(lines, labeled{v.title, strings.TrimSpace(m.powerText(v) + " " + m.stateText(v))})
	}
	return append(lines, labeled{"Battery level", m.chargeText(10)})
}

func (m model) detailLines() []labeled {
	d := m.metrics
	number := func(field, format string, v float64) string {
		return d.Text(field, fmt.Sprintf(format, v))
	}
	return []labeled{
		{"String 1", number("mppt1_voltage_v", "%.1f V", d.MPPT1VoltageV) + "  " + number("mppt1_current_a", "%.1f A", d.MPPT1CurrentA)},
		{"String 2", number("mppt2_voltage_v", "%.1f V", d.MPPT2VoltageV) + "  " + number("mppt2_current_a", "%.1f A", d.MPPT2CurrentA)},
		{"String 3", number("mppt3_voltage_v", "%.1f V", d.MPPT3VoltageV) + "  " + number("mppt3_current_a", "%.1f A", d.MPPT3CurrentA)},
		{"Battery level", number("battery_soc_percent", "%.1f%%", d.BatterySOCPercent)},
		{"Battery voltage", number("battery_voltage_v", "%.1f V", d.BatteryVoltageV)},
		{"Inverter power", d.Text("inverter_power_w", formatPower(d.InverterPowerW))},
		{"Inverter loss", d.Text("inverter_loss_w", formatPower(d.InverterLossW))},
		{"Reading every", m.interval.String()},
	}
}
