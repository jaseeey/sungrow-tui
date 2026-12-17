package forecast

import (
	"math"
	"testing"
	"time"
)

func TestSolarReturns(t *testing.T) {
	first := time.Date(2026, 3, 10, 0, 0, 0, 0, zone)
	second := first.AddDate(0, 0, 1)
	hour := func(day time.Time, h float64) time.Time { return day.Add(time.Duration(h * float64(time.Hour))) }
	dip := sunny(first, 6000)
	dip.Curve[13].Value = 1000
	learning := []Day{{Sunrise: hour(first, 6), Sunset: hour(first, 18)}, {Sunrise: hour(second, 6), Sunset: hour(second, 18)}}
	for name, c := range map[string]struct {
		days  []Day
		after time.Time
		watts float64
		want  time.Time
	}{
		"before dawn":            {[]Day{sunny(first, 6000), sunny(second, 6000)}, hour(first, 2), 1500, hour(first, 7.5)},
		"once it has taken over": {[]Day{sunny(first, 6000), sunny(second, 3000)}, hour(first, 10), 1500, hour(second, 9)},
		"evening":                {[]Day{sunny(first, 6000), sunny(second, 6000)}, hour(first, 20), 3000, hour(second, 9)},
		"too dark":               {[]Day{sunny(first, 6000), sunny(second, 1000)}, hour(first, 20), 1500, hour(second, 12)},
		"after a dip":            {[]Day{dip, sunny(second, 6000)}, hour(first, 10), 1500, hour(second, 7.5)},
		"use is not known":       {[]Day{sunny(first, 6000), sunny(second, 6000)}, hour(first, 20), 0, hour(second, 7)},
		"still learning":         {learning, hour(first, 20), 1500, hour(second, 7)},
		"no sun":                 {[]Day{{}, {}}, hour(first, 20), 1500, time.Time{}},
		"nothing left":           {[]Day{sunny(first, 6000)}, hour(first, 20), 1500, time.Time{}},
	} {
		got, isKnown := Outlook{Days: c.days}.SolarReturns(c.after, c.watts)
		if isKnown == c.want.IsZero() || isKnown && got.Sub(c.want).Abs() > time.Second {
			t.Errorf("%s: %v (known %v), want %v", name, got, isKnown, c.want)
		}
	}
}

func TestPowerThroughTheDay(t *testing.T) {
	midnight := time.Date(2026, 3, 10, 0, 0, 0, 0, zone)
	d := sunny(midnight, 6000)
	if got := d.PowerAt(midnight.Add(15*time.Hour + 30*time.Minute)); math.Abs(got-2500) > 1e-6 {
		t.Errorf("PowerAt(15:30) = %v W, want 2500", got)
	}
	morning, evening := d.BestAfter(midnight.Add(8*time.Hour)), d.BestAfter(midnight.Add(15*time.Hour))
	if morning != 6000 || math.Abs(evening-3000) > 1e-6 {
		t.Errorf("best after 08:00 = %v W and after 15:00 = %v W, want 6000 and 3000", morning, evening)
	}
	if !d.Noon().Equal(midnight.Add(12 * time.Hour)) {
		t.Errorf("Noon() = %v, want 12:00", d.Noon())
	}
	if (Day{}).HasSun() {
		t.Error("HasSun of an empty day = true, want false")
	}
}

func TestTemperatureIsOnlyKnownWithinTheForecast(t *testing.T) {
	midnight := time.Date(2026, 3, 10, 0, 0, 0, 0, zone)
	var d Day
	for h := range 24 {
		d.Temperature = append(d.Temperature, Point{midnight.Add(time.Duration(h) * time.Hour), 20})
	}
	if got, isKnown := d.TemperatureAt(midnight.Add(90 * time.Minute)); !isKnown || got != 20 {
		t.Errorf("TemperatureAt(01:30) = %v, %v, want 20, true", got, isKnown)
	}
	if got, isKnown := d.TemperatureAt(midnight.Add(23*time.Hour + 30*time.Minute)); isKnown {
		t.Errorf("TemperatureAt(23:30) = %v, %v, want it unknown after the last hour", got, isKnown)
	}
}

// sunny rises evenly from nothing at 06:00 to the given power at 12:00 and back to nothing at 18:00.
func sunny(midnight time.Time, watts float64) Day {
	d := Day{Date: midnight.Format(dateFormat), Sunrise: midnight.Add(6 * time.Hour), Sunset: midnight.Add(18 * time.Hour)}
	for h := 0; h <= 24; h++ {
		d.Curve = append(d.Curve, Point{midnight.Add(time.Duration(h) * time.Hour), max(0, watts*(1-math.Abs(float64(h-12))/6))})
	}
	return d
}

func TestOutlookHasACurve(t *testing.T) {
	midnight := time.Date(2026, 3, 10, 0, 0, 0, 0, zone)
	noon := midnight.Add(12 * time.Hour)
	s := service(t)
	if o := s.outlook(flatSky(midnight, 500), noon); o.Days[0].Curve != nil {
		t.Errorf("curve = %v before anything is learned", o.Days[0].Curve)
	}
	s.note(Reading{noon, 30, nil}, zone) // 10 kWh for each kWh/m²
	day := s.outlook(flatSky(midnight, 500), noon).Days[0]
	if got := day.PowerAt(noon); math.Abs(got-5000) > 1e-6 || len(day.Curve) == 0 {
		t.Errorf("noon = %v W of %v, want 5000", got, day.Curve)
	}
}
