package tui

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"

	"github.com/jaseeey/sungrow-tui/internal/build"
)

// The smallest terminal the diagram fits in, and the widest battery text, which every box has room for.
const (
	flowMinWidth  = 77
	flowMinHeight = 23
	boxTextWidth  = 19
)

const (
	idleWatts         = 50 // meter noise below this is not worth animating
	lowBatteryPercent = 20
)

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

// View draws the flow diagram, the details, or a plain list when the terminal is too small for the diagram.
func (m model) View() string {
	if m.isQuitting {
		return ""
	}
	width, height := m.size()
	switch {
	case m.isShowingDetails:
		return m.listView(width, height, m.detailLines())
	case width < flowMinWidth || height < flowMinHeight:
		return m.listView(width, height, m.readingLines())
	}
	return m.flowView()
}

func (m model) flowView() string {
	l := m.layout()
	c := newCanvas(l.width, l.height)
	message, color := m.controlText()
	if problems := m.problems(); color == dimColor && len(problems) > 0 {
		message, color = problems[0], errorColor
	}
	m.drawToolbar(c, l.toolbarTop(), l.toolbarHeight, message, color)
	nodes := m.nodes()
	for n, v := range nodes {
		m.drawLine(c, l, node(n), nodes)
		m.drawNode(c, l, node(n), v)
	}
	m.drawInverter(c, l)
	m.drawForecast(c, l)
	m.drawToday(c, l)
	if l.graphHeight > 0 {
		m.drawHistory(c, l)
	}
	m.drawKeys(c)
	m.drawPanel(c)
	return c.String()
}

// drawLine draws a node's line to the inverter. Each arrow, and the stretch of line behind it, has the color of the
// source it stands for.
func (m model) drawLine(c canvas, l layout, n node, nodes [nodeCount]nodeView) {
	v, gap := nodes[n], arrowGap(n)
	line := "─"
	if isVertical(n) {
		line = "│"
	}
	isInward := v.flow > 0
	pattern := arrowPattern([nodeCount]float64{}, n)
	if !isInward {
		pattern = arrowPattern(sourcesOf(n, nodes), n)
	}
	for i, p := range l.linePath(n) {
		if !m.isFlowing(v) {
			c.text(p.x, p.y, line, dimColor)
			continue
		}
		position := i + int(m.phase[n])
		if isInward {
			position = i - int(m.phase[n]) + phaseCycle
		}
		color := nodes[pattern[position/gap%patternLength]].color
		if position%gap == 0 {
			c.text(p.x, p.y, arrow(n, isInward), color)
		} else {
			c.text(p.x, p.y, line, color)
		}
	}
}

func (m model) isFlowing(v nodeView) bool {
	return m.isLive() && math.Abs(v.flow) >= idleWatts
}

// arrow points towards the inverter or away from it.
func arrow(n node, isInward bool) string {
	switch {
	case isVertical(n) && (n == solar) == isInward:
		return "▼"
	case isVertical(n):
		return "▲"
	case (n == battery) == isInward:
		return "▶"
	}
	return "◀"
}

// arrowGap is the distance between arrows. Character cells are about twice as tall as they are wide.
func arrowGap(n node) int {
	if isVertical(n) {
		return 3
	}
	return 6
}

func isVertical(n node) bool {
	return n == solar || n == home
}

