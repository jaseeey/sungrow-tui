package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/jaseeey/sungrow-tui/internal/control"
)

const (
	controlRetry    = 5 * time.Second
	defaultPowerW   = 1000
	defaultDuration = 30 * time.Minute
	panelWidth      = 46
	panelHeight     = 8
)

// The requests that can be in progress, as shown.
const (
	checking = "Checking…"
	starting = "Starting…"
	stopping = "Stopping…"
)

type batteryController interface {
	Check() (control.Status, error)
	Limits() (control.Limits, error)
	Start(action control.Action, powerW int, duration time.Duration) (control.Status, error)
	Stop() (control.Status, error)
}

type controlMsg struct {
	status control.Status
	err    error
}

type limitsMsg struct {
	limits control.Limits
	err    error
}

// batteryControl is the state of the charge and discharge controls. The controller is nil when they are off.
type batteryControl struct {
	controller batteryController
	status     control.Status
	isKnown    bool // whether status has been read yet
	err        error
	activity   string // the request in progress, or empty
	queued     *request
	nextCheck  time.Time
	panel      *panel
	isAsking   bool // whether to stop what something else started
	shouldQuit bool // once the session has been stopped
}

type request struct {
	activity string
	call     func() (control.Status, error)
}

// panel is the form for a new session.
type panel struct {
	action       control.Action
	powerW       int
	duration     time.Duration
	limitW       int
	isLimitKnown bool // it takes a moment to read
	isConfirming bool
}

// controlKey handles a key and reports whether it was one for the controls.
func (m model) controlKey(key string) (model, tea.Cmd, bool) {
	b := &m.battery
	if b.controller == nil || key == "ctrl+c" {
		return m, nil, false
	}
	switch {
	case b.panel != nil:
		next, cmd := m.panelKey(key)
		return next, cmd, true
	case b.isAsking:
		b.isAsking = false
		if key == "y" || key == "Y" {
			next, cmd := m.stopSession()
			return next, cmd, true
		}
		return m, nil, true
	}
	switch key {
	case "c", "C":
		next, cmd := m.openPanel(control.Charge)
		return next, cmd, true
	case "x", "X":
		next, cmd := m.openPanel(control.Discharge)
		return next, cmd, true
	case "s", "S":
		if b.activity == stopping || !b.isKnown {
			return m, nil, true
		}
		if b.isStartQueued() {
			b.queued = nil
			return m, nil, true
		}
		if b.status.Session == nil && b.activity != starting {
			b.isAsking = !b.status.Setting.IsSelfConsumption()
			return m, nil, true
		}
		next, cmd := m.stopSession()
		return next, cmd, true
	}
	return m, nil, false
}

func (b batteryControl) isStartQueued() bool {
	return b.queued != nil && b.queued.activity == starting
}

func (m model) openPanel(action control.Action) (model, tea.Cmd) {
	b := &m.battery
	if !b.canStart() {
		return m, nil
	}
	b.err = nil
	b.panel = &panel{action: action, powerW: defaultPowerW, duration: defaultDuration}
	controller := b.controller
	return m, func() tea.Msg {
		limits, err := controller.Limits()
		return limitsMsg{limits, err}
	}
}

func (b batteryControl) canStart() bool {
	isBusy := b.activity == starting || b.activity == stopping || b.queued != nil
	return !isBusy && b.isKnown && b.status.Session == nil && b.status.Setting.IsSelfConsumption()
}

func (m model) panelKey(key string) (model, tea.Cmd) {
	b := &m.battery
	p := *b.panel // a copy, as models are values
	b.panel = &p
	switch key {
	case "esc", "q", "Q", "n", "N":
		if p.isConfirming {
			p.isConfirming = false
		} else {
			b.panel = nil
		}
		return m, nil
	case "enter":
		p.isConfirming = p.limitW >= control.MinPowerW
		return m, nil
	case "y", "Y":
		if !p.isConfirming {
			return m, nil
		}
		b.panel = nil
		controller := b.controller
		return m.request(starting, func() (control.Status, error) {
			return controller.Start(p.action, p.powerW, p.duration)
		})
	}
	if p.isConfirming {
		return m, nil
	}
	switch key {
	case "up", "k":
		p.powerW += powerStep(p.powerW)
	case "down", "j":
		p.powerW -= powerStep(p.powerW - 1)
	case "right", "l":
		p.duration = min(p.duration+durationStep(p.duration), control.MaxDuration)
	case "left", "h":
		p.duration = max(p.duration-durationStep(p.duration-1), control.MinDuration)
	}
	p.clampPower()
	return m, nil
}

func powerStep(watts int) int {
	if watts < 1000 {
		return 100
	}
	return 500
}

func durationStep(d time.Duration) time.Duration {
	if d < 30*time.Minute {
		return 5 * time.Minute
	}
	return 15 * time.Minute
}

func (p *panel) clampPower() {
	p.powerW = max(p.powerW, control.MinPowerW)
	if p.isLimitKnown {
		p.powerW = min(p.powerW, p.limitW)
	}
}

// checkBattery starts a check when one is due.
func (m model) checkBattery() (model, tea.Cmd) {
	b := m.battery
	if b.controller == nil || b.activity != "" || time.Now().Before(b.nextCheck) {
		return m, nil
	}
	return m.request(checking, b.controller.Check)
}

