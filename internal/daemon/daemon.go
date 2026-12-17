// Package daemon reads the inverter around the clock, records it with the weather, learns from that, and gives
// dashboards what it knows. It never changes anything on the inverter.
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jaseeey/sungrow-tui/internal/config"
	"github.com/jaseeey/sungrow-tui/internal/forecast"
	"github.com/jaseeey/sungrow-tui/internal/recording"
	"github.com/jaseeey/sungrow-tui/internal/sungrow"
)

const (
	forecastEvery    = 15 * time.Minute
	forecastRetry    = time.Minute
	batteryEvery     = time.Hour
	batteryRetry     = time.Minute
	weatherKeep      = 2 * time.Hour // how long a forecast describes the weather at the time
	keptPredictions  = 60            // days
	stopWithin       = 3 * time.Second
	predictionsFile  = "predictions.json"
	forecastFileName = "forecast.json"
)

var errStarting = errors.New("the daemon has only just started")

// Inverter is what the daemon reads, which is a sungrow.Reader.
type Inverter interface {
	ReadMetrics() (sungrow.Metrics, error)
	ReadBattery() (sungrow.Battery, error)
}

type forecaster interface {
	Refresh(reading *forecast.Reading) (forecast.Outlook, error)
}

// Daemon keeps the latest readings and forecast for the dashboards.
type Daemon struct {
	inverter Inverter
	service  forecaster // nil without a location
	store    *recording.Store
	interval time.Duration
	dir      string
	log      *slog.Logger

	predictions map[string]prediction // of each day, made the evening before

	mu         sync.Mutex
	metrics    sungrow.Metrics
	metricsErr error
	metricsAt  time.Time
	battery    sungrow.Battery
	batteryErr error
	outlook    forecast.Outlook
	outlookErr error
	outlookAt  time.Time
}

// New returns a daemon that records in a folder. There is no forecast when the location is empty.
func New(
	inverter Inverter, location string, panels config.Panels, dir string, interval time.Duration, log *slog.Logger,
) (*Daemon, error) {
	store, err := recording.Open(dir)
	if err != nil {
		return nil, err
	}
	d := &Daemon{
		inverter:    inverter,
		store:       store,
		interval:    interval,
		dir:         dir,
		log:         log,
		predictions: map[string]prediction{},
		metricsErr:  errStarting,
		batteryErr:  errStarting,
		outlookErr:  errStarting,
	}
	if location == "" {
		d.outlookErr = forecast.ErrOff
	} else {
		d.service = forecast.New(location, filepath.Join(dir, forecastFileName), panels...)
	}
	if b, err := os.ReadFile(filepath.Join(dir, predictionsFile)); err == nil {
		_ = json.Unmarshal(b, &d.predictions) // they are made again when they cannot be read
	}
	if d.predictions == nil {
		d.predictions = map[string]prediction{}
	}
	return d, nil
}

// Run reads until the context ends, and then saves what is left.
func (d *Daemon) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	hasTried, done := make(chan struct{}), make(chan struct{})
	wg.Add(2)
	go func() {
		defer wg.Done()
		d.watchInverter(ctx, hasTried)
	}()
	go func() {
		defer wg.Done()
		<-hasTried // so that the first forecast learns from a reading
		d.watchWeather(ctx)
	}()
	go func() {
		wg.Wait()
		close(done)
	}()
	<-ctx.Done()
	select {
	case <-done:
	case <-time.After(stopWithin): // an inverter that does not answer can hold up a reading for much longer
	}
	return d.store.Close()
}

