// Package recording keeps what the inverter and the weather did. The last hour is kept in detail in memory, and
// averages over five minutes are kept for good in one file for each month.
package recording

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// SlotLength is the time that each average covers.
const SlotLength = 5 * time.Minute

const (
	detailLength = time.Hour
	loadedDays   = 60 // of averages in memory, more than anything looks back
)

// Sample is one reading, or the average of several. Values that were not known are nil.
type Sample struct {
	At           time.Time `json:"at"`
	Readings     int       `json:"n,omitempty"`
	SolarW       *float64  `json:"solar_w,omitempty"`
	HomeW        *float64  `json:"home_w,omitempty"`
	BatteryW     *float64  `json:"battery_w,omitempty"` // positive when discharging
	GridW        *float64  `json:"grid_w,omitempty"`    // positive when importing
	LevelPercent *float64  `json:"level_percent,omitempty"`
	SolarKWh     *float64  `json:"solar_kwh,omitempty"`    // counted since midnight
	SunlightWm2  *float64  `json:"sunlight_wm2,omitempty"` // as forecast at the time
	TemperatureC *float64  `json:"temperature_c,omitempty"`
	Weather      *int      `json:"weather,omitempty"` // WMO code
}

// averaged lists the values that a slot averages. The others keep the last one.
func (s *Sample) averaged() []**float64 {
	return []**float64{&s.SolarW, &s.HomeW, &s.BatteryW, &s.GridW, &s.LevelPercent, &s.SunlightWm2, &s.TemperatureC}
}

// Store is safe for concurrent use.
type Store struct {
	dir string

	mu       sync.Mutex
	averages []Sample
	detail   []Sample
	slot     []Sample // readings that have not been averaged yet
	unsaved  []Sample // averages that could not be written yet
}

// Open loads what was recorded in a folder, creating it when needed.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{dir: dir}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	oldest := time.Now().AddDate(0, 0, -loadedDays)
	for _, file := range files {
		// Later files are loaded too, as the clock may not be right yet when the computer has just started.
		if !strings.HasPrefix(file.Name(), "history-") || file.Name() < filepath.Base(s.file(oldest)) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, file.Name()))
		if err != nil {
			return nil, err
		}
		for line := range bytes.Lines(b) {
			var sample Sample
			if json.Unmarshal(line, &sample) == nil && sample.At.After(oldest) { // a power cut can leave half a line
				s.averages = append(s.averages, sample)
			}
		}
	}
	slices.SortStableFunc(s.averages, func(a, b Sample) int { return a.At.Compare(b.At) })
	return s, nil
}

// Add records a reading. The error is about saving the averages, which are still kept in memory.
func (s *Store) Add(sample Sample) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	if len(s.slot) > 0 && !s.slot[0].At.Truncate(SlotLength).Equal(sample.At.Truncate(SlotLength)) {
		err = s.flush()
	}
	s.slot = append(s.slot, sample)
	for len(s.detail) > 0 && !s.detail[len(s.detail)-1].At.Before(sample.At) {
		s.detail = s.detail[:len(s.detail)-1] // the clock was set back
	}
	s.detail = append(s.detail, sample)
	for sample.At.Sub(s.detail[0].At) > detailLength {
		s.detail = s.detail[1:]
	}
	return err
}

// Close saves the readings that have not been averaged yet.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flush()
}

func (s *Store) flush() error {
	if len(s.slot) > 0 {
		sample := average(s.slot)
		s.slot = nil
		at, _ := slices.BinarySearchFunc(s.averages, sample, func(a, b Sample) int { return a.At.Compare(b.At) })
		s.averages = slices.Insert(s.averages, at, sample)
		oldest := time.Now().AddDate(0, 0, -loadedDays)
		for s.averages[0].At.Before(oldest) && len(s.averages) > 1 {
			s.averages = s.averages[1:]
		}
		s.unsaved = append(s.unsaved, sample)
	}
	for len(s.unsaved) > 0 {
		line, err := json.Marshal(s.unsaved[0])
		if err != nil {
			return err
		}
		if err := appendLine(s.file(s.unsaved[0].At), line); err != nil {
			return err
		}
		s.unsaved = s.unsaved[1:]
	}
	return nil
}

// appendLine adds a line to a file, starting a new one when the last was cut short.
func appendLine(path string, line []byte) error {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	end := make([]byte, 1)
	if info, err := file.Stat(); err == nil && info.Size() > 0 {
		if _, err := file.ReadAt(end, info.Size()-1); err == nil && end[0] != '\n' {
			line = append([]byte{'\n'}, line...)
		}
	}
	_, err = file.Write(append(line, '\n'))
	return errors.Join(err, file.Close())
}

func (s *Store) file(at time.Time) string {
	return filepath.Join(s.dir, at.UTC().Format("history-2006-01.jsonl"))
}

// Averages returns the averages since a moment, oldest first.
func (s *Store) Averages(since time.Time) []Sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	return after(s.averages, since)
}

// Since returns what is known since a moment, oldest first and in the most detail there is for a span that short.
func (s *Store) Since(since time.Time) []Sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	samples, recent := after(s.averages, since), s.slot
	if time.Since(since) <= detailLength+time.Minute {
		recent = s.detail
	} else if len(s.slot) > 0 {
		recent = []Sample{average(s.slot)}
	}
	if len(recent) > 0 {
		start := recent[0].At.Truncate(time.Second) // as averages are
		end, _ := slices.BinarySearchFunc(samples, start, func(a Sample, at time.Time) int { return a.At.Compare(at) })
		samples = samples[:end]
	}
	return append(samples, after(recent, since)...)
}

func after(samples []Sample, since time.Time) []Sample {
	start, _ := slices.BinarySearchFunc(samples, since, func(a Sample, at time.Time) int { return a.At.Compare(at) })
	return slices.Clone(samples[start:])
}

func average(samples []Sample) Sample {
	last := samples[len(samples)-1]
	out := Sample{Weather: last.Weather, Readings: len(samples)}
	var offset time.Duration
	totals, counts := make([]float64, len(out.averaged())), make([]float64, len(out.averaged()))
	for _, s := range samples {
		offset += s.At.Sub(samples[0].At)
		if s.SolarKWh != nil {
			out.SolarKWh = s.SolarKWh
		}
		for i, value := range s.averaged() {
			if *value != nil {
				totals[i] += **value
				counts[i]++
			}
		}
	}
	for i, value := range out.averaged() {
		if counts[i] > 0 {
			mean := totals[i] / counts[i]
			*value = &mean
		}
	}
	out.At = samples[0].At.Add(offset / time.Duration(len(samples))).UTC().Truncate(time.Second)
	return out
}
