package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jaseeey/sungrow-tui/internal/config"
	"github.com/jaseeey/sungrow-tui/internal/control"
)

type start struct {
	action   control.Action
	powerW   int
	duration time.Duration
}

type fakeController struct {
	status control.Status
	err    error
	starts []start
	stops  int
}

func (f *fakeController) Check() (control.Status, error) { return f.status, f.err }

func (f *fakeController) Limits() (control.Limits, error) {
	return control.Limits{ChargeW: 3000, DischargeW: 15000}, f.err
}

func (f *fakeController) Start(action control.Action, powerW int, duration time.Duration) (control.Status, error) {
	f.starts = append(f.starts, start{action, powerW, duration})
	f.status = control.Status{
		Setting: control.Setting{Mode: 3, Command: uint16(action), PowerW: uint16(powerW)},
		Session: &control.Session{Action: action, PowerW: uint16(powerW), EndsAt: time.Now().Add(duration)},
	}
	return f.status, f.err
}

func (f *fakeController) Stop() (control.Status, error) {
	f.stops++
	if f.err == nil {
		f.status = control.Status{}
	}
	return f.status, f.err
}

func TestControlsAreOffByDefault(t *testing.T) {
	m, _ := keyed(newModel(Source{}, config.Default()), "c", "x", "s")
	if m.battery.panel != nil || strings.Contains(m.View(), "c charge") {
		t.Errorf("controls shown:\n%s", m.View())
	}
}

func TestStartNeedsConfirming(t *testing.T) {
	f := &fakeController{}
	m, _ := keyed(controlling(f), "x", "up", "up", "right", "y", "enter")
	if len(f.starts) != 0 || !strings.Contains(m.View(), "y start now") {
		t.Fatalf("starts %v, screen, want none before the question:\n%s", f.starts, m.View())
	}
	m, _ = keyed(m, "y")
	if len(f.starts) != 1 || f.starts[0] != (start{control.Discharge, 2000, 45 * time.Minute}) {
		t.Fatalf("starts = %v, want one discharge at 2000 W for 45m", f.starts)
	}
	if view := m.View(); !strings.Contains(view, "Discharging at 2.0 kW") || !strings.Contains(view, "left") {
		t.Errorf("session not shown:\n%s", view)
	}
}

func TestPanelCanBeCancelled(t *testing.T) {
	f := &fakeController{}
	m, isQuit := keyed(controlling(f), "c", "enter", "esc", "esc", "y", "c", "q")
	if len(f.starts) != 0 || isQuit || m.battery.panel != nil {
		t.Errorf("starts %v, quit %v, panel %v, want none, false and nil", f.starts, isQuit, m.battery.panel)
	}
}

func TestPanelStaysWithinTheLimit(t *testing.T) {
	m, _ := keyed(controlling(&fakeController{}), "c", "up", "up", "up", "up", "up", "up", "up")
	if got := m.battery.panel.powerW; got != 3000 {
		t.Errorf("power = %d W, want the 3000 W limit", got)
	}
	for range 60 {
		m, _ = keyed(m, "j", "h")
	}
	if p := m.battery.panel; p.powerW != control.MinPowerW || p.duration != control.MinDuration {
		t.Errorf("lowest is %d W for %v, want %d W for %v",
			p.powerW, p.duration, control.MinPowerW, control.MinDuration)
	}
}

func TestPanelShowsALimitOfNothing(t *testing.T) {
	m, _ := keyed(controlling(&fakeController{}), "c")
	if view := m.limited(limitsMsg{}).View(); strings.Contains(view, "reading limit") || !strings.Contains(view, "max 0 W") {
		t.Errorf("want \"max 0 W\" once the limit is read:\n%s", view)
	}
}

func TestStopKeyStopsTheSession(t *testing.T) {
	f := &fakeController{}
	m, _ := keyed(controlling(f), "c", "enter", "y", "s")
	if f.stops != 1 || m.battery.status.Session != nil {
		t.Errorf("stops = %d, session = %v, want 1 and none", f.stops, m.battery.status.Session)
	}
}

func TestStopDuringACheckIsNotLost(t *testing.T) {
	f := &fakeController{}
	m, _ := keyed(controlling(f), "c", "enter", "y")
	m.battery.nextCheck = time.Time{}
	m, check := m.checkBattery()
	m, _ = keyed(m, "s")
	if f.stops != 0 {
		t.Fatal("two requests at once")
	}
	_, stop := m.Update(check())
	if stop == nil {
		t.Fatal("the stop was dropped")
	}
	stop()
	if f.stops != 1 {
		t.Errorf("stops = %d, want 1", f.stops)
	}
}