func (d *Daemon) watchInverter(ctx context.Context, hasTried chan<- struct{}) {
	var batteryDue time.Time
	var once sync.Once
	ticker := time.NewTicker(d.interval)
	defer ticker.Stop()
	for {
		isRead := d.readInverter()
		once.Do(func() { close(hasTried) })
		if now := time.Now().Round(0); isRead && now.After(batteryDue) {
			batteryDue = now.Add(d.readBattery())
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (d *Daemon) readInverter() bool {
	metrics, err := d.inverter.ReadMetrics()
	d.mu.Lock()
	if err != nil && (d.metricsErr == nil || d.metricsErr == errStarting) {
		d.log.Warn("cannot read the inverter", "err", err)
	} else if err == nil && d.metricsErr != nil {
		d.log.Info("reading the inverter")
	}
	d.metricsErr = err
	if err == nil {
		d.metrics, d.metricsAt = metrics, time.Now().Round(0)
	}
	sample := d.sample()
	d.mu.Unlock()
	if err != nil {
		return false
	}
	if err := d.store.Add(sample); err != nil {
		d.log.Error("cannot save the recording", "err", err)
	}
	return true
}

// sample is the latest reading with the weather at the time.
func (d *Daemon) sample() recording.Sample {
	m := d.metrics
	known := func(field string, value float64) *float64 {
		if !m.Valid[field] {
			return nil
		}
		return &value
	}
	s := recording.Sample{
		At:           d.metricsAt,
		SolarW:       known("pv_power_w", m.PVPowerW),
		HomeW:        known("home_load_w", m.HomeLoadW),
		BatteryW:     known("battery_power_w", m.BatteryPowerW),
		GridW:        known("grid_power_w", m.GridPowerW),
		LevelPercent: known("battery_soc_percent", m.BatterySOCPercent),
		SolarKWh:     known("pv_today_kwh", m.PVTodayKWh),
	}
	if d.metricsAt.Sub(d.outlookAt) > weatherKeep {
		return s
	}
	if day, isKnown := d.outlook.On(d.metricsAt); isKnown {
		sunlight := day.SunlightAt(d.metricsAt)
		s.SunlightWm2 = &sunlight
	}
	if now := d.outlook.Now; now != nil {
		code, temperature := int(now.Weather), now.TemperatureC
		s.Weather, s.TemperatureC = &code, &temperature
	}
	return s
}

// readBattery returns how long to wait until the next time.
func (d *Daemon) readBattery() time.Duration {
	battery, err := d.inverter.ReadBattery()
	d.mu.Lock()
	defer d.mu.Unlock()
	if err != nil {
		if d.battery == (sungrow.Battery{}) {
			d.batteryErr = err
		}
		return batteryRetry
	}
	d.battery, d.batteryErr = battery, nil
	return batteryEvery
}

func (d *Daemon) watchWeather(ctx context.Context) {
	if d.service == nil {
		return
	}
	for ctx.Err() == nil {
		wait := forecastEvery
		if err := d.refreshForecast(); err != nil {
			d.log.Warn("cannot update the forecast", "err", err)
			wait = forecastRetry
			if errors.Is(err, forecast.ErrLocation) {
				return // it stays unknown until the settings change
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (d *Daemon) refreshForecast() error {
	reading := d.reading()
	raw, err := d.service.Refresh(reading)
	if len(raw.Days) == 0 {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.outlookAt.IsZero() { // or the last forecast still serves for a while
			d.outlookErr = err
		}
		return err
	}
	now := time.Now()
	habits := learn(d.store.Averages(now.AddDate(0, 0, -learnDays)), raw.Zone, homeZone(raw.Zone, now))
	before := maps.Clone(d.predictions)
	outlook := improve(raw, habits, d.predictions, d.madeToday(now, raw.Zone), now)
	if !maps.Equal(before, d.predictions) {
		err = errors.Join(err, d.savePredictions(now))
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.outlook, d.outlookErr, d.outlookAt = outlook, nil, now.Round(0)
	return err
}

// homeZone is this computer's time zone when it has the same time as the forecast, which does not know about daylight
// saving.
func homeZone(zone *time.Location, now time.Time) *time.Location {
	_, there := now.In(zone).Zone()
	if _, here := now.Local().Zone(); here == there {
		return time.Local
	}
	return zone
}

func (d *Daemon) reading() *forecast.Reading {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.metricsErr != nil || !d.metrics.Valid["pv_today_kwh"] {
		return nil
	}
	reading := &forecast.Reading{At: d.metricsAt, SolarKWh: d.metrics.PVTodayKWh}
	if use := d.metrics.HomeTodayKWh; d.metrics.Valid["home_today_kwh"] {
		reading.HomeKWh = &use
	}
	return reading
}

// madeToday is the last count of the day so far, or nothing around midnight, when the inverter may not have reset it
// yet.
func (d *Daemon) madeToday(now time.Time, zone *time.Location) forecast.Reading {
	d.mu.Lock()
	defer d.mu.Unlock()
	today, at := now.In(zone), d.metricsAt.In(zone)
	midnight := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, zone)
	if !d.metrics.Valid["pv_today_kwh"] || at.Sub(midnight) < forecast.MidnightSlop {
		return forecast.Reading{At: midnight}
	}
	return forecast.Reading{At: at, SolarKWh: d.metrics.PVTodayKWh}
}

func (d *Daemon) savePredictions(now time.Time) error {
	oldest := now.AddDate(0, 0, -keptPredictions).Format(dateFormat)
	maps.DeleteFunc(d.predictions, func(date string, _ prediction) bool { return date < oldest })
	b, err := json.Marshal(d.predictions)
	if err != nil {
		return err
	}
	path := filepath.Join(d.dir, predictionsFile)
	if err := os.WriteFile(path+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}