func (m model) drawNode(c canvas, l layout, n node, v nodeView) {
	corner := l.corner(n)
	power, a := m.powerText(v), m.adviceFor(n, v)
	frame, color := dimColor, v.color
	if a.isWarning {
		frame = m.liveColor(a.color)
	}
	if n == grid && a.isWarning {
		color = a.color
	}
	c.box(corner, l.boxWidth, l.boxHeight, v.title, m.liveColor(color), frame)
	_, spare, hasSpare := m.spareSolar()
	if l.hasIcons() {
		m.drawIcon(c, point{corner.x + 2, corner.y + 2 + l.spareRows()}, n, v, color)
		if n == battery {
			a.text += " · " + m.metrics.Text("battery_soc_percent", fmt.Sprintf("%.0f%%", m.metrics.BatterySOCPercent))
		} else if n == solar && a.color != dimColor {
			a.text += fmt.Sprintf(" · %.0f%%", spare)
		}
		m.drawLargeAbove(c, l, corner, power, a, m.extraText(n), color)
		return
	}
	if l.isRoomy() {
		if n == battery || n == solar && hasSpare {
			// The number lines up with the other boxes, as does the text when there is room for both it and the bar.
			textRow := 5 + 2*l.spareRows()
			m.drawLarge(c, l, corner, 2+l.spareRows(), textRow, power, a, color)
			bar := point{corner.x + 3, corner.y + textRow + 1}
			if n == solar {
				m.drawBar(c, bar, l.boxWidth-6, spare, true, color)
			} else {
				m.drawCharge(c, bar, l.boxWidth-6)
			}
			return
		}
		m.drawLarge(c, l, corner, 2+l.spareRows(), 6+l.spareRows(), power, a, color)
		return
	}
	text := textColor
	if a.isWarning {
		text = a.color
	}
	if n == battery {
		m.drawCharge(c, point{corner.x + 2, corner.y + 1}, l.boxWidth-4)
		c.centered(corner.x, corner.y+2, l.boxWidth, strings.TrimSpace(power+" "+a.short), m.liveColor(text))
		return
	}
	c.centered(corner.x, corner.y+1, l.boxWidth, power, m.liveColor(text))
	c.centered(corner.x, corner.y+2, l.boxWidth, a.short, m.liveColor(text))
}

// extraText is the second line of text in a box with a picture, or empty when there is nothing more to say.
func (m model) extraText(n node) string {
	switch n {
	case solar:
		return m.panelsText()
	case battery:
		return joined(
			m.known("battery_temperature_c", "%.0f °C", m.metrics.BatteryTemperatureC),
			m.known("battery_health_percent", "health %.0f%%", m.metrics.BatteryHealthPercent),
		)
	}
	return ""
}

// drawCharge draws the battery level as a bar, in red when it is low.
func (m model) drawCharge(c canvas, at point, width int) {
	m.drawBar(c, at, width, m.metrics.BatterySOCPercent, m.metrics.Valid["battery_soc_percent"], m.levelColor())
}

func (m model) levelColor() lipgloss.Color {
	if m.metrics.BatterySOCPercent <= lowBatteryPercent {
		return errorColor
	}
	return batteryColor
}

func (m model) drawBar(c canvas, at point, width int, percent float64, isKnown bool, color lipgloss.Color) {
	filled, empty, label := percentBar(width, percent, isKnown)
	c.text(at.x, at.y, filled, m.liveColor(color))
	c.text(at.x+utf8.RuneCountInString(filled), at.y, empty, dimColor)
	c.text(at.x+width-utf8.RuneCountInString(label), at.y, label, m.liveColor(textColor))
}

func (m model) drawInverter(c canvas, l layout) {
	if !l.isRoomy() {
		c.text(l.hub.x, l.hub.y, "┼", dimColor)
		return
	}
	corner := point{l.hub.x - l.hubReach.x, l.hub.y - l.hubReach.y}
	width := 2*l.hubReach.x + 1
	c.box(corner, width, 2*l.hubReach.y+1, "Inverter", m.liveColor(textColor), dimColor)
	power := m.metrics.Text("inverter_power_w", formatPower(m.metrics.InverterPowerW))
	if width == l.boxWidth {
		loss := "loss " + m.metrics.Text("inverter_loss_w", formatPower(m.metrics.InverterLossW))
		temperature := m.known("inverter_temperature_c", "%.0f °C", m.metrics.InverterTemperatureC)
		text, extra := m.loadText(), joined(temperature, loss)
		if text == "" {
			text, extra = extra, ""
		}
		if l.hasIcons() {
			for y, row := range inverterIcon {
				c.text(corner.x+2, corner.y+2+l.spareRows()+y, row, m.liveColor(textColor))
			}
		}
		m.drawLargeAbove(c, l, corner, power, advice{text: text, color: dimColor}, extra, textColor)
		return
	}
	if percent, isKnown := m.loadPercent(); isKnown {
		if text := fmt.Sprintf("%s · %.0f%%", power, percent); utf8.RuneCountInString(text) <= width-2 {
			power = text
		}
	}
	c.centered(corner.x, l.hub.y, width, power, m.liveColor(textColor))
}

// known formats a reading, or returns nothing when there is none.
func (m model) known(field, format string, value float64) string {
	if !m.metrics.Valid[field] {
		return ""
	}
	return fmt.Sprintf(format, value)
}

