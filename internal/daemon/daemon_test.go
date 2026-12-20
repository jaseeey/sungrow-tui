package daemon

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jaseeey/sungrow-tui/internal/build"
	"github.com/jaseeey/sungrow-tui/internal/forecast"
	"github.com/jaseeey/sungrow-tui/internal/sungrow"
)

const password = "correct-horse-battery"

type fakeInverter struct {
	mu  sync.Mutex
	err error
}

func (f *fakeInverter) ReadMetrics() (sungrow.Metrics, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return sungrow.Metrics{PVPowerW: 5000, HomeLoadW: 1200, GridPowerW: -3800, PVTodayKWh: 20, Notes: []string{"a note"},
		Valid: map[string]bool{"pv_power_w": true, "home_load_w": true, "grid_power_w": true, "pv_today_kwh": true}}, f.err
}

func (f *fakeInverter) ReadBattery() (sungrow.Battery, error) {
	return sungrow.Battery{CapacityKWh: 30, FloorPercent: 5}, nil
}

type fakeWeather struct{ err error }

func (f fakeWeather) Refresh(*forecast.Reading) (forecast.Outlook, error) {
	if f.err != nil {
		return forecast.Outlook{}, f.err
	}
	now := time.Now().UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	o := forecast.Outlook{Place: "Springfield", Zone: time.UTC, Now: &forecast.Current{Weather: 2, TemperatureC: 19}}
	for d := range 2 {
		day := forecast.Day{Date: midnight.AddDate(0, 0, d).Format(dateFormat)}
		for h := range 25 {
			at := midnight.AddDate(0, 0, d).Add(time.Duration(h) * time.Hour)
			day.Sunlight = append(day.Sunlight, forecast.Point{At: at, Value: 400})
		}
		o.Days = append(o.Days, day)
	}
	return o, nil
}

func TestDashboardsGetWhatTheDaemonReads(t *testing.T) {
	d, client := start(t, &fakeInverter{}, fakeWeather{})
	if _, err := client.ReadMetrics(); err == nil || !strings.Contains(err.Error(), "just started") {
		t.Errorf("before the first reading: %v, want an error that it has just started", err)
	}
	run(t, d)
	eventually(t, "a reading", func() bool { _, err := client.ReadMetrics(); return err == nil })
	m, _ := client.ReadMetrics()
	if m.PVPowerW != 5000 || !m.Valid["pv_power_w"] || m.Valid["battery_power_w"] || len(m.Notes) != 1 {
		t.Errorf("metrics = %+v, want 5000 W of solar, no battery power and 1 note", m)
	}
	if version, isKnown := client.DaemonVersion(); version != build.Version() || !isKnown {
		t.Errorf("the daemon's version = %q, %v, want %q", version, isKnown, build.Version())
	}
	eventually(t, "the battery", func() bool { b, err := client.ReadBattery(); return err == nil && b.CapacityKWh == 30 })
	eventually(t, "a forecast", func() bool {
		o, err := client.Refresh(nil)
		return err == nil && o.Place == "Springfield" && len(o.Days) == 2
	})
	eventually(t, "a recording with the weather", func() bool {
		samples, err := client.History(10 * time.Minute)
		if err != nil || len(samples) < 2 {
			return false
		}
		last := samples[len(samples)-1]
		if *last.SolarW != 5000 || last.BatteryW != nil || last.SunlightWm2 == nil {
			return false
		}
		return *last.SunlightWm2 == 400 && *last.Weather == 2 && *last.TemperatureC == 19
	})
}

func TestDashboardsHearAboutProblems(t *testing.T) {
	inverter := &fakeInverter{}
	d, client := start(t, inverter, nil)
	run(t, d)
	eventually(t, "a reading", func() bool { _, err := client.ReadMetrics(); return err == nil })
	inverter.mu.Lock()
	inverter.err = errors.New("no route to host")
	inverter.mu.Unlock()
	eventually(t, "the inverter's error", func() bool {
		_, err := client.ReadMetrics()
		return err != nil && strings.Contains(err.Error(), "no route to host")
	})
	if _, err := client.Refresh(nil); !errors.Is(err, forecast.ErrOff) {
		t.Errorf("without a location: %v, want %v", err, forecast.ErrOff)
	}
}

// eventually waits for something that the daemon does in the background.
func eventually(t *testing.T, what string, isDone func() bool) {
	t.Helper()
	for range 400 {
		if isDone() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("never: %s", what)
}

func TestOldReadingsAreNotPassedOn(t *testing.T) {
	d, client := start(t, &fakeInverter{}, nil)
	d.readInverter()
	d.metricsAt = time.Now().Add(-time.Minute)
	if _, err := client.ReadMetrics(); err == nil || !strings.Contains(err.Error(), "stopped answering") {
		t.Errorf("error = %v, want one that the inverter has stopped answering", err)
	}
}

func TestPasswordIsNeededForEverything(t *testing.T) {
	_, client := start(t, &fakeInverter{}, nil)
	if err := client.Check(); err != nil {
		t.Errorf("with the password: %v", err)
	}
	for _, wrong := range []string{"", "wrong", password + "x"} {
		client.password = wrong
		_, metricsErr := client.ReadMetrics()
		_, historyErr := client.History(time.Hour)
		for _, err := range []error{client.Check(), metricsErr, historyErr, client.get("nothing", nil, nil)} {
			if !errors.Is(err, ErrPassword) {
				t.Errorf("%q: %v, want %v", wrong, err, ErrPassword)
			}
		}
	}
}

func TestHistoryNeedsASensibleSpan(t *testing.T) {
	_, client := start(t, &fakeInverter{}, nil)
	for _, span := range []time.Duration{0, -time.Hour, 30 * 24 * time.Hour} {
		if _, err := client.History(span); err == nil {
			t.Errorf("%v was accepted", span)
		}
	}
}

func TestClientExplainsAMissingDaemon(t *testing.T) {
	err := NewClient("127.0.0.1:1", password, time.Second).Check()
	if err == nil || !strings.Contains(err.Error(), "cannot reach the daemon at 127.0.0.1:1") {
		t.Errorf("error = %v, want one that the daemon cannot be reached", err)
	}
	if err := NewClient("not an address", password, time.Second).Check(); err == nil {
		t.Error("Check of a bad address = nil, want an error")
	}
}

func TestPredictionsSurviveARestart(t *testing.T) {
	dir, log := t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil))
	d, err := New(&fakeInverter{}, "", nil, dir, time.Second, log)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	today := now.Format(dateFormat)
	d.predictions[today], d.predictions["2020-01-01"] = expecting(42, forecast.Wet), expecting(1, forecast.Clear)
	if err := d.savePredictions(now); err != nil {
		t.Fatal(err)
	}
	d, err = New(&fakeInverter{}, "", nil, dir, time.Second, log)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.predictions) != 1 || d.predictions[today] != expecting(42, forecast.Wet) {
		t.Errorf("predictions = %v, want only the one of today", d.predictions)
	}
}

