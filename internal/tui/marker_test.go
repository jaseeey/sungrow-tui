package tui

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jaseeey/sungrow-tui/internal/control"
	"github.com/jaseeey/sungrow-tui/internal/forecast"
	"github.com/jaseeey/sungrow-tui/internal/recording"
)

func TestClickShowsTheFiguresOfThatMoment(t *testing.T) {
	m := rampingDashboard(140)
	for _, x := range []int{50, 80, 110} {
		marked := clicked(m, x)
		age := time.Since(marked.marked)
		minutes := 10 - age.Minutes()
		if want := float64(x-2-graphLabelWidth) / 124 * 10; math.Abs(minutes-want) > 0.1 {
			t.Errorf("a click on column %d marks minute %.2f, want %.2f", x, minutes, want)
		}
		legend, title := graphText(marked)
		var kilowatts float64 // as many as there are minutes
		_, value, _ := strings.Cut(legend, "Solar ")
		if _, err := fmt.Sscanf(value, "%f kW", &kilowatts); err != nil || math.Abs(kilowatts-minutes) > 0.1 {
			t.Errorf("column %d: legend = %q, want about %.1f kW of solar", x, legend, minutes)
		}
		for _, want := range []string{"Battery 4.0 kW charging", "Grid 1.5 kW importing", "Home 2.0 kW", "Battery level 80%"} {
			if !strings.Contains(legend, want) {
				t.Errorf("legend = %q, want %q in it", legend, want)
			}
		}
		p, _ := marked.shownPlot()
		column, _ := p.marker(marked.marked)
		if want := p.from(column).Format(time.TimeOnly); !strings.Contains(title, want) {
			t.Errorf("title = %q, want the time %s", title, want)
		}
	}
}

func TestMarkerFollowsADrag(t *testing.T) {
	m := clicked(rampingDashboard(140), 50)
	before := m.marked
	next, _ := m.Update(tea.MouseMsg{X: 90, Y: graphRow(m), Button: tea.MouseButtonLeft, Action: tea.MouseActionMotion})
	if got := next.(model).marked; !got.After(before) {
		t.Errorf("marked = %v after dragging to the right, want later than %v", got, before)
	}
	next, _ = m.Update(tea.MouseMsg{X: 90, Y: graphRow(m), Button: tea.MouseButtonNone, Action: tea.MouseActionMotion})
	if got := next.(model).marked; got != before {
		t.Errorf("marked = %v after moving without a button, want %v", got, before)
	}
}

