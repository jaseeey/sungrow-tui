package tui

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/jaseeey/sungrow-tui/internal/forecast"
)

func TestSolarReturnsWithTheSun(t *testing.T) {
	for _, tc := range []struct {
		name     string
		now      time.Time
		tomorrow float64
		want     string
	}{
		{"sunny", at(20, 0), 9000, "18 07:00"},
		{"dull", at(20, 0), 3000, "18 09:00"},
		{"too dark", at(20, 0), 1000, "18 12:00"},
		{"before dawn", at(3, 0), 9000, "17 07:00"},
	} {
		m := sunlit(tc.now, 0, 9000, tc.tomorrow)
		if got, isFromSun := m.solarReturns(tc.now); got.Format("02 15:04") != tc.want || !isFromSun {
			t.Errorf("%s: %v (from the sun %v), want %s", tc.name, got, isFromSun, tc.want)
		}
	}
	m := sunlit(at(20, 0), 0, 9000, 3000)
	m.isMorningFixed = true
	if got, isFromSun := m.solarReturns(at(20, 0)); got.Format("15:04") != "07:00" || isFromSun {
		t.Errorf("a chosen time became %v", got)
	}
}

func TestSolarAhead(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		now                  time.Time
		solar, trend, todayW float64
		want                 bool
	}{
		{"morning", at(8, 0), 200, 200, 9000, true},
		{"passing cloud", at(14, 0), 300, 4000, 9000, true},
		{"dark afternoon", at(14, 0), 300, 300, 9000, false},
		{"late afternoon", at(17, 30), 700, 900, 9000, false},
		{"after sunset", at(19, 0), 0, 2000, 9000, false},
	} {
		m := sunlit(tc.now, tc.solar, tc.todayW, 9000)
		m.trend.solar = tc.trend
		if got := m.isSolarAhead(tc.now); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
	m := sunlit(at(13, 0), 1000, 9000, 9000)
	day := &m.forecast.outlook.Days[0]
	for i := range day.Curve { // dark until it clears up at 15:00
		if day.Curve[i].Value = 1000; i >= 15 && i < 18 {
			day.Curve[i].Value = 4000
		}
	}
	if !m.isSolarAhead(at(13, 0)) {
		t.Error("clearing up later does not count")
	}
}

func TestSolarAheadWithoutAForecast(t *testing.T) {
	m := using(flowMetrics(0, 1500, 0, 1500), at(14, 0))
	if m.trend = (sunTrend{at(14, 0), at(14, 0), 200, 1500}); m.isSolarAhead(at(14, 0)) || !m.isSolarAhead(at(10, 0)) {
		t.Error("without a forecast, midday should decide while solar is low")
	}
	if m.trend = (sunTrend{at(14, 0), at(14, 0), 3000, 1500}); !m.isSolarAhead(at(14, 0)) {
		t.Error("solar that runs the home does not count")
	}
}

