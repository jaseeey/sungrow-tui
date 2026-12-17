package recording

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAveragesAreKept(t *testing.T) {
	dir := t.TempDir()
	slot := time.Now().Add(-2 * time.Hour).Truncate(SlotLength)
	s := open(t, dir)
	code := 3
	add(t, s,
		Sample{At: slot, SolarW: value(1000), SolarKWh: value(5)},
		Sample{At: slot.Add(2 * time.Minute), SolarW: value(3000), SolarKWh: value(6), HomeW: value(700), Weather: &code},
	)
	if got := s.Averages(slot.Add(-time.Hour)); len(got) != 0 {
		t.Errorf("averaged too early: %+v, want none", got)
	}
	add(t, s, Sample{At: slot.Add(SlotLength), SolarW: value(9000)})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	got := open(t, dir).Averages(slot.Add(-time.Hour))
	if len(got) != 2 {
		t.Fatalf("Averages = %+v, want 2 of them", got)
	}
	first := got[0]
	if *first.SolarW != 2000 || *first.SolarKWh != 6 || *first.HomeW != 700 || first.BatteryW != nil {
		t.Errorf("average = %+v, want 2000 W of solar, 6 kWh, 700 W of use and no battery", first)
	}
	if *first.Weather != 3 || first.Readings != 2 || !first.At.Equal(slot.Add(time.Minute)) {
		t.Errorf("average = %+v, want weather 3 and 2 readings at %v", first, slot.Add(time.Minute))
	}
}

func TestDamagedLinesAreSkipped(t *testing.T) {
	dir := t.TempDir()
	at := time.Now().Add(-time.Hour).Truncate(SlotLength)
	s := open(t, dir)
	add(t, s, Sample{At: at, SolarW: value(1)})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(s.file(at), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(`{"at":"2026-`); err != nil { // cut off, without the end of the line
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	s = open(t, dir)
	add(t, s, Sample{At: at.Add(SlotLength), SolarW: value(2)})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if got := open(t, dir).Averages(at.Add(-time.Hour)); len(got) != 2 {
		b, _ := os.ReadFile(s.file(at))
		t.Errorf("Averages = %+v, want 2 of them from:\n%s", got, b)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) == 0 || !strings.Contains(files[0], "history-") {
		t.Errorf("files = %v, want one named history-", files)
	}
}

func TestSinceGivesDetailOnlyForShortSpans(t *testing.T) {
	s := open(t, t.TempDir())
	now := time.Now()
	for at := now.Add(-3 * time.Hour); at.Before(now); at = at.Add(30 * time.Second) {
		add(t, s, Sample{At: at, SolarW: value(1)})
	}
	if got := len(s.Since(now.Add(-10 * time.Minute))); got < 19 || got > 21 {
		t.Errorf("10 minutes have %d samples, want about 20", got)
	}
	if got := len(s.Since(now.Add(-24 * time.Hour))); got < 36 || got > 38 {
		t.Errorf("a day has %d samples, want about 37", got)
	}
	samples := s.Since(now.Add(-24 * time.Hour))
	for i := 1; i < len(samples); i++ {
		if !samples[i].At.After(samples[i-1].At) {
			t.Fatalf("out of order at %d: %v then %v", i, samples[i-1].At, samples[i].At)
		}
	}
	if len(s.detail) > 121 {
		t.Errorf("%d detailed samples are kept, want at most 121", len(s.detail))
	}
}

func TestClockSetBack(t *testing.T) {
	s := open(t, t.TempDir())
	now := time.Now()
	add(t, s,
		Sample{At: now, SolarW: value(1)},
		Sample{At: now.Add(-30 * time.Minute), SolarW: value(2)},
		Sample{At: now.Add(-29 * time.Minute), SolarW: value(3)},
	)
	if got := s.Since(now.Add(-40 * time.Minute)); len(got) != 2 || *got[0].SolarW != 2 {
		t.Errorf("Since = %+v, want only the 2 from after the clock was set back", got)
	}
}

func add(t *testing.T, s *Store, samples ...Sample) {
	t.Helper()
	for _, sample := range samples {
		if err := s.Add(sample); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAveragesAreSavedOnceTheDiskWorksAgain(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	at := time.Now().Add(-time.Hour).Truncate(SlotLength)
	s.dir = filepath.Join(dir, "gone")
	_ = s.Add(Sample{At: at, SolarW: value(1)})
	if err := s.Add(Sample{At: at.Add(SlotLength), SolarW: value(2)}); err == nil {
		t.Error("Add = nil, want an error as the folder is gone")
	}
	s.dir = dir
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if got := open(t, dir).Averages(at.Add(-time.Hour)); len(got) != 2 {
		t.Errorf("Averages = %+v, want 2 of them", got)
	}
}

func value(v float64) *float64 { return &v }

func TestOpenSkipsDamageAndLoadsLaterFiles(t *testing.T) {
	dir := t.TempDir()
	later := time.Now().AddDate(0, 5, 0).UTC() // the clock is behind
	content := append(make([]byte, 70_000), []byte("\n{\"at\":\""+later.Format(time.RFC3339)+"\",\"solar_w\":1}\n")...)
	_ = os.WriteFile(filepath.Join(dir, later.Format("history-2006-01.jsonl")), content, 0o600)
	if got := open(t, dir).Averages(time.Now()); len(got) != 1 {
		t.Errorf("Averages = %+v, want the later one", got)
	}
}

func open(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