func TestClicksBesideTheGraphAreIgnored(t *testing.T) {
	m := rampingDashboard(140)
	for _, y := range []int{0, 20, m.height - 1} {
		next, _ := m.Update(tea.MouseMsg{X: 50, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
		if !next.(model).marked.IsZero() {
			t.Errorf("a click on row %d places a marker", y)
		}
	}
	m.battery.panel = &panel{action: control.Charge}
	if !clicked(m, 50).marked.IsZero() {
		t.Error("a click behind the battery panel places a marker")
	}
	m.battery.panel = nil
	if !clicked(press(m, "d"), 50).marked.IsZero() {
		t.Error("a click on the details places a marker")
	}
	if empty := clicked(model{width: 140, height: 50}, 50); !empty.marked.IsZero() {
		t.Error("a click on an empty graph places a marker")
	}
}

func TestMarkerStaysOnItsMoment(t *testing.T) {
	m := clicked(rampingDashboard(140), 60)
	legend, title := graphText(m)
	x := markerColumn(t, m)
	latest := m.history[len(m.history)-1]
	latest.at = latest.at.Add(time.Minute)
	m.history = m.history.add(latest, time.Hour, 10*time.Minute)
	if got, gotTitle := graphText(m); got != legend || gotTitle != title {
		t.Errorf("a minute later it shows %q at %q, want %q at %q", got, gotTitle, legend, title)
	}
	if moved := x - markerColumn(t, m); moved < 12 || moved > 13 {
		t.Errorf("it moved %d columns to the left in a minute, want 12 or 13", moved)
	}
	latest.at = latest.at.Add(9 * time.Minute)
	m.history = m.history.add(latest, time.Hour, 10*time.Minute)
	if legend, _ := graphText(m); strings.Contains(legend, "kW") {
		t.Errorf("legend = %q after the marker left the graph, want no figures", legend)
	}
}

func TestArrowKeysMoveTheMarker(t *testing.T) {
	m := rampingDashboard(140)
	latest := pressed(m, tea.KeyLeft)
	if age := m.history[len(m.history)-1].at.Sub(latest.marked); age > 3*time.Second || age < -3*time.Second {
		t.Errorf("the first key marks a moment %v before the latest, want the latest", age)
	}
	earlier := pressed(latest, tea.KeyLeft)
	if step := earlier.marked.Sub(pressed(earlier, tea.KeyLeft).marked); step < 2*time.Second || step > 3*time.Second {
		t.Errorf("a step is %v, want one column of 2.4s", step)
	}
	if got := pressed(earlier, tea.KeyRight).marked; !got.Equal(latest.marked) {
		t.Errorf("back to the right = %v, want %v", got, latest.marked)
	}
	if got := pressed(latest, tea.KeyRight).marked; !got.Equal(latest.marked) {
		t.Errorf("beyond the right edge = %v, want %v", got, latest.marked)
	}
	for range 300 {
		earlier = pressed(earlier, tea.KeyLeft)
	}
	markerColumn(t, earlier) // it stops at the left edge
	if got := pressed(latest, tea.KeyEsc); !got.marked.IsZero() {
		t.Error("esc leaves the marker")
	}
}

func TestFirstArrowKeyFindsAReading(t *testing.T) {
	m := rampingDashboard(140)
	latest := m.history[len(m.history)-1].at
	for range 5 {
		latest = latest.Add(5 * time.Second)
		m.history = append(m.history, missed(latest))
	}
	if legend, _ := graphText(pressed(m, tea.KeyLeft)); !strings.Contains(legend, "Home 2.0 kW") {
		t.Errorf("legend = %q, want the last reading", legend)
	}
}

func TestMarkerSurvivesResizing(t *testing.T) {
	m := rampingDashboard(140)
	for range 50 {
		for i := range m.history {
			m.history[i].at = m.history[i].at.Add(97 * time.Millisecond)
		}
		marked := pressed(clicked(m, 60), tea.KeyEsc)
		marked = pressed(marked, tea.KeyRight)
		for width := 100; width < 200; width++ {
			marked.width = width
			if legend, _ := graphText(marked); !strings.Contains(legend, "Home 2.0 kW") {
				t.Fatalf("width %d: legend = %q, want the marked figures", width, legend)
			}
		}
	}
}

func TestMarkerWorksInVeryWideWindows(t *testing.T) { // where column numbers do not fit in 32 bits
	m := rampingDashboard(600)
	if age := time.Since(clicked(m, 300).marked); age < 4*time.Minute || age > 6*time.Minute {
		t.Errorf("a click in the middle marks %v ago, want about 5 minutes", age)
	}
}

func TestMarkerShowsWhatItsColumnCovers(t *testing.T) {
	m := recordedDashboard(&fakeRecorder{})
	m, _ = m.nextSpan()
	m, _ = m.nextSpan()
	m, fetch := m.nextSpan()
	m = clicked(m.gotRecorded(fetch().(recordedMsg)), 60)
	from, to := m.marked.Add(-20*time.Minute), m.marked.Add(20*time.Minute)
	_, title := graphText(m)
	_, span, _ := strings.Cut(title, " · ")
	start, end, isRange := strings.Cut(strings.Fields(span + " x x")[1], "–")
	if !isRange || start > from.Format("15:04") && from.Day() == to.Day() || end < to.Format("15:04") && from.Day() == to.Day() {
		t.Errorf("title = %q, want a range around %s", title, m.marked.Format("Mon 15:04"))
	}
	if legend, _ := graphText(m); !strings.Contains(legend, "Solar 5.0 kW") || !strings.Contains(legend, "Grid —") {
		t.Errorf("legend = %q, want 5.0 kW of solar and an unknown grid", legend)
	}
	if next, _ := m.nextSpan(); !next.marked.IsZero() {
		t.Error("the marker stays when the graph changes")
	}
}

func TestFiguresFitAnyGraph(t *testing.T) {
	for width := flowMinWidth; width < 160; width++ {
		m := rampingDashboard(width)
		for i := range m.history {
			m.history[i].watts = [nodeCount]float64{solar: 12400, battery: -10600, grid: -12800, home: 14600}
			m.history[i].percent = 100
		}
		m = clicked(m, 40)
		legend, _ := graphText(m)
		for _, want := range []string{"Solar 12.4 kW", "Home 14.6 kW", "10.6 kW", "12.8 kW", "100%"} {
			if !strings.Contains(legend, want) {
				t.Errorf("width %d: legend = %q, want %q in it", width, legend, want)
			}
		}
		keys := strings.Split(m.View(), "\n")[m.height-1]
		for _, want := range []string{"q quit", "←→ inspect", "esc clear"} {
			if !strings.Contains(keys, want) {
				t.Errorf("width %d: keys = %q, want %q in them", width, keys, want)
			}
		}
	}
}

func TestMarkerShowsTheWeather(t *testing.T) {
	m := rampingDashboard(flowMinWidth)
	if _, title := graphText(clicked(m, 40)); strings.Contains(title, "°C") {
		t.Errorf("title = %q, want no weather when it is not known", title)
	}
	for i := range m.history {
		m.history[i].weather = &forecast.Current{Weather: 95, TemperatureC: -12.4}
		if time.Since(m.history[i].at) < 5*time.Minute {
			m.history[i].weather = &forecast.Current{TemperatureC: 38.2}
		}
	}
	for x, want := range map[int]string{20: " · -12 °C, Thunderstorms ─", 60: " · 38 °C, Sunny ─"} {
		if _, title := graphText(clicked(m, x)); !strings.Contains(title, want) {
			t.Errorf("column %d: title = %q, want %q in it", x, title, want)
		}
	}
}

func TestMarkerShowsTheRecordedWeather(t *testing.T) {
	start, celsius, sunlight, dark, sunny := time.Now().Add(-9*time.Hour), 21.0, 600.0, 6.0, 0
	var samples []recording.Sample
	for i := range 100 { // the temperature is not known in the middle, and nothing was recorded for three hours after it
		s := recording.Sample{At: start.Add(time.Duration(i) * 5 * time.Minute), Readings: 1, HomeW: &celsius}
		if i < 36 || i >= 72 {
			s.TemperatureC, s.Weather, s.SunlightWm2 = &celsius, &sunny, &sunlight
		}
		if i >= 72 {
			s.SunlightWm2 = &dark
		}
		if i < 40 || i >= 72 {
			samples = append(samples, s)
		}
	}
	h := fromRecorded(samples, 24*time.Hour)
	p := newPlot(100, 10, h, 24*time.Hour)
	for after, want := range map[time.Duration]string{
		-2 * time.Hour:               "",
		time.Hour:                    "21 °C, Sunny",
		3*time.Hour + 12*time.Minute: "",
		4*time.Hour + 30*time.Minute: "",
		6*time.Hour + 30*time.Minute: "21 °C, Clear",
	} {
		if got := weatherText(p.weather(p.column(start.Add(after)), h)); got != want {
			t.Errorf("weather after %v = %q, want %q", after, got, want)
		}
	}
}

func TestHistoryKeepsTheWeather(t *testing.T) {
	m := forecasting(forecast.Day{}, forecast.Day{}, 0)
	if m = m.record(); m.history[len(m.history)-1].weather == nil {
		t.Error("the weather is not kept with a reading")
	}
	m.forecast.updatedAt = time.Now().Add(-currentKeep - time.Minute)
	if m = m.record(); m.history[len(m.history)-1].weather != nil {
		t.Error("old weather is kept as if it were current")
	}
}

// rampingDashboard has ten minutes in which solar went from nothing to 10 kW and the rest stayed the same.
func rampingDashboard(width int) model {
	m := model{width: width, height: 50, interval: 2 * time.Second}
	now := time.Now().Round(0)
	m.history = steady(now.Add(-10*time.Minute), 10*time.Minute,
		[nodeCount]float64{home: 2000, battery: -4000, grid: 1500})
	for i := range m.history {
		m.history[i].watts[solar] = 10000 - now.Sub(m.history[i].at).Minutes()*1000
		m.history[i].percent = 80
	}
	return m
}

func clicked(m model, x int) model {
	next, _ := m.Update(tea.MouseMsg{X: x, Y: graphRow(m), Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	return next.(model)
}

// graphRow is a row in the middle of the graph.
func graphRow(m model) int {
	return m.height - m.layout().graphHeight/2
}

func pressed(m model, key tea.KeyType) model {
	next, _ := m.Update(tea.KeyMsg{Type: key})
	return next.(model)
}

func graphText(m model) (legend, title string) {
	rows := strings.Split(m.View(), "\n")
	for y, row := range rows {
		if strings.Contains(row, "╭─ Last ") {
			for _, inside := range rows[y+1 : y+3] {
				if strings.Contains(inside, "●") {
					return inside, row
				}
			}
		}
	}
	return "", ""
}

// markerColumn finds the marker, which is the only thing on every row of the plot.
func markerColumn(t *testing.T, m model) int {
	t.Helper()
	counts := map[int]int{}
	for _, row := range strings.Split(m.View(), "\n") {
		for x, r := range []rune(row) {
			if r == '⡇' || r == '⢸' {
				counts[x]++
			}
		}
	}
	l := m.layout()
	for x, count := range counts {
		if count >= l.graphHeight-8 && x < l.width {
			return x
		}
	}
	t.Fatalf("there is no marker:\n%s", m.View())
	return -1
}