// joined puts the parts that are not empty on one line.
func joined(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(part string) bool { return part == "" }), " · ")
}

// drawLargeAbove fills a box with a large number above a line of text, and a second one when there is more to say.
func (m model) drawLargeAbove(
	c canvas, l layout, corner point, number string, a advice, extra string, color lipgloss.Color,
) {
	textRow := 6 + l.spareRows()
	if extra != "" {
		if l.spareRows() == 0 {
			textRow-- // to keep a blank row above the border
		}
		left, width := l.besideIcon(corner.x)
		c.centered(left, corner.y+textRow+1, width, extra, dimColor)
	}
	m.drawLarge(c, l, corner, 2+l.spareRows(), textRow, number, a, color)
}

// drawLarge fills a box with a large number and a line of text, each on the given row of the box and beside any icon.
func (m model) drawLarge(
	c canvas, l layout, corner point, numberRow, textRow int, number string, a advice, color lipgloss.Color,
) {
	left, width := l.besideIcon(corner.x)
	for i, row := range largeText(number) {
		c.centered(left, corner.y+numberRow+i, width, row, m.liveColor(color))
	}
	c.centered(left, corner.y+textRow, width, a.text, m.liveColor(a.color))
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

func (m model) drawToday(c canvas, l layout) {
	top, totals := l.totalsTop(), m.todayTotals()
	colors := []lipgloss.Color{solarColor, homeColor, batteryColor, batteryColor, gridColor, gridColor}
	c.box(point{0, top}, l.width, l.totalsHeight, "Today", textColor, dimColor)
	labels, bottom := top+l.totalsHeight/2-1, top+l.totalsHeight-1
	for i, total := range totals {
		left, right := i*(l.width-1)/len(totals), (i+1)*(l.width-1)/len(totals)
		c.centered(left, labels, right-left+1, total.label, dimColor)
		c.centered(left, labels+1, right-left+1, total.value, m.liveColor(colors[i]))
		if i > 0 {
			c.text(left, top, "┬", dimColor)
			for y := top + 1; y < bottom; y++ {
				c.text(left, y, "│", dimColor)
			}
			c.text(left, bottom, "┴", dimColor)
		}
	}
}

// liveColor dims everything that shows a reading which is no longer current.
func (m model) liveColor(color lipgloss.Color) lipgloss.Color {
	if !m.isLive() {
		return dimColor
	}
	return color
}

type labeled struct{ label, value string }

func (m model) todayTotals() []labeled {
	d := m.metrics
	energy := func(field string, kwh float64) string {
		return d.Text(field, fmt.Sprintf("%.1f kWh", kwh))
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

// listView draws labeled lines, centered and spaced out when there is room, with any problems in full above the keys.
func (m model) listView(width, height int, lines []labeled) string {
	const valueColumn, listWidth = 18, 38
	var problems []string
	if text := strings.Join(m.problems(), "\n"); text != "" {
		problems = strings.Split(lipgloss.NewStyle().Width(width).Render(text), "\n")
	}
	left, top, spacing := 0, 2, 1
	if hasToolbarBox(width, height) {
		left, top = 2, toolbarHeight
	}
	if room := height - len(problems) - top - 2; width >= flowMinWidth && room >= 2*len(lines) {
		left, top, spacing = (width-listWidth)/2, top+(room-2*len(lines))/2, 2
	}
	c := newCanvas(width, height)
	message, color := m.controlText()
	m.drawToolbar(c, 0, toolbarHeight, message, color)
	for i, line := range lines {
		c.text(left, top+i*spacing, line.label, dimColor)
		c.text(left+valueColumn, top+i*spacing, shortened(line.value, width-left-valueColumn), textColor)
	}
	problemTop := max(top, height-1-len(problems)) // over the last lines when there is no room for both
	for i, problem := range problems {
		c.text(0, problemTop+i, problem, errorColor)
	}
	c.text(0, height-1, strings.Repeat(" ", width), textColor)
	m.drawKeys(c)
	m.drawPanel(c)
	return c.String()
}

// problems lists what went wrong with the last read, if anything.
func (m model) problems() []string {
	if m.lastErr != nil {
		return strings.Split(m.lastErr.Error(), "\n")
	}
	return m.metrics.Notes
}

// drawToolbar draws the inverter's name, what is going on, and how fresh the readings are. It loses its border in
// windows too small to spare the rows.
func (m model) drawToolbar(c canvas, top, height int, message string, color lipgloss.Color) {
	width := len(c[0])
	if color == dimColor && m.isLive() {
		if text := m.easeOffText(); text != "" {
			message, color = text, textColor
		}
	}
	title := "Sungrow " + m.name
	status, detail, statusColor := m.connectionText()
	statusWidth := utf8.RuneCountInString(status + detail)
	if !hasToolbarBox(width, len(c)) {
		c.text(0, top, title, textColor)
		c.text(width-statusWidth-2, top, "  "+status, statusColor)
		c.text(width-utf8.RuneCountInString(detail), top, detail, dimColor)
		c.text(0, top+1, shortened(message, width), color)
		return
	}
	title = shortened(title, width-6)
	c.box(point{0, top}, width, height, title, textColor, dimColor)
	row := top + height/2
	c.text(2, row, shortened(message, width-statusWidth-6), color)
	c.text(width-statusWidth-2, row, status, statusColor)
	c.text(width-utf8.RuneCountInString(detail)-2, row, detail, dimColor)
}

// connectionText is the state of the connection, with its color, and when the readings are from.
func (m model) connectionText() (status, detail string, color lipgloss.Color) {
	at := m.metrics.Timestamp // a daemon passes on a reading that it made a while ago
	if at.IsZero() {
		at = m.lastUpdate
	}
	switch {
	case m.isLive():
		return "● live", "  " + at.Format(time.TimeOnly), batteryColor
	case !m.lastUpdate.IsZero():
		return "○ offline", "  last reading " + at.Format(time.TimeOnly), errorColor
	case m.lastErr != nil:
		return "○ offline", "  no reading yet", errorColor
	}
	return "connecting…", "", dimColor
}

// isLive reports whether the last reading is recent enough to stand for what is happening now. A read can take several
// timeouts when some registers do not answer, so the next one is expected to take as long as the last.
func (m model) isLive() bool {
	return m.lastErr == nil && time.Since(m.lastUpdate) < m.staleAfter()
}

func (m model) staleAfter() time.Duration {
	return m.interval + m.lastTook + 2*m.timeout
}

// shortened cuts text that does not fit, marking the cut.
func shortened(text string, width int) string {
	runes := []rune(text)
	if len(runes) <= width {
		return text
	}
	return string(runes[:max(width-1, 0)]) + "…"
}

func (m model) drawKeys(c canvas) {
	var keys []labeled
	if b := m.battery; b.controller != nil {
		if b.canStart() || !b.isKnown {
			keys = append(keys, labeled{"c", "charge"}, labeled{"x", "discharge"})
		} else {
			keys = append(keys, labeled{"s", "stop"})
		}
	}
	if m.isShowingDetails {
		keys = append(keys, labeled{"d", "diagram"})
	} else {
		keys = append(keys, labeled{"d", "details"})
	}
	if m.isPaused {
		keys = append(keys, labeled{"a", "animate"})
	} else {
		keys = append(keys, labeled{"a", "pause"})
	}
	if m.recorded.source != nil && !m.isShowingDetails && m.layout().graphHeight > 0 {
		keys = append(keys, labeled{"g", "graph"})
	}
	x, y := 0, len(c)-1
	if hasToolbarBox(len(c[0]), len(c)) {
		x = 2
	}
	keys = append(keys, labeled{"r", "refresh"}, labeled{"q", "quit"})
	needed := len(keys) // how many are drawn even when they do not fit
	if p, isShown := m.shownPlot(); isShown {
		keys = append(keys, labeled{"v", "view"}, labeled{"←→", "inspect"})
		if _, isMarked := p.marker(m.marked); isMarked {
			keys = append(keys, labeled{"esc", "clear"})
		}
	}
	for i, key := range keys {
		labelWidth := utf8.RuneCountInString(key.label)
		if i >= needed && x+labelWidth+1+len(key.value) > len(c[0]) {
			break
		}
		c.text(x, y, key.label, textColor)
		c.text(x+labelWidth+1, y, key.value, dimColor)
		x += labelWidth + len(key.value) + 4
	}
}

func (m model) layout() layout {
	return layoutFor(m.size())
}

func (m model) size() (width, height int) {
	if m.width <= 0 || m.height <= 0 {
		return 80, 24
	}
	return m.width, m.height
}

func hasToolbarBox(width, height int) bool {
	return width >= 50 && height >= 15
}

func (m model) readingLines() []labeled {
	var lines []labeled
	for n, v := range m.nodes() {
		lines = append(lines, labeled{v.title, strings.TrimSpace(m.powerText(v) + " " + m.adviceFor(node(n), v).short)})
	}
	filled, empty, percent := percentBar(20, m.metrics.BatterySOCPercent, m.metrics.Valid["battery_soc_percent"])
	return append(lines, labeled{"Battery level", filled + empty + percent})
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

func (m model) powerText(v nodeView) string {
	return m.metrics.Text(v.field, formatPower(math.Abs(v.flow)))
}

// percentBar splits a percentage into the parts of a bar that together fill the width.
func percentBar(width int, percent float64, isKnown bool) (filled, empty, label string) {
	if !isKnown {
		return "", "", "—"
	}
	percent = min(max(percent, 0), 100)
	length := width - len(" 100%")
	count := int(math.Round(percent / 100 * float64(length)))
	return strings.Repeat("━", count), strings.Repeat("─", length-count), fmt.Sprintf("%4.0f%%", percent)
}

func (m model) detailLines() []labeled {
	d := m.metrics
	number := func(field, format string, v float64) string {
		return d.Text(field, fmt.Sprintf(format, v))
	}
	tracker := func(n int, volts, amps float64) string {
		voltage := number(fmt.Sprintf("mppt%d_voltage_v", n), "%.1f V", volts)
		return voltage + "  " + number(fmt.Sprintf("mppt%d_current_a", n), "%.1f A", amps)
	}
	level := number("battery_soc_percent", "%.1f%%", d.BatterySOCPercent)
	health := number("battery_health_percent", "%.0f%%", d.BatteryHealthPercent)
	power := d.Text("inverter_power_w", formatPower(d.InverterPowerW))
	loss := d.Text("inverter_loss_w", formatPower(d.InverterLossW))
	lines := []labeled{
		{"String 1", tracker(1, d.MPPT1VoltageV, d.MPPT1CurrentA)},
		{"String 2", tracker(2, d.MPPT2VoltageV, d.MPPT2CurrentA)},
		{"String 3", tracker(3, d.MPPT3VoltageV, d.MPPT3CurrentA)},
		{"Battery level", level + "  " + number("battery_voltage_v", "%.1f V", d.BatteryVoltageV)},
		{"Battery health", health + "  " + number("battery_temperature_c", "%.1f °C", d.BatteryTemperatureC)},
		{"Inverter power", strings.TrimSpace(power + "  " + m.loadText())},
		{"Inverter loss", loss + "  " + number("inverter_temperature_c", "%.1f °C", d.InverterTemperatureC)},
		{"Grid frequency", number("grid_frequency_hz", "%.2f Hz", d.GridFrequencyHz)},
		{"Reading every", m.interval.String()},
	}
	version, hasAnswered := "", false
	if m.daemonVersion != nil {
		version, hasAnswered = m.daemonVersion()
	}
	about := []labeled{{"Version", versionText(build.Version(), version, hasAnswered)}}
	return slices.Concat(lines, m.panelLines(), m.forecastLines(), about)
}

// versionText compares this program with the daemon, once that has answered. Old daemons do not tell their version.
func versionText(own, daemon string, hasAnswered bool) string {
	text := build.Short(own)
	switch {
	case !hasAnswered:
		return text
	case daemon == "":
		return text + ", the daemon older"
	case daemon == own:
		return text + ", the daemon too"
	}
	return text + ", the daemon " + build.Short(daemon)
}

func formatPower(watts float64) string {
	if math.Abs(watts) >= 1000 {
		return fmt.Sprintf("%.1f kW", watts/1000)
	}
	return fmt.Sprintf("%.0f W", watts)
}

// loadText is how much of its size the inverter uses, or empty when that is not known.
func (m model) loadText() string {
	percent, isKnown := m.loadPercent()
	if !isKnown {
		return ""
	}
	return fmt.Sprintf("%.0f%% of %.4g kW", percent, m.metrics.InverterRatedW/1000)
}

func (m model) loadPercent() (percent float64, isKnown bool) {
	d := m.metrics
	if !d.Valid["inverter_rated_w"] || !d.Valid["inverter_power_w"] {
		return 0, false
	}
	return math.Abs(d.InverterPowerW) / d.InverterRatedW * 100, true
}
