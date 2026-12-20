package tui

import (
	"fmt"
	"math"
	"slices"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jaseeey/sungrow-tui/internal/forecast"
	"github.com/jaseeey/sungrow-tui/internal/recording"
)

const (
	prefillSpan    = time.Hour // fills the graph at the start, and tells whether solar is ramping up or down
	recordedRetry  = 15 * time.Second
	recordedPoints = 240              // a graph is fetched again once this part of its span has passed
	detailGap      = 2 * time.Minute  // between readings before the line breaks
	averageGap     = 11 * time.Minute // the same for averages over five minutes
	nightSunlight  = 10               // W/m², as the hourly forecast fades out slowly after sunset
)

// recorder is the part of daemon.Client that the graphs use.
type recorder interface {
	History(span time.Duration) ([]recording.Sample, error)
}

type graphSpan struct {
	title  string
	length time.Duration
}

// longSpans are the graphs that only a daemon has the history for.
var longSpans = []graphSpan{{"Last hour", time.Hour}, {"Last day", 24 * time.Hour}, {"Last week", 7 * 24 * time.Hour}}

// recordings is off when there is no source.
type recordings struct {
	source    recorder
	isFilled  bool      // the live graph has what came before it
	due       time.Time // for the live graph until it is filled, and for a longer one after that
	isLoading bool
	chosen    int // counts from 1 in longSpans, and is 0 for the live graph
	long      history
	err       error
}

type recordedMsg struct {
	span    time.Duration
	samples []recording.Sample
	err     error
}

// nextSpan shows the next longer graph, and the live one after the longest.
func (m model) nextSpan() (model, tea.Cmd) {
	r := &m.recorded
	if r.source == nil {
		return m, nil
	}
	r.chosen = (r.chosen + 1) % (len(longSpans) + 1)
	r.long, r.err, r.due, r.isLoading = nil, nil, time.Time{}, false
	m.marked = time.Time{}
	return m.refreshRecorded()
}

// refreshRecorded fetches what the graph on screen still needs.
func (m model) refreshRecorded() (model, tea.Cmd) {
	r, now := &m.recorded, time.Now().Round(0)
	if r.source == nil || r.isLoading || now.Before(r.due) || r.isFilled && r.chosen == 0 {
		return m, nil
	}
	span := prefillSpan
	if r.chosen > 0 {
		span = longSpans[r.chosen-1].length
	}
	r.isLoading = true
	source := r.source
	return m, func() tea.Msg {
		samples, err := source.History(span)
		return recordedMsg{span, samples, err}
	}
}

func (m model) gotRecorded(msg recordedMsg) model {
	r, now := &m.recorded, time.Now().Round(0)
	if msg.err == nil && !r.isFilled && msg.span == prefillSpan {
		m = m.prefill(slices.Clone(msg.samples))
	}
	if r.chosen > 0 && msg.span != longSpans[r.chosen-1].length {
		return m // the answer for a graph that is no longer on screen
	}
	r.isLoading, r.err = false, msg.err
	r.due = now.Add(recordedRetry)
	if msg.err != nil || r.chosen == 0 {
		return m
	}
	r.long = fromRecorded(msg.samples, msg.span)
	if len(r.long) > 0 { // it ends now, with a blank for the time since the last reading
		r.long = r.long.add(missed(now), msg.span, msg.span)
	}
	r.due = now.Add(max(recordedRetry, msg.span/recordedPoints))
	return m
}

// prefill puts what was recorded before the dashboard opened in front of its own readings.
func (m model) prefill(samples []recording.Sample) model {
	if len(m.history) > 0 {
		samples = slices.DeleteFunc(samples, func(s recording.Sample) bool { return !s.At.Before(m.history[0].at) })
	}
	h := fromRecorded(samples, prefillSpan)
	for i, s := range m.history {
		gap := m.staleAfter()
		if i == 0 {
			gap = max(gap, detailGap)
		}
		h = h.add(s, gap, prefillSpan)
	}
	m.trend = sunTrend{}
	for _, s := range h {
		m.trend = m.trend.add(s.at, s.watts[solar], s.watts[home])
	}
	m.history, m.recorded.isFilled = h, true
	return m
}

func fromRecorded(samples []recording.Sample, window time.Duration) history {
	known := func(value *float64) float64 {
		if value == nil {
			return math.NaN()
		}
		return *value
	}
	var h history
	for i, s := range samples {
		next := sample{at: s.At, percent: known(s.LevelPercent)}
		next.watts[solar], next.watts[home] = known(s.SolarW), known(s.HomeW)
		next.watts[battery], next.watts[grid] = known(s.BatteryW), known(s.GridW)
		if s.Weather != nil && s.TemperatureC != nil {
			isNight := s.SunlightWm2 != nil && *s.SunlightWm2 < nightSunlight
			next.weather = &forecast.Current{
				Weather: forecast.Weather(*s.Weather), TemperatureC: *s.TemperatureC, IsNight: isNight}
		}
		gap := averageGap
		if i > 0 && s.Readings == 0 && samples[i-1].Readings == 0 {
			gap = detailGap
		}
		h = h.add(next, gap, window)
	}
	return h
}

// graphed is what the graph on screen shows.
func (m model) graphed() (h history, window time.Duration, title string) {
	r := m.recorded
	if r.chosen == 0 {
		return m.history, m.liveWindow(), fmt.Sprintf("Last %.0f minutes", m.liveWindow().Minutes())
	}
	span := longSpans[r.chosen-1]
	switch {
	case len(r.long) > 0 && r.err != nil:
		return r.long, span.length, span.title + " (not updating)"
	case len(r.long) > 0:
	case r.err != nil:
		return nil, span.length, span.title + " (not available)"
	case r.isLoading:
		return nil, span.length, span.title + " (loading)"
	}
	return r.long, span.length, span.title
}
