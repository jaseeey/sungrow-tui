package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"sungrow-manager/internal/config"
	sg "sungrow-manager/internal/sungrow"
)

type tickMsg time.Time

type metricsMsg struct {
	m   sg.Metrics
	err error
}

type model struct {
	reader   *sg.Reader
	host     string
	unitID   uint8
	interval time.Duration

	metrics    sg.Metrics
	lastErr    error
	lastUpdate time.Time
	width      int
	height     int
	fetching   bool // one read at a time: ticks and refreshes are skipped while it is set
	quitting   bool
}

var (
	borderColor = lipgloss.Color("#5A5A5A")
	titleColor  = lipgloss.Color("#00D1B2")
	dimColor    = lipgloss.Color("#8A8A8A")

	boxStyle   = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(borderColor).Padding(0, 1)
	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(titleColor)
	labelStyle = lipgloss.NewStyle().Foreground(dimColor)
	valueStyle = lipgloss.NewStyle().Bold(true)
	hdrStyle   = lipgloss.NewStyle().Bold(true)
)

func NewModel(reader *sg.Reader, cfg config.Config) model {
	return model{
		reader:   reader,
		host:     cfg.Host,
		unitID:   cfg.UnitID,
		interval: cfg.Interval,
		fetching: true, // Init starts the first read
	}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(m.fetchCmd(), m.tickCmd())
}

func (m model) tickCmd() tea.Cmd {
	d := m.interval
	if d <= 0 {
		d = 2 * time.Second
	}
	return tea.Tick(d, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m model) fetchCmd() tea.Cmd {
	return func() tea.Msg {
		res, err := m.reader.ReadMetrics()
		return metricsMsg{m: res, err: err}
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "Q", "ctrl+c":
			m.quitting = true
			return m, tea.Quit
		case "r", "R":
			return m.startFetch()
		}
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil
	case tickMsg:
		next, fetch := m.startFetch()
		return next, tea.Batch(fetch, m.tickCmd())
	case metricsMsg:
		m.fetching = false
		if msg.err != nil {
			m.lastErr = msg.err
		} else {
			m.metrics = msg.m
			m.lastErr = nil
			m.lastUpdate = time.Now()
		}
		return m, nil
	}
	return m, nil
}

func (m model) startFetch() (model, tea.Cmd) {
	if m.fetching {
		return m, nil
	}
	m.fetching = true
	return m, m.fetchCmd()
}