func TestSunText(t *testing.T) {
	for _, tc := range []struct {
		name  string
		now   time.Time
		solar float64
		want  string
	}{
		{"before dawn", at(3, 0), 0, "sunrise 06:00"},
		{"rising", at(6, 30), 500, "ramping up"},
		{"cloud in the morning", at(10, 0), 500, "none spare"},
		{"enough", at(12, 0), 9000, "7.5 kW spare"},
		{"setting", at(17, 30), 500, "ramping down"},
		{"night", at(21, 0), 0, "sunrise 06:00"},
		{"off in daylight", at(12, 0), 0, "idle"},
	} {
		m := sunlit(tc.now, tc.solar, 9000, 9000)
		if got := m.adviceFor(solar, m.nodes()[solar]).text; got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestBatteryHasToLastUntilSolarReturns(t *testing.T) {
	// 21.18 kWh are left, which at 1.5 kW lasts 14 hours.
	for _, tc := range []struct {
		name      string
		now       time.Time
		tomorrow  float64
		text      string
		isWarning bool
	}{
		{"sunny tomorrow", at(18, 30), 9000, "lasts past 07:00", false},
		{"dark tomorrow", at(18, 30), 1000, "lasts until 08:40", true},
	} {
		m := sunlit(tc.now, 0, 9000, tc.tomorrow)
		if a, _ := m.batteryOutlook(); a.text != tc.text || a.isWarning != tc.isWarning {
			t.Errorf("%s: %+v, want %q, warning %v", tc.name, a, tc.text, tc.isWarning)
		}
	}
}

func TestSunTrendIgnoresShortChanges(t *testing.T) {
	start := at(13, 0)
	trend := sunTrend{}.add(start, 8000, 1500)
	if trend.solar != 8000 || trend.home != 1500 {
		t.Fatalf("starts at %+v, want solar 8000 and home 1500", trend)
	}
	if early := trend.add(start.Add(time.Minute), 2000, 1500).add(start.Add(2*time.Minute), 2000, 1500); early.solar > 5001 {
		t.Errorf("the first reading weighs too much: %v W", early.solar)
	}
	trend.start = start.Add(-time.Hour)
	for s := 2; s <= 300; s += 2 {
		trend = trend.add(start.Add(time.Duration(s)*time.Second), 500, 1500)
	}
	if trend.solar < 6000 {
		t.Errorf("five minutes of cloud gave %v W", trend.solar)
	}
	if trend = trend.add(start.Add(5*time.Hour), 0, 900); trend.solar > 10 {
		t.Errorf("five hours later it is still %v W", trend.solar)
	}
	if kept := trend.add(start.Add(6*time.Hour), math.NaN(), 900); kept != trend {
		t.Errorf("a missing reading gave %+v, want %+v", kept, trend)
	}
}

func TestReadingsFeedTheTrend(t *testing.T) {
	m := showing(flowMetrics(0, 0, 0, 0))
	m.trend = sunTrend{}
	next, _ := m.Update(metricsMsg{m: flowMetrics(5000, 1200, 3800, 0)})
	if trend := next.(model).trend; trend.solar != 5000 || trend.home != 1200 {
		t.Errorf("trend = %+v, want solar 5000 and home 1200", trend)
	}
}

func TestDetailsShowTheSun(t *testing.T) {
	m := sunlit(time.Now(), 0, 9000, 9000)
	m.forecast.service = &fakeForecaster{}
	m.isShowingDetails = true
	for _, want := range []string{"06:00 to 18:00", "Solar takes over", "07:00"} {
		if !strings.Contains(m.View(), want) {
			t.Errorf("missing %q:\n%s", want, m.View())
		}
	}
}

func TestDaysFollowTheLocation(t *testing.T) {
	// It is 17:20 at the location and 07:20 on a server that runs on UTC.
	east := time.FixedZone("", 10*3600)
	now := time.Date(2026, 12, 17, 17, 20, 0, 0, east)
	m := sunlit(now, 500, 9000, 9000)
	m.forecast.outlook.Zone = east
	for d := range m.forecast.outlook.Days {
		day := &m.forecast.outlook.Days[d]
		shift := func(at time.Time) time.Time {
			return time.Date(at.Year(), at.Month(), at.Day(), at.Hour(), at.Minute(), 0, 0, east)
		}
		day.Sunrise, day.Sunset = shift(day.Sunrise), shift(day.Sunset)
		for i := range day.Curve {
			day.Curve[i].At = shift(day.Curve[i].At)
		}
	}
	if text, _ := m.sunText(now.UTC()); text != "ramping down" {
		t.Errorf("evening there is %q, want \"ramping down\"", text)
	}
	if at, _ := m.solarReturns(now.UTC()); m.isToday(at, now.UTC()) {
		t.Errorf("%v counts as today", at)
	}
}

func TestSunBeforeTheHomeIsKnown(t *testing.T) {
	m := sunlit(at(20, 0), 0, 9000, 9000)
	m.forecast.outlook.TypicalUseKWh, m.trend.home = 0, 8000
	if got, _ := m.solarReturns(at(20, 0)); got.Format("02 15:04") != "18 07:00" {
		t.Errorf("a heavy load moved it to %v, want 07:00 on the 18th", got)
	}
}

func TestChosenMorningKeepsTheSunText(t *testing.T) {
	m := sunlit(at(6, 30), 500, 9000, 9000)
	m.isMorningFixed = true
	if text, _ := m.sunText(at(6, 30)); text != "ramping up" {
		t.Errorf("text = %q, want \"ramping up\"", text)
	}
}

func TestNoSolarAheadOnADarkMorning(t *testing.T) {
	m := sunlit(at(9, 0), 300, 1000, 9000)
	if m.isSolarAhead(at(9, 0)) {
		t.Error("a day that never runs the home counts as ahead")
	}
}

// sunlit is the dashboard at a moment with a forecast for that day and the next, and a home that uses 1.5 kW.
func sunlit(now time.Time, solarW, todayW, tomorrowW float64) model {
	m := using(flowMetrics(solarW, 1500, 0, 1500-solarW), now)
	m.isMorningFixed = false
	m.trend = sunTrend{now, now, solarW, 1500}
	m.forecast.outlook = forecast.Outlook{Zone: time.Local, TypicalUseKWh: 36, HasSolar: true,
		Days: []forecast.Day{daylight(now, todayW), daylight(now.AddDate(0, 0, 1), tomorrowW)}}
	return m
}

// daylight is a day with the sun up from 06:00 to 18:00, when solar rises evenly to the given power at 12:00.
func daylight(day time.Time, watts float64) forecast.Day {
	midnight := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.Local)
	d := forecast.Day{Date: midnight.Format(time.DateOnly), Sunrise: midnight.Add(6 * time.Hour), Sunset: midnight.Add(18 * time.Hour)}
	for h := 0; h <= 23; h++ {
		power := max(0, watts*(1-math.Abs(float64(h-12))/6))
		d.Curve = append(d.Curve, forecast.Point{At: midnight.Add(time.Duration(h) * time.Hour), Value: power})
	}
	return d
}