func TestStopOverridesAQueuedStart(t *testing.T) {
	f := &fakeController{}
	m, _ := keyed(controlling(f), "c", "enter")
	m.battery.nextCheck = time.Time{}
	m, check := m.checkBattery()
	m, _ = keyed(m, "y")
	if !strings.Contains(m.View(), starting) {
		t.Error("the queued start is not shown")
	}
	m, _ = keyed(m, "s")
	for next, cmd := tea.Model(m), check; cmd != nil; {
		next, cmd = next.Update(cmd())
	}
	if len(f.starts) != 0 {
		t.Errorf("starts = %v, want none", f.starts)
	}
}

func TestQuitDropsAQueuedStart(t *testing.T) {
	f := &fakeController{}
	m, _ := keyed(controlling(f), "c", "enter")
	m.battery.nextCheck = time.Time{}
	m, check := m.checkBattery()
	m, _ = keyed(m, "y", "q")
	next, _ := m.Update(check())
	if len(f.starts) != 0 || !next.(model).isQuitting {
		t.Errorf("starts = %v, quitting %v, want none and true", f.starts, next.(model).isQuitting)
	}
}

func TestQuitBeforeTheFirstCheckStopsAResumedSession(t *testing.T) {
	f := &fakeController{status: control.Status{
		Setting: control.Setting{Mode: 3, Command: 0xBB, PowerW: 1000},
		Session: &control.Session{Action: control.Discharge, PowerW: 1000, EndsAt: time.Now().Add(time.Hour)},
	}}
	m := newModel(Source{}, config.Default())
	m.battery.controller = f
	m, isQuit := keyed(m, "q")
	if isQuit {
		t.Fatal("quit without stopping")
	}
	m, check := m.checkBattery()
	for next, cmd := tea.Model(m), check; cmd != nil && !isQuit; {
		msg := cmd()
		_, isQuit = msg.(tea.QuitMsg)
		next, cmd = next.Update(msg)
	}
	if f.stops != 1 || !isQuit {
		t.Errorf("stops %d, quit %v, want 1 and true", f.stops, isQuit)
	}
}

func TestFramesRunTheChecks(t *testing.T) {
	m := controlling(&fakeController{})
	next, _ := m.Update(frameMsg{})
	if got := next.(model).battery.activity; got != "" {
		t.Errorf("checked again at once: %q", got)
	}
	m.battery.nextCheck = time.Now().Add(-time.Second)
	next, _ = m.Update(frameMsg{})
	if got := next.(model).battery.activity; got != checking {
		t.Errorf("activity = %q when a check is due, want %q", got, checking)
	}
}

func TestStartWaitsForTheLimit(t *testing.T) {
	m := controlling(&fakeController{})
	for _, msg := range []tea.KeyMsg{{Type: tea.KeyRunes, Runes: []rune("c")}, {Type: tea.KeyEnter}} {
		next, _ := m.Update(msg) // without running the read of the limit
		m = next.(model)
	}
	if m.battery.panel.isConfirming {
		t.Error("can start without knowing the limit")
	}
}

func TestStoppingOthersNeedsConfirming(t *testing.T) {
	f := &fakeController{status: control.Status{Setting: control.Setting{Mode: 2, Command: 0xAA, PowerW: 3000}}}
	m := controlling(f)
	if !strings.Contains(m.View(), "Something else is controlling the battery: charging at 3.0 kW") {
		t.Errorf("not shown:\n%s", m.View())
	}
	if opened, _ := keyed(m, "c"); opened.battery.panel != nil {
		t.Error("offered to start over something else")
	}
	m, _ = keyed(m, "c", "s", "n")
	if f.stops != 0 || len(f.starts) != 0 || m.battery.panel != nil {
		t.Fatalf("stops %d, starts %v, want none of either and no panel", f.stops, f.starts)
	}
	if keyed(m, "s", "y"); f.stops != 1 {
		t.Errorf("stops = %d, want 1", f.stops)
	}
}

func TestQuitStopsTheSessionFirst(t *testing.T) {
	f := &fakeController{}
	m, _ := keyed(controlling(f), "c", "enter", "y")
	if _, isQuit := keyed(m, "q"); !isQuit || f.stops != 1 {
		t.Errorf("quit %v after %d stops, want true after 1", isQuit, f.stops)
	}
}