func (m model) View() string {
	if m.quitting {
		return ""
	}

	// Calculate layout
	width := m.width
	if width <= 0 {
		width = 80
	}
	colGap := 2
	colW := (width - colGap) / 2
	if colW < 28 {
		colW = 28
	}

	// Header
	header := hdrStyle.Render(fmt.Sprintf("Sungrow Manager — %s (unit %d)", m.host, m.unitID))

	d := m.metrics
	power := func(field string, watts float64) string {
		return valueStyle.Render(d.Text(field, formatPowerInline(watts)))
	}
	mppt := func(n int, volts, amps float64) string {
		return fmt.Sprintf("MPPT%d: %s  %s", n,
			d.Text(fmt.Sprintf("mppt%d_voltage_v", n), fmt.Sprintf("%.1f V", volts)),
			d.Text(fmt.Sprintf("mppt%d_current_a", n), fmt.Sprintf("%.2f A", amps)))
	}

	// Battery box (with SOC gauge)
	batteryBody := strings.Join([]string{
		fmt.Sprintf("%s %s", labelStyle.Render("SOC:"), valueStyle.Render(d.Text("battery_soc_percent", fmt.Sprintf("%.1f%%", d.BatterySOCPercent)))),
		d.Text("battery_soc_percent", renderGauge(d.BatterySOCPercent, 20)),
		fmt.Sprintf("%s %s", labelStyle.Render("Voltage:"), d.Text("battery_voltage_v", fmt.Sprintf("%.1f V", d.BatteryVoltageV))),
		fmt.Sprintf("%s %s", labelStyle.Render("Power:"), power("battery_power_w", d.BatteryPowerW)),
	}, "\n")
	batteryBox := renderBox("Battery", batteryBody, colW)

	// PV & MPPT box
	pvLines := []string{
		fmt.Sprintf("%s %s", labelStyle.Render("PV:"), power("pv_power_w", d.PVPowerW)),
		mppt(1, d.MPPT1VoltageV, d.MPPT1CurrentA),
		mppt(2, d.MPPT2VoltageV, d.MPPT2CurrentA),
		mppt(3, d.MPPT3VoltageV, d.MPPT3CurrentA),
	}
	pvBox := renderBox("PV & MPPT", strings.Join(pvLines, "\n"), colW)

	// AC Flows box
	acLines := []string{
		fmt.Sprintf("%s %s", labelStyle.Render("Home:"), power("home_load_w", d.HomeLoadW)),
		fmt.Sprintf("%s %s", labelStyle.Render("Export:"), power("export_power_w", d.ExportPowerW)),
		fmt.Sprintf("%s %s", labelStyle.Render("Battery:"), power("battery_power_w", d.BatteryPowerW)),
		fmt.Sprintf("%s %s", labelStyle.Render("Grid:"), power("grid_power_w", d.GridPowerW)),
		fmt.Sprintf("%s %s", labelStyle.Render("Inverter:"), power("inverter_power_w", d.InverterPowerW)),
	}
	acBox := renderBox("AC Flows", strings.Join(acLines, "\n"), colW)

	// AC Flow diagram
	flowBox := renderBox("AC Flow", renderFlowDiagram(m.metrics), colW)

	// Status box
	ts := "—"
	if !m.lastUpdate.IsZero() {
		ts = m.lastUpdate.Format(time.RFC3339)
	}
	statusLines := []string{
		fmt.Sprintf("%s %s", labelStyle.Render("Updated:"), ts),
		fmt.Sprintf("%s %s", labelStyle.Render("Interval:"), m.interval),
	}
	if len(m.metrics.Notes) > 0 {
		statusLines = append(statusLines, fmt.Sprintf("%s %s", labelStyle.Render("Notes:"), strings.Join(m.metrics.Notes, "; ")))
	}
	if m.lastErr != nil {
		statusLines = append(statusLines, fmt.Sprintf("%s %v", labelStyle.Render("Error:"), m.lastErr))
	}
	statusBox := renderBox("Status", strings.Join(statusLines, "\n"), colW)

	leftCol := lipgloss.JoinVertical(lipgloss.Left, batteryBox, pvBox)
	rightCol := lipgloss.JoinVertical(lipgloss.Left, acBox, flowBox, statusBox)

	grid := lipgloss.JoinHorizontal(lipgloss.Top, leftCol, strings.Repeat(" ", colGap), rightCol)

	return lipgloss.JoinVertical(lipgloss.Left, header, grid)
}

func RunDashboard(reader *sg.Reader, cfg config.Config) error {
	p := tea.NewProgram(NewModel(reader, cfg), tea.WithAltScreen())
	_, err := p.Run()
	return err
}

// Styled helpers
func renderBox(title, body string, width int) string {
	t := titleStyle.Render(title)
	s := boxStyle.Copy().Width(width)
	return s.Render(t + "\n" + body)
}

func renderGauge(percent float64, width int) string {
	if width <= 0 {
		width = 20
	}
	p := percent
	if math.IsNaN(p) || math.IsInf(p, 0) {
		p = 0
	}
	if p < 0 {
		p = 0
	}
	if p > 100 {
		p = 100
	}
	filled := int(math.Round((p / 100.0) * float64(width)))
	if filled > width {
		filled = width
	}
	bar := strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
	return fmt.Sprintf("[%s]", bar)
}

func formatPowerInline(watts float64) string {
	if math.Abs(watts) >= 1000 {
		return fmt.Sprintf("%.1f kW", watts/1000.0)
	}
	return fmt.Sprintf("%.0f W", watts)
}

