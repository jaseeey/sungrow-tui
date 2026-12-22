// Package tui is the full-screen dashboard.
package tui

import (
	"math"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jaseeey/sungrow-tui/internal/config"
	"github.com/jaseeey/sungrow-tui/internal/control"
	"github.com/jaseeey/sungrow-tui/internal/sungrow"
)

const (
	frameInterval = 100 * time.Millisecond
	// Whole patterns of every arrowGap, so wrapping the phase does not make the arrows jump.
	phaseCycle = 6 * patternLength
)

type tickMsg time.Time

type frameMsg struct{}

type metricsMsg struct {
	m    sungrow.Metrics
	err  error
	took time.Duration
}

// Inverter is where the readings come from: the inverter itself or a daemon that reads it.
type Inverter interface {
	ReadMetrics() (sungrow.Metrics, error)
	ReadBattery() (sungrow.Battery, error)
}

// Source is where a dashboard gets its data. Only the name and the inverter are required.
type Source struct {
	Name     string // shown in the toolbar
	Inverter Inverter
	Forecast forecaster
	History  recorder
	// DaemonVersion is set when a daemon is the source, and knows its version once it has answered.
	DaemonVersion func() (version string, isKnown bool)
}

type model struct {
	reader   Inverter
	name     string
	interval time.Duration
	timeout  time.Duration

	metrics    sungrow.Metrics
	lastErr    error
	lastUpdate time.Time
	lastTook   time.Duration
	width      int
	height     int
	isFetching bool // one read at a time: ticks and refreshes are skipped while it is set
	isQuitting bool
	history    history
	graphView  graphView
	marked     time.Time // the moment on the graph to show the values of, or zero

	batteryInfo      sungrow.Battery // zero until it has been read
	batteryInfoTried time.Time
	lastControlled   time.Time // when the battery was last seen following a command
	morning          time.Time // only the time of day counts
	isMorningFixed   bool      // the user chose it, so it does not follow the sun
	trend            sunTrend
	importAlertW     float64

	phase            [nodeCount]float64 // how far the arrows on each line have moved, in cells
	isPaused         bool
	isShowingDetails bool

	battery   batteryControl
	forecast  solarForecast
	recorded  recordings
	hasDaemon bool // one is set up, even when this dashboard goes around it

	daemonVersion func() (version string, isKnown bool) // nil without one
}

// RunDashboard shows the dashboard until the user quits. Battery controls are off when controller is nil.
func RunDashboard(source Source, cfg config.Config, controller *control.Controller) error {
	m := newModel(source, cfg)
	if controller != nil { // a nil pointer in the interface would not be nil
		m.battery.controller = controller
	}
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	_, err := p.Run()
	return err
}

// newModel returns a dashboard that has not read anything yet.
func newModel(source Source, cfg config.Config) model {
	morning, _ := cfg.Dashboard.MorningTime() // checked when the command starts
	return model{
		reader:         source.Inverter,
		name:           source.Name,
		interval:       cfg.Interval,
		timeout:        cfg.Timeout,
		isFetching:     true, // Init starts the first read
		morning:        morning,
		isMorningFixed: cfg.Dashboard.Morning != "",
		importAlertW:   float64(cfg.Dashboard.ImportAlertW),
		forecast:       solarForecast{service: source.Forecast},
		recorded:       recordings{source: source.History},
		hasDaemon:      cfg.Daemon.Address != "",
		daemonVersion:  source.DaemonVersion,
	}
}

// Init starts the first reading and the clocks.
func (m model) Init() tea.Cmd {
	return tea.Batch(m.fetchCmd(), m.tickCmd(), frameCmd())
}

// Update handles keys, the mouse, the clocks and answers.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		m.battery.status.Note = "" // any key dismisses it
		if next, cmd, isHandled := m.controlKey(msg.String()); isHandled {
			return next, cmd
		}
		switch msg.String() {
		case "q", "Q", "ctrl+c":
			return m.quit()
		case "r", "R":
			return m.startFetch()
		case "a", "A":
			m.isPaused = !m.isPaused
		case "d", "D":
			m.isShowingDetails = !m.isShowingDetails
		case "g", "G":
			return m.nextSpan()
		case "v", "V":
			m.graphView = (m.graphView + 1) % viewCount
		case "left":
			m = m.stepMarker(-1)
		case "right":
			m = m.stepMarker(1)
		case "esc":
			m.marked = time.Time{}
		}
	case tea.MouseMsg:
		if next, isClicked := m.clickView(msg); isClicked {
			return next, nil
		}
		return m.clickMarker(msg), nil
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil
	case tickMsg:
		next, fetch := m.startFetch()
		return next, tea.Batch(fetch, m.tickCmd())
	case frameMsg:
		next, check := m.advanceArrows().checkBattery()
		return next, tea.Batch(check, frameCmd())
	case controlMsg:
		return m.controlled(msg)
	case limitsMsg:
		return m.limited(msg), nil
	case metricsMsg:
		m.isFetching = false
		if msg.err != nil {
			m.lastErr = msg.err
		} else {
			m.metrics = msg.m
			m.lastErr = nil
			m.lastUpdate = time.Now().Round(0) // without the monotonic clock, which stops while the computer sleeps
			m.lastTook = msg.took
		}
		next, readBattery := m.record().readBatteryInfo()
		next, refresh := next.refreshForecast()
		next, refreshGraph := next.refreshRecorded()
		return next, tea.Batch(readBattery, refresh, refreshGraph)
	case recordedMsg:
		return m.gotRecorded(msg), nil
	case forecastMsg:
		return m.forecasted(msg), nil
	case batteryInfoMsg:
		if msg.err == nil {
			m.batteryInfo = msg.battery
		}
	}
	return m, nil
}

func (m model) startFetch() (model, tea.Cmd) {
	if m.isFetching {
		return m, nil
	}
	m.isFetching = true
	return m, m.fetchCmd()
}

func (m model) fetchCmd() tea.Cmd {
	return func() tea.Msg {
		start := time.Now()
		res, err := m.reader.ReadMetrics()
		return metricsMsg{m: res, err: err, took: time.Since(start)}
	}
}

func (m model) tickCmd() tea.Cmd {
	return tea.Tick(m.interval, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// advanceArrows moves the arrows on every line that carries power, faster for more power.
func (m model) advanceArrows() model {
	if m.isPaused {
		return m
	}
	for n, v := range m.nodes() {
		if !m.isFlowing(v) {
			continue
		}
		cellsPerSecond := 2 + math.Min(math.Abs(v.flow)/1000, 10)
		if isVertical(node(n)) {
			cellsPerSecond /= 2
		}
		m.phase[n] = math.Mod(m.phase[n]+cellsPerSecond*frameInterval.Seconds(), phaseCycle)
	}
	return m
}

func frameCmd() tea.Cmd {
	return tea.Tick(frameInterval, func(time.Time) tea.Msg { return frameMsg{} })
}
