package tui

import (
	"math"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"sungrow-manager/internal/config"
	"sungrow-manager/internal/control"
	sg "sungrow-manager/internal/sungrow"
)

const (
	frameInterval = 100 * time.Millisecond
	phaseCycle    = 6 * patternLength // whole patterns of every arrowGap, so wrapping the phase does not make the arrows jump
)

type tickMsg time.Time

type frameMsg struct{}

type metricsMsg struct {
	m    sg.Metrics
	err  error
	took time.Duration
}

// Inverter is where the readings come from: the inverter itself or a daemon that reads it.
type Inverter interface {
	ReadMetrics() (sg.Metrics, error)
	ReadBattery() (sg.Battery, error)
}

// Source is where a dashboard gets its data. The forecast and the history are optional.
type Source struct {
	Name     string // shown in the toolbar
	Inverter Inverter
	Forecast forecaster
	History  recorder
}

type model struct {
	reader   Inverter
	name     string
	interval time.Duration
	timeout  time.Duration

	metrics    sg.Metrics
	lastErr    error
	lastUpdate time.Time
	lastTook   time.Duration
	width      int
	height     int
	fetching   bool // one read at a time: ticks and refreshes are skipped while it is set
	quitting   bool
	history    history

	batteryInfo      sg.Battery // zero until it has been read
	batteryInfoTried time.Time
	lastControlled   time.Time // when the battery was last seen following a command
	morning          time.Time // only the time of day counts
	isMorningFixed   bool      // the user chose it, so it does not follow the sun
	trend            sunTrend
	importAlertW     float64

	phase       [nodeCount]float64 // how far the arrows on each line have moved, in cells
	isPaused    bool
	showDetails bool

	battery   batteryControl
	forecast  solarForecast
	recorded  recordings
	hasDaemon bool // one is set up, even when this dashboard goes around it
}

func NewModel(source Source, cfg config.Config) model {
	morning, _ := cfg.Dashboard.MorningTime() // checked when the command starts
	return model{
		reader:   source.Inverter,
		name:     source.Name,
		interval: cfg.Interval,
		timeout:  cfg.Timeout,
		fetching: true, // Init starts the first read

		morning:        morning,
		isMorningFixed: cfg.Dashboard.Morning != "",
		importAlertW:   float64(cfg.Dashboard.ImportAlertW),

		forecast:  solarForecast{service: source.Forecast},
		recorded:  recordings{source: source.History},
		hasDaemon: cfg.Daemon.Address != "",
	}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(m.fetchCmd(), m.tickCmd(), frameCmd())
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
		start := time.Now()
		res, err := m.reader.ReadMetrics()
		return metricsMsg{m: res, err: err, took: time.Since(start)}
	}
}

func frameCmd() tea.Cmd {
	return tea.Tick(frameInterval, func(time.Time) tea.Msg { return frameMsg{} })
}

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
			m.showDetails = !m.showDetails
		case "g", "G":
			return m.nextSpan()
		}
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
		m.fetching = false
		if msg.err != nil {
			m.lastErr = msg.err
		} else {
			m.metrics = msg.m
			m.lastErr = nil
			m.lastUpdate = time.Now()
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
	if m.fetching {
		return m, nil
	}
	m.fetching = true
	return m, m.fetchCmd()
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

// RunDashboard shows the dashboard until the user quits. Battery controls are off when controller is nil.
func RunDashboard(source Source, cfg config.Config, controller *control.Controller) error {
	m := NewModel(source, cfg)
	if controller != nil { // a nil pointer in the interface would not be nil
		m.battery.controller = controller
	}
	p := tea.NewProgram(m, tea.WithAltScreen())
	_, err := p.Run()
	return err
}