func TestQuitWaitsForAFailedStopUnlessRepeated(t *testing.T) {
	f := &fakeController{}
	m, _ := keyed(controlling(f), "c", "enter", "y")
	f.err = errors.New("connection lost")
	m, isQuit := keyed(m, "q")
	if isQuit || !strings.Contains(m.View(), "Not stopped") {
		t.Fatalf("quit %v:\n%s", isQuit, m.View())
	}
	if _, isQuit := keyed(m, "q"); !isQuit {
		t.Error("the second q did not quit")
	}
}

func TestPanelAndBannerFitAnyWindow(t *testing.T) {
	f := &fakeController{}
	m, _ := keyed(controlling(f), "x", "enter")
	for width := 1; width < 130; width += 3 {
		for height := 1; height < 70; height += 3 {
			next, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: height})
			if rows := strings.Split(next.View(), "\n"); len(rows) != height {
				t.Fatalf("%dx%d: %d rows, want as many as the height", width, height, len(rows))
			}
		}
	}
}

func TestToolbarShowsTheSessionBesideTheStatus(t *testing.T) {
	m, _ := keyed(controlling(&fakeController{}), "x", "enter", "y")
	next, _ := m.Update(metricsMsg{m: flowMetrics(0, 1000, 0, 1000)})
	rows := toolbarRows(next.(model))
	if !strings.HasPrefix(rows[0], "╭─ Sungrow") || !strings.HasPrefix(rows[2], "╰") {
		t.Errorf("no border:\n%s", strings.Join(rows, "\n"))
	}
	for _, want := range []string{"│ Discharging at 1.0 kW", "left", "● live"} {
		if !strings.Contains(rows[1], want) {
			t.Errorf("missing %q in %q", want, rows[1])
		}
	}
}

func TestToolbarShowsReadProblemsOverTheIdleText(t *testing.T) {
	m := controlling(&fakeController{})
	if row := toolbarRows(m)[1]; !strings.Contains(row, "Self-consumption") {
		t.Errorf("row = %q, want Self-consumption", row)
	}
	next, _ := m.Update(metricsMsg{err: errors.New("cannot connect")})
	if row := toolbarRows(next.(model))[1]; !strings.Contains(row, "cannot connect") || !strings.Contains(row, "○ offline") {
		t.Errorf("row = %q, want the error and ○ offline", row)
	}
}

func TestAnyKeyDismissesTheNote(t *testing.T) {
	m := controlling(&fakeController{status: control.Status{Note: "ended early"}})
	if !strings.Contains(m.View(), "ended early") {
		t.Fatal("the note is not shown")
	}
	if m, _ = keyed(m, "a"); strings.Contains(m.View(), "ended early") {
		t.Error("the note is still shown")
	}
}

// toolbarRows are the rows of the toolbar with its border, above the totals.
func toolbarRows(m model) []string {
	l := m.layout()
	return strings.Split(m.View(), "\n")[l.toolbarTop():l.totalsTop()]
}

// keyed presses keys in turn, running every command they lead to.
func keyed(m model, keys ...string) (model, bool) {
	isQuit := false
	for _, key := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
		switch key {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		case "up":
			msg = tea.KeyMsg{Type: tea.KeyUp}
		case "right":
			msg = tea.KeyMsg{Type: tea.KeyRight}
		}
		next, cmd := m.Update(msg)
		m = next.(model)
		for cmd != nil {
			result := cmd()
			if _, isQuit = result.(tea.QuitMsg); isQuit {
				break
			}
			next, cmd = m.Update(result)
			m = next.(model)
		}
	}
	return m, isQuit
}

func TestKeysOfferOnlyWhatWorks(t *testing.T) {
	m := controlling(&fakeController{})
	if view := m.View(); !strings.Contains(view, "c charge") || strings.Contains(view, "s stop") {
		t.Errorf("idle:\n%s", view)
	}
	m.battery.status.Session = &control.Session{Action: control.Charge, PowerW: 1000, EndsAt: time.Now().Add(time.Hour)}
	if view := m.View(); strings.Contains(view, "c charge") || !strings.Contains(view, "s stop") {
		t.Errorf("charging:\n%s", view)
	}
}

func controlling(f *fakeController) model {
	m := newModel(Source{}, config.Default())
	m.battery.controller = f
	next, cmd := m.checkBattery()
	done, _ := next.Update(cmd())
	return done.(model)
}
