package tui

import (
	"math"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"sungrow-manager/internal/config"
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

type model struct {
	reader   *sg.Reader
	host     string
	unitID   uint8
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

	phase       [nodeCount]float64 // how far the arrows on each line have moved, in cells
	isPaused    bool
	showDetails bool
}

func NewModel(reader *sg.Reader, cfg config.Config) model {
	return model{
		reader:   reader,
		host:     cfg.Host,
		unitID:   cfg.UnitID,
		interval: cfg.Interval,
		timeout:  cfg.Timeout,
		fetching: true, // Init starts the first read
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
		switch msg.String() {
		case "q", "Q", "ctrl+c":
			m.quitting = true
			return m, tea.Quit
		case "r", "R":
			return m.startFetch()
		case "a", "A":
			m.isPaused = !m.isPaused
		case "d", "D":
			m.showDetails = !m.showDetails
		}
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil
	case tickMsg:
		next, fetch := m.startFetch()
		return next, tea.Batch(fetch, m.tickCmd())
	case frameMsg:
		return m.advanceArrows(), frameCmd()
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
		return m.record(), nil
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

func RunDashboard(reader *sg.Reader, cfg config.Config) error {
	p := tea.NewProgram(NewModel(reader, cfg), tea.WithAltScreen())
	_, err := p.Run()
	return err
}