func renderFlowDiagram(m sg.Metrics) string {
	if !m.Valid["pv_power_w"] || !m.Valid["home_load_w"] || !m.Valid["export_power_w"] {
		return labelStyle.Render("Waiting for solar, load and grid readings")
	}
	f := splitFlows(m)

	// Styles
	pvS := lipgloss.NewStyle().Foreground(lipgloss.Color("#00d084")).Bold(true)
	gridS := lipgloss.NewStyle().Foreground(lipgloss.Color("#3ea7ff")).Bold(true)
	battS := lipgloss.NewStyle().Foreground(lipgloss.Color("#ffd166")).Bold(true)
	homeS := lipgloss.NewStyle().Foreground(lipgloss.Color("#ffffff")).Bold(true)

	flows := []struct {
		from, to string
		watts    float64
		style    lipgloss.Style
	}{
		{pvS.Render("PV"), homeS.Render("Home"), f.pvToHome, pvS},
		{pvS.Render("PV"), battS.Render("Battery"), f.pvToBattery, pvS},
		{pvS.Render("PV"), gridS.Render("Grid"), f.pvToGrid, pvS},
		{battS.Render("Battery"), homeS.Render("Home"), f.batteryToHome, battS},
		{battS.Render("Battery"), gridS.Render("Grid"), f.batteryToGrid, battS},
		{gridS.Render("Grid"), homeS.Render("Home"), f.gridToHome, gridS},
		{gridS.Render("Grid"), battS.Render("Battery"), f.gridToBattery, gridS},
	}

	// Arrow builders (scaled bar + arrow head + value)
	maxLen := 24
	maxFlow := 1.0
	for _, flow := range flows {
		maxFlow = math.Max(maxFlow, flow.watts)
	}
	scale := func(v float64) int {
		n := int(math.Round((v / maxFlow) * float64(maxLen)))
		if n < 4 && v > 0 {
			n = 4
		}
		if n > maxLen {
			n = maxLen
		}
		return n
	}
	rightArrow := func(v float64, st lipgloss.Style) string {
		if v <= 0 {
			return st.Render("──▶") + " " + valueStyle.Render("0 W")
		}
		n := scale(v)
		return st.Render(strings.Repeat("═", n)+"▶") + " " + valueStyle.Render(formatPowerInline(v))
	}

	// Line formatter
	padL := func(s string, w int) string {
		if lipgloss.Width(s) >= w {
			return s
		}
		return s + strings.Repeat(" ", w-lipgloss.Width(s))
	}
	leftW := 10

	// Only show non-trivial flows (> 10 W) plus PV->Home always
	var lines []string
	for i, flow := range flows {
		if i > 0 && flow.watts <= 10 {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s %s %s", padL(flow.from, leftW), rightArrow(flow.watts, flow.style), flow.to))
	}
	return strings.Join(lines, "\n")
}

type powerFlows struct {
	pvToHome, pvToBattery, pvToGrid float64
	batteryToHome, batteryToGrid    float64
	gridToHome, gridToBattery       float64
}

// splitFlows attributes the measured totals to routes: solar serves the home first, then the battery, then the grid,
// and the battery serves the home before the grid.
func splitFlows(m sg.Metrics) powerFlows {
	battery := m.BatteryPowerW
	if !m.Valid["battery_power_w"] {
		battery = m.HomeLoadW + m.ExportPowerW - m.PVPowerW // whatever solar and grid do not explain
	}
	load := math.Max(m.HomeLoadW, 0)
	charge, discharge := math.Max(-battery, 0), math.Max(battery, 0)
	exported, imported := math.Max(m.ExportPowerW, 0), math.Max(-m.ExportPowerW, 0)
	var f powerFlows
	f.pvToHome = math.Min(m.PVPowerW, load)
	f.pvToBattery = math.Min(m.PVPowerW-f.pvToHome, charge)
	f.pvToGrid = math.Min(m.PVPowerW-f.pvToHome-f.pvToBattery, exported)
	f.batteryToHome = math.Min(discharge, load-f.pvToHome)
	f.batteryToGrid = math.Min(discharge-f.batteryToHome, exported-f.pvToGrid)
	f.gridToBattery = math.Min(imported, charge-f.pvToBattery)
	f.gridToHome = imported - f.gridToBattery
	return f
}