func (m model) controlled(msg controlMsg) (model, tea.Cmd) {
	b := &m.battery
	finished, queued := b.activity, b.queued
	b.activity, b.queued = "", nil
	if msg.status.Note == "" && msg.status.Session == nil {
		msg.status.Note = b.status.Note // until the next session
	}
	b.status, b.err = msg.status, msg.err
	b.isKnown = b.isKnown || msg.err == nil
	wait := control.CheckEvery
	if msg.err != nil {
		wait = controlRetry
	} else if msg.status.Session != nil {
		wait = min(wait, time.Until(msg.status.Session.EndsAt))
	}
	b.nextCheck = time.Now().Add(wait)
	if queued != nil {
		return m.request(queued.activity, queued.call)
	}
	if !b.shouldQuit {
		return m, nil
	}
	if b.status.Session == nil {
		m.isQuitting = true
		return m, tea.Quit
	}
	if finished != stopping && b.isKnown {
		return m.stopSession()
	}
	return m, nil // the checks keep trying
}

func (m model) limited(msg limitsMsg) model {
	b := &m.battery
	if b.panel == nil {
		return m
	}
	if msg.err != nil {
		b.panel, b.err = nil, msg.err
		return m
	}
	p := *b.panel
	p.limitW, p.isLimitKnown = msg.limits.For(p.action), true
	p.clampPower()
	b.panel = &p
	return m
}

// quit stops a session first. A second request quits at once, and the inverter then stops by itself.
func (m model) quit() (model, tea.Cmd) {
	b := &m.battery
	hasSession := b.status.Session != nil || b.activity == starting || b.queued != nil
	isUnsure := b.controller != nil && !b.isKnown // a session from before may be running
	if b.shouldQuit || !hasSession && !isUnsure {
		m.isQuitting = true
		return m, tea.Quit
	}
	b.shouldQuit = true
	b.panel = nil
	if b.activity != "" || isUnsure {
		b.queued = nil
		return m, nil // any session is stopped when this or the first check is done
	}
	return m.stopSession()
}

func (m model) stopSession() (model, tea.Cmd) {
	return m.request(stopping, m.battery.controller.Stop)
}

// request runs one controller call, after the one in progress if there is one.
func (m model) request(activity string, call func() (control.Status, error)) (model, tea.Cmd) {
	if m.battery.activity != "" {
		m.battery.queued = &request{activity, call}
		return m, nil
	}
	m.battery.activity = activity
	return m, func() tea.Msg {
		status, err := call()
		return controlMsg{status, err}
	}
}

func (m model) drawPanel(c canvas) {
	if m.battery.panel != nil {
		m.battery.panel.draw(c)
	}
}

// controlText says what the battery has been told to do, or is empty when there is nothing to say.
func (m model) controlText() (string, lipgloss.Color) {
	b := m.battery
	setting := b.status.Setting
	switch {
	case b.isAsking:
		return "Stop what something else started?  y yes  any other key no", solarColor
	case b.shouldQuit && b.err != nil:
		return "Not stopped. q quits anyway, and the inverter should stop within a minute: " + firstLine(b.err), errorColor
	case b.err != nil:
		return "Battery control: " + firstLine(b.err), errorColor
	case b.activity == starting || b.isStartQueued():
		return starting, textColor
	case b.activity == stopping:
		return stopping, textColor
	case b.status.Session != nil:
		s := b.status.Session
		left := max(time.Until(s.EndsAt), 0).Round(time.Second)
		return fmt.Sprintf("%s at %s   %s left", actionText(s.Action), formatPower(float64(s.PowerW)), left), batteryColor
	case b.controller == nil || !b.isKnown:
		return "", dimColor
	case !setting.IsSelfConsumption():
		return "Something else is controlling the battery" + settingText(setting), solarColor
	case b.status.Note != "":
		return b.status.Note, solarColor
	}
	return "Self-consumption", dimColor
}

func firstLine(err error) string {
	line, _, _ := strings.Cut(err.Error(), "\n")
	return line
}

func settingText(s control.Setting) string {
	if action := control.Action(s.Command); action == control.Charge || action == control.Discharge {
		return fmt.Sprintf(": %s at %s", strings.ToLower(actionText(action)), formatPower(float64(s.PowerW)))
	}
	return ""
}

func actionText(action control.Action) string {
	if action == control.Charge {
		return "Charging"
	}
	return "Discharging"
}

func (p *panel) draw(c canvas) {
	corner := point{max((len(c[0])-panelWidth)/2, 0), max((len(c)-panelHeight)/2, 0)}
	title, color := "Charge battery", batteryColor
	if p.action == control.Discharge {
		title = "Discharge battery"
	}
	for y := range panelHeight {
		c.text(corner.x, corner.y+y, strings.Repeat(" ", panelWidth), textColor)
	}
	c.box(corner, panelWidth, panelHeight, title, color, dimColor)
	limit := "reading limit…"
	if p.isLimitKnown {
		limit = "max " + formatPower(float64(p.limitW))
	}
	keys := "enter continue   esc cancel"
	if p.isConfirming {
		keys = "y start now   esc back"
	}
	x := corner.x + 3
	c.text(x, corner.y+1, "Power     "+formatPower(float64(p.powerW)), textColor)
	c.text(x+20, corner.y+1, "↑↓  "+limit, dimColor)
	c.text(x, corner.y+2, "Duration  "+durationText(p.duration), textColor)
	c.text(x+20, corner.y+2, "←→  until "+time.Now().Add(p.duration).Format("15:04"), dimColor)
	c.text(x, corner.y+3, keys, color)
	c.text(x, corner.y+5, "This is the battery's power, so solar and", dimColor)
	c.text(x, corner.y+6, "home use change what the grid sees.", dimColor)
}

func durationText(d time.Duration) string {
	if d < time.Hour {
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
	return fmt.Sprintf("%d h %02d min", int(d.Hours()), int(d.Minutes())%60)
}