func TestAFailedForecastKeepsTheLast(t *testing.T) {
	d, client := start(t, &fakeInverter{}, fakeWeather{})
	if err := d.refreshForecast(); err != nil {
		t.Fatal(err)
	}
	d.service = fakeWeather{errors.New("offline")}
	if err := d.refreshForecast(); err == nil {
		t.Error("refreshForecast = nil, want an error")
	}
	if o, err := client.Refresh(nil); err != nil || len(o.Days) != 2 {
		t.Errorf("after a failure: %+v, %v, want the 2 days from before", o, err)
	}
	d.outlookAt = time.Now().Add(-weatherKeep - time.Minute)
	if _, err := client.Refresh(nil); err == nil {
		t.Error("an old forecast is still given out")
	}
}

func TestMadeTodayIgnoresYesterday(t *testing.T) {
	d, _ := start(t, &fakeInverter{}, nil)
	d.metrics, _ = d.inverter.ReadMetrics()
	noon := time.Date(2026, 3, 9, 12, 0, 0, 0, zone)
	for _, c := range []struct {
		at   time.Time
		want float64
	}{{noon, 20}, {noon.AddDate(0, 0, -1), 0}, {noon.Add(-11*time.Hour - 30*time.Minute), 0}} {
		d.metricsAt = c.at
		if got := d.madeToday(noon.Add(time.Hour), zone); got.SolarKWh != c.want {
			t.Errorf("read at %v: %+v, want %v kWh", c.at, got, c.want)
		}
	}
}

type hangingInverter struct {
	fakeInverter
	release chan struct{}
}

func (h *hangingInverter) ReadMetrics() (sungrow.Metrics, error) {
	<-h.release
	return sungrow.Metrics{}, errors.New("timeout")
}

func TestStoppingDoesNotWaitForTheInverter(t *testing.T) {
	inverter := &hangingInverter{release: make(chan struct{})}
	defer close(inverter.release)
	d, _ := start(t, inverter, nil)
	ctx, stop := context.WithCancel(context.Background())
	stop()
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(2 * stopWithin):
		t.Error("still running")
	}
}

func TestTheFirstForecastHasAReading(t *testing.T) {
	first := make(chan *forecast.Reading, 100)
	d, _ := start(t, &fakeInverter{}, noting{first})
	run(t, d)
	if reading := <-first; reading == nil || reading.SolarKWh != 20 {
		t.Errorf("reading = %+v, want 20 kWh of solar", reading)
	}
}

func run(t *testing.T, d *Daemon) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- d.Run(ctx) }()
	t.Cleanup(func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

type noting struct{ readings chan *forecast.Reading }

func (n noting) Refresh(reading *forecast.Reading) (forecast.Outlook, error) {
	n.readings <- reading
	return fakeWeather{}.Refresh(reading)
}

func TestReadingsKeepTheirTime(t *testing.T) {
	d, client := start(t, &fakeInverter{}, nil)
	d.readInverter()
	d.metrics.Timestamp = time.Now().Add(-20 * time.Second)
	if m, err := client.ReadMetrics(); err != nil || time.Since(m.Timestamp).Round(time.Second) != 20*time.Second {
		t.Errorf("read at %v: %v, want 20 seconds ago", m.Timestamp, err)
	}
}

func start(t *testing.T, inverter Inverter, weather forecaster) (*Daemon, *Client) {
	t.Helper()
	d, err := New(inverter, "", nil, t.TempDir(), 5*time.Millisecond, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if weather != nil {
		d.service, d.outlookErr = weather, errStarting
	}
	server := httptest.NewServer(d.Handler(password))
	t.Cleanup(server.Close)
	return d, NewClient(strings.TrimPrefix(server.URL, "http://"), password, time.Second)
}

func TestClientLearnsTheVersionOfTheDaemon(t *testing.T) {
	answer := `{"version": "v0.2.0", "valid": {}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, answer) }))
	defer server.Close()
	client := NewClient(strings.TrimPrefix(server.URL, "http://"), password, time.Second)
	if version, isKnown := client.DaemonVersion(); isKnown {
		t.Errorf("version = %q before the first answer, want none", version)
	}
	for _, want := range []string{"v0.2.0", ""} { // a daemon from before v0.2.0 does not say
		if _, err := client.ReadMetrics(); err != nil {
			t.Fatal(err)
		}
		if version, isKnown := client.DaemonVersion(); version != want || !isKnown {
			t.Errorf("version = %q, %v, want %q", version, isKnown, want)
		}
		answer = `{"valid": {}}`
	}
}
