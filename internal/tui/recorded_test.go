package tui

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jaseeey/sungrow-tui/internal/config"
	"github.com/jaseeey/sungrow-tui/internal/forecast"
	"github.com/jaseeey/sungrow-tui/internal/recording"
)

type fakeRecorder struct {
	asked []time.Duration
	err   error
}

// History has a reading every ten seconds of the last hour, and averages before that.
func (f *fakeRecorder) History(span time.Duration) ([]recording.Sample, error) {
	f.asked = append(f.asked, span)
	if f.err != nil {
		return nil, f.err
	}
	var samples []recording.Sample
	solar, home := 5000.0, 1000.0
	now := time.Now()
	for at := now.Add(-span); at.Before(now); {
		s := recording.Sample{At: at, SolarW: &solar, HomeW: &home}
		if now.Sub(at) > time.Hour {
			s.Readings = 100
			at = at.Add(5 * time.Minute)
		} else {
			at = at.Add(10 * time.Second)
		}
		samples = append(samples, s)
	}
	return samples, nil
}

func TestGraphStartsWithWhatWasRecorded(t *testing.T) {
	m := recordedDashboard(&fakeRecorder{})
	if span := m.history[len(m.history)-1].at.Sub(m.history[0].at); span < 10*time.Minute {
		t.Errorf("the graph starts with %v, want at least 10 minutes", span)
	}
	if m.trend.at.Sub(m.trend.start) < 50*time.Minute {
		t.Errorf("the trend spans %v, want at least 50 minutes", m.trend.at.Sub(m.trend.start))
	}
	for _, s := range m.history[1:] {
		if s.watts[solar] != 5000 {
			t.Fatalf("the line breaks at %v", s.at)
		}
	}
	if _, fetch := m.refreshRecorded(); fetch != nil {
		t.Error("it is fetched again")
	}
}

func TestGraphSpansTakeTurns(t *testing.T) {
	source := &fakeRecorder{}
	m := recordedDashboard(source)
	for _, want := range []string{"Last hour", "Last day", "Last week"} {
		next, fetch := m.nextSpan()
		if view := next.View(); !strings.Contains(view, want+" (loading)") {
			t.Errorf("%s: not loading", want)
		}
		m = next.gotRecorded(fetch().(recordedMsg))
		if view := m.View(); !strings.Contains(view, want+" ") || strings.Contains(view, "(") {
			t.Errorf("%s is not shown:\n%s", want, view)
		}
		if _, again := m.refreshRecorded(); again != nil {
			t.Errorf("%s is fetched again at once", want)
		}
	}
	if m, _ = m.nextSpan(); !strings.Contains(m.View(), "Last 10 minutes") {
		t.Error("the live graph is not shown again")
	}
}

func TestGraphIgnoresALateAnswer(t *testing.T) {
	m, fetchHour := recordedDashboard(&fakeRecorder{}).nextSpan()
	late := fetchHour().(recordedMsg)
	m, _ = m.nextSpan()
	if m = m.gotRecorded(late); len(m.recorded.long) > 0 || !m.recorded.isLoading {
		t.Errorf("recorded = %+v, want the late answer ignored and still loading", m.recorded)
	}
}

func TestGraphWithoutTheDaemon(t *testing.T) {
	source := &fakeRecorder{err: errors.New("offline")}
	m := recordedDashboard(source)
	if m.recorded.isFilled || len(m.history) != 1 {
		t.Errorf("filled %v with %d samples, want false with 1", m.recorded.isFilled, len(m.history))
	}
	m, fetch := m.nextSpan()
	if m = m.gotRecorded(fetch().(recordedMsg)); !strings.Contains(m.View(), "Last hour (not available)") {
		t.Error("the failure is not shown")
	}
	m, fetch = showing(flowMetrics(0, 0, 0, 0)).nextSpan()
	if fetch != nil || m.recorded.chosen != 0 || strings.Contains(m.View(), "graph") {
		t.Error("there are longer graphs without a daemon")
	}
}

func TestRecordedGapsBreakTheLine(t *testing.T) {
	watts, at := 1.0, time.Now()
	for name, c := range map[string]struct {
		apart    time.Duration
		readings int
		want     int
	}{
		"readings":        {10 * time.Second, 0, 2},
		"missed readings": {5 * time.Minute, 0, 3},
		"averages":        {5 * time.Minute, 9, 2},
		"missed averages": {15 * time.Minute, 9, 3},
	} {
		samples := []recording.Sample{
			{At: at, SolarW: &watts, Readings: c.readings},
			{At: at.Add(c.apart), SolarW: &watts, Readings: c.readings},
		}
		if h := fromRecorded(samples, time.Hour); len(h) != c.want {
			t.Errorf("%s: %d samples, want %d", name, len(h), c.want)
		}
	}
}

func TestForecastGoesAwayWhenTheDaemonHasNone(t *testing.T) {
	m := forecasting(forecast.Day{}, forecast.Day{}, 0).forecasted(forecastMsg{err: forecast.ErrOff})
	if m.forecast.service != nil || m.forecastLines() != nil {
		t.Errorf("forecast = %+v, want no service and no lines", m.forecast)
	}
}

func TestOldGraphsSayThatTheyAreOld(t *testing.T) {
	source := &fakeRecorder{}
	m, fetch := recordedDashboard(source).nextSpan()
	m = m.gotRecorded(fetch().(recordedMsg))
	if last := m.recorded.long[len(m.recorded.long)-1]; time.Since(last.at) > time.Minute || !math.IsNaN(last.watts[solar]) {
		t.Errorf("the graph does not end now: %+v", last)
	}
	m = m.gotRecorded(recordedMsg{span: time.Hour, err: errors.New("offline")})
	if !strings.Contains(m.View(), "Last hour (not updating)") {
		t.Error("the failure is not shown")
	}
}

// recordedDashboard has had its first reading and the answer about what came before.
func TestLastHourIsWholeWhenItFillsTheLiveGraphToo(t *testing.T) {
	source := &fakeRecorder{}
	m := newModel(Source{History: source}, config.Default())
	now := time.Now().Round(0)
	m.history = steady(now.Add(-time.Minute), time.Minute, [nodeCount]float64{})
	m.recorded.chosen = 1
	samples, _ := source.History(prefillSpan)
	m = m.gotRecorded(recordedMsg{span: prefillSpan, samples: samples})
	if got := m.recorded.long; len(got) < 300 {
		t.Errorf("the last hour has %d samples, want one for every ten seconds", len(got))
	}
}

func recordedDashboard(source *fakeRecorder) model {
	var next tea.Model = newModel(Source{Name: "through a daemon", History: source}, config.Default())
	next, _ = next.Update(tea.WindowSizeMsg{Width: 140, Height: 50})
	next, _ = next.Update(metricsMsg{m: flowMetrics(5000, 1000, 0, -4000)})
	m := next.(model)
	m.recorded.isLoading = false // the command was made by the reading and is made again here
	m, fetch := m.refreshRecorded()
	next, _ = m.Update(fetch())
	return next.(model)
}

func TestToolbarShowsWhenTheInverterWasRead(t *testing.T) {
	metrics := flowMetrics(5000, 1000, 0, -4000)
	metrics.Timestamp = time.Now().Add(-25 * time.Second)
	if _, detail, _ := showing(metrics).connectionText(); !strings.Contains(detail, metrics.Timestamp.Format(time.TimeOnly)) {
		t.Errorf("detail = %q, want the time %s", detail, metrics.Timestamp.Format(time.TimeOnly))
	}
}
