package tui

import (
	"math"
	"time"
)

// sunTrendTime is how far back the trend mostly looks, so that a passing cloud or a kettle hardly moves it.
const sunTrendTime = 30 * time.Minute

// sunTrend is a running average of the solar power and the home's use.
type sunTrend struct {
	start, at   time.Time
	solar, home float64
}

func (t sunTrend) add(at time.Time, solar, home float64) sunTrend {
	if math.IsNaN(solar) || math.IsNaN(home) {
		return t
	}
	if t.at.IsZero() || !at.After(t.at) {
		return sunTrend{at, at, solar, home}
	}
	passed := at.Sub(t.at).Seconds()
	// All readings count the same at first, or the one at startup would weigh too much.
	weight := max(1-math.Exp(-passed/sunTrendTime.Seconds()), passed/at.Sub(t.start).Seconds())
	return sunTrend{t.start, at, t.solar + (solar-t.solar)*weight, t.home + (home-t.home)*weight}
}

// solarReturns is when solar should next run the home, so the battery has to last until then. Without a forecast, or
// when the user chose a time, it is a fixed time of day.
func (m model) solarReturns(now time.Time) (at time.Time, isFromSun bool) {
	if !m.isMorningFixed {
		if at, isKnown := m.forecast.outlook.SolarReturns(now, m.typicalWatts()); isKnown {
			return at.In(now.Location()).Round(10 * time.Minute), true
		}
	}
	return nextTimeOfDay(now, m.morning), false
}

// sunText says what the sun is doing while there is no solar to spare, when the forecast has told when it rises.
func (m model) sunText(now time.Time) (string, bool) {
	day, _ := m.forecast.outlook.On(now)
	if !day.HasSun() {
		return "", false
	}
	if now.After(day.Sunset) {
		day, _ = m.forecast.outlook.On(now.AddDate(0, 0, 1))
	}
	if now.Before(day.Sunrise) {
		return "sunrise " + day.Sunrise.In(now.Location()).Format("15:04"), true
	}
	if !day.HasSun() || m.metrics.PVPowerW < idleWatts {
		return "", false
	}
	if day.IsRising(now) {
		at, isKnown := m.forecast.outlook.SolarReturns(now, m.typicalWatts())
		return "ramping up", isKnown && m.isToday(at, now)
	}
	return "ramping down", !m.isSolarAhead(now)
}

// isToday reports whether a moment is on the same day as now at the forecast's location, where the sun is.
func (m model) isToday(at, now time.Time) bool {
	if zone := m.forecast.outlook.Zone; zone != nil {
		at = at.In(zone)
	}
	return isSameDay(at, now)
}

// isSameDay compares days in the time zone of the first.
func isSameDay(a, b time.Time) bool {
	return a.Format(time.DateOnly) == b.In(a.Location()).Format(time.DateOnly)
}

// isSolarAhead reports whether solar can still run the home later today. In the afternoon it goes by what the panels
// really make, and by whether the forecast has it clearing up.
func (m model) isSolarAhead(now time.Time) bool {
	day, _ := m.forecast.outlook.On(now)
	noon := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location())
	if day.HasSun() {
		noon = day.Noon()
	}
	use := max(m.trend.home, idleWatts)
	switch {
	case m.trend.solar >= use && (!day.HasSun() || now.Before(day.Sunset)):
		return true
	case now.Before(noon):
		return len(day.Curve) == 0 || day.BestAfter(now) >= m.typicalWatts()
	case day.HasSun() && now.After(day.Sunset):
		return false
	}
	expected := day.PowerAt(now)
	return expected > 0 && day.BestAfter(now)*min(m.trend.solar/expected, 1) >= use
}

// typicalWatts is what the home uses on average through a day, or zero when that is not known yet.
func (m model) typicalWatts() float64 {
	return m.forecast.outlook.TypicalUseKWh * 1000 / 24
}
