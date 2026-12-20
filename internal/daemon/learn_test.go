package daemon

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/jaseeey/sungrow-tui/internal/forecast"
	"github.com/jaseeey/sungrow-tui/internal/recording"
)

var (
	zone   = time.FixedZone("", 9*3600+1800)
	monday = time.Date(2026, 3, 9, 0, 0, 0, 0, zone)
)

func TestImproveGoesByTheHour(t *testing.T) {
	h := learn(recorded(28), zone, zone)
	friday := monday.AddDate(0, 0, 32)
	noon := friday.Add(12 * time.Hour)
	o := improve(outlook(friday), h, map[string]prediction{}, forecast.Reading{At: noon, SolarKWh: 33}, noon)
	today, tomorrow := o.Days[0], o.Days[1]
	morning := tomorrow.PowerAt(friday.Add(33*time.Hour + 30*time.Minute))
	afternoon := tomorrow.PowerAt(friday.Add(38*time.Hour + 30*time.Minute))
	if morning < 4800 || morning > 5000 || afternoon > 1200 {
		t.Errorf("made %v W in the morning and %v W in the shade, want about 4900 and less than 1200", morning, afternoon)
	}
	if tomorrow.SolarKWh < 34 || tomorrow.SolarKWh > 38 {
		t.Errorf("tomorrow = %v kWh, want about 36", tomorrow.SolarKWh)
	}
	if today.SolarKWh < 38 || today.SolarKWh > 41 {
		t.Errorf("today = %v kWh, want the 33 so far and about 6 more", today.SolarKWh)
	}
	if today.UseKWh < 24 || today.UseKWh > 30 || tomorrow.UseKWh < 60 || tomorrow.UseKWh > 72 {
		t.Errorf("use = %v kWh on Friday and %v on Saturday, want about 27 and 66", today.UseKWh, tomorrow.UseKWh)
	}
	if o.TypicalUseKWh < 34 || o.TypicalUseKWh > 41 {
		t.Errorf("typical use = %v kWh, want 34 to 41", o.TypicalUseKWh)
	}
}

func TestPanelsThatWakeSlowlyAreLearnedInADay(t *testing.T) {
	samples := recorded(1)
	for i := range samples {
		s := &samples[i]
		if at := s.At.In(zone); at.Hour() == 6 { // when the sun is low, and the panels make next to nothing
			*s.SunlightWm2, *s.SolarW = 150, 250
		}
	}
	tuesday := monday.AddDate(0, 0, 1)
	o := outlook(tuesday)
	o.Days[0].Sunlight[6].Value = 150
	o = improve(o, learn(samples, zone, zone), map[string]prediction{}, forecast.Reading{At: tuesday}, tuesday)
	if got := o.Days[0].Curve[6].Value; got > 350 {
		t.Errorf("made %.0f W in the first hour of sun, want about 250", got)
	}
	got, isKnown := o.SolarReturns(tuesday, 0)
	if want := tuesday.Add(6*time.Hour + 38*time.Minute); !isKnown || got.Before(want) {
		t.Errorf("solar returns at %v (known %v), want %v or later, as the home uses 1 kW", got, isKnown, want)
	}
}

func TestImproveNeedsEnoughData(t *testing.T) {
	few := recorded(1)[:7*12] // until 07:00
	before := outlook(monday)
	before.TypicalUseKWh = 20
	o := improve(before, learn(few, zone, zone), map[string]prediction{}, forecast.Reading{At: monday}, monday.Add(7*time.Hour))
	if o.HasSolar || o.Days[0].Curve != nil || o.Days[0].Use != nil || o.TypicalUseKWh != 20 {
		t.Errorf("outlook = %+v, want it unchanged", o)
	}
}

func TestCorrectionFollowsTheMisses(t *testing.T) {
	h := habits{yield: [24]float64{12: 1}, made: map[string]float64{}}
	if got := correction(map[string]prediction{"a": expecting(10, forecast.Clear)}, h, forecast.Clear); got != 1 {
		t.Errorf("without days to compare = %v, want 1", got)
	}
	predictions := map[string]prediction{}
	for d := range 20 {
		date := monday.AddDate(0, 0, d).Format(dateFormat)
		predictions[date], h.made[date] = expecting(50, forecast.Clear), 40
		got := correction(predictions, h, forecast.Clear)
		if d == 0 && got < 0.9 || d == 19 && math.Abs(got-0.8) > 0.03 {
			t.Errorf("after %d days = %v, want above 0.9 after the first and about 0.8 after 20", d+1, got)
		}
	}
	for d := range 20 {
		date := monday.AddDate(0, 0, 20+d).Format(dateFormat)
		predictions[date], h.made[date] = expecting(20, forecast.Wet), 26
	}
	clear, wet := correction(predictions, h, forecast.Clear), correction(predictions, h, forecast.Wet)
	if math.Abs(clear-0.8) > 0.03 || math.Abs(wet-1.3) > 0.06 {
		t.Errorf("clear days = %v and wet days = %v, want about 0.8 and 1.3", clear, wet)
	}
	predictions["2020-01-01"], h.made["2020-01-01"] = prediction{}, 40 // saved by an older version
	if got := correction(predictions, h, forecast.Clear); got != clear {
		t.Errorf("with a prediction that has no sunlight = %v, want %v", got, clear)
	}
	for date := range h.made {
		h.made[date] = 0
	}
	if got := correction(predictions, h, forecast.Clear); got != minCorrection {
		t.Errorf("nothing made = %v, want %v", got, minCorrection)
	}
}

// expecting is a prediction of an amount of energy from panels that make 1 kW of 1 kW/m².
func expecting(solarKWh float64, kind forecast.Kind) prediction {
	return prediction{[24]float64{12: solarKWh}, kind}
}

func TestCorrectionLastsPastMidnight(t *testing.T) {
	h, predictions := learn(recorded(28), zone, zone), map[string]prediction{}
	for d := range 28 { // the sunlight was always forecast a quarter too high
		p := prediction{}
		for hour := 6; hour < 18; hour++ {
			p.Sunlight[hour] = 0.625
		}
		predictions[monday.AddDate(0, 0, d).Format(dateFormat)] = p
	}
	sunday, midnight := monday.AddDate(0, 0, 34), monday.AddDate(0, 0, 35)
	before := improve(outlook(sunday), h, predictions, forecast.Reading{At: sunday}, midnight.Add(-time.Minute)).Days[1]
	after := improve(outlook(midnight), h, predictions, forecast.Reading{At: midnight}, midnight.Add(time.Minute)).Days[0]
	if before.SolarKWh > 31 || math.Abs(before.SolarKWh-after.SolarKWh) > 0.5 {
		t.Errorf("%v kWh before midnight and %v after, want at most 31 and no jump", before.SolarKWh, after.SolarKWh)
	}
	late := improve(outlook(midnight), h, predictions, forecast.Reading{At: midnight}, midnight.Add(9*time.Hour)).Days[0]
	if late.Curve[9].Value < 4600 {
		t.Errorf("the hour that has begun is still corrected: %v W", late.Curve[9].Value)
	}
}

func TestWeekendsAreNotMistakenForHeat(t *testing.T) {
	h := learn(warmWeekends(func(isWeekend bool, _ float64) float64 {
		if isWeekend {
			return 2500
		}
		return 800
	}), zone, zone)
	if h.heat.watts > 1 {
		t.Errorf("%v W for each degree of a home that does not cool", h.heat.watts)
	}
}

func TestHeatIsCountedOnce(t *testing.T) {
	h := learn(warmWeekends(func(_ bool, celsius float64) float64 { return 800 + 150*degreesHot(celsius) }), zone, zone)
	saturday := monday.AddDate(0, 0, 33)
	for name, c := range map[string]struct {
		date          time.Time
		celsius, want float64
	}{
		"mild Saturday": {saturday, 20, 19.2},
		"hot Saturday":  {saturday, 35, 58.8},
		"mild Monday":   {saturday.AddDate(0, 0, 2), 20, 19.2},
	} {
		if got := useOn(h, c.date, c.celsius); math.Abs(got-c.want) > 3 {
			t.Errorf("%s: %v kWh, want about %v", name, got, c.want)
		}
	}
}

// warmWeekends is four weeks at 20 °C, with two weekends at 35 °C.
func warmWeekends(watts func(isWeekend bool, celsius float64) float64) []recording.Sample {
	samples := recorded(28)
	for i := range samples {
		s, celsius := &samples[i], 20.0
		isWeekend := dayKind(s.At.In(zone)) == weekend
		if isWeekend && i/288 < 14 {
			celsius = 35
		}
		use := watts(isWeekend, celsius)
		s.TemperatureC, s.HomeW = &celsius, &use
	}
	return samples
}

func TestUseFollowsDaylightSaving(t *testing.T) {
	adelaide, err := time.LoadLocation("Australia/Adelaide")
	if err != nil {
		t.Skip(err)
	}
	var samples []recording.Sample
	start, end := time.Date(2026, 9, 7, 0, 0, 0, 0, adelaide), time.Date(2026, 10, 4, 0, 0, 0, 0, adelaide)
	for at := start; at.Before(end); at = at.Add(5 * time.Minute) {
		use := 500.0
		if at.Hour() == 7 {
			use = 3000
		}
		samples = append(samples, recording.Sample{At: at, HomeW: &use})
	}
	h := learn(samples, time.FixedZone("", 10*3600+1800), adelaide)
	if h.use[weekday][7] < 2900 || h.use[weekday][8] > 600 {
		t.Errorf("breakfast uses %v W at 7 and %v W at 8, want about 3000 and 500", h.use[weekday][7], h.use[weekday][8])
	}
}

func TestUseFollowsTheTemperature(t *testing.T) {
	samples := recorded(28)
	for i := range samples {
		s := &samples[i]
		celsius := 20 + 5*float64(i/288%4) // 20, 25, 30 and 35 °C in turn
		use := *s.HomeW + 200*degreesHot(celsius)
		s.TemperatureC, s.HomeW = &celsius, &use
	}
	h := learn(samples, zone, zone)
	if h.heat.watts < 180 || h.heat.watts > 220 || h.cold.watts != 0 {
		t.Errorf("for each degree: %v W hot, %v W cold, want about 200 and 0", h.heat.watts, h.cold.watts)
	}
	useAt := func(celsius float64) float64 { return useOn(h, monday.AddDate(0, 0, 28), celsius) }
	if mild, hot := useAt(20), useAt(34); mild < 20 || mild > 34 || math.Abs(hot-mild-48) > 5 {
		t.Errorf("use = %v kWh on a mild day and %v on a hot one, want 20 to 34 and 48 more", mild, hot)
	}
}

func useOn(h habits, date time.Time, celsius float64) float64 {
	o := outlook(date)
	for hour := range 25 {
		at := date.Add(time.Duration(hour) * time.Hour)
		o.Days[0].Temperature = append(o.Days[0].Temperature, forecast.Point{At: at, Value: celsius})
	}
	return improve(o, h, map[string]prediction{}, forecast.Reading{At: date}, date).Days[0].UseKWh
}

func TestPredictionsAreMadeInTheEvening(t *testing.T) {
	h, predictions := learn(recorded(28), zone, zone), map[string]prediction{}
	improve(outlook(monday), h, predictions, forecast.Reading{At: monday}, monday.Add(12*time.Hour))
	if len(predictions) != 0 {
		t.Errorf("at noon: %v, want none", predictions)
	}
	o := improve(outlook(monday), h, predictions, forecast.Reading{At: monday}, monday.Add(20*time.Hour))
	got := predictions["2026-03-10"]
	if len(predictions) != 1 || got.Sunlight[8] != 0.5 || got.Sunlight[20] != 0 {
		t.Errorf("in the evening: %v, want tomorrow with 0.5 kWh/m² in daylight hours", predictions)
	}
	if o.Days[1].SolarKWh == 0 {
		t.Error("tomorrow has no solar")
	}
}

func TestOnlyFullDaysCount(t *testing.T) {
	samples := recorded(3)
	h := learn(samples[:2*288+100], zone, zone)
	if len(h.made) != 2 || h.made["2026-03-09"] < 35.9 || h.made["2026-03-09"] > 36.1 {
		t.Errorf("made = %v, want 2 days with about 36 kWh on the first", h.made)
	}
}

func TestOutlookSurvivesTheWire(t *testing.T) {
	h, noon := learn(recorded(28), zone, zone), monday.Add(12*time.Hour)
	want := improve(outlook(monday), h, map[string]prediction{}, forecast.Reading{At: monday}, noon)
	want.Place, want.Now = "Springfield", &forecast.Current{Weather: 3, TemperatureC: 21, IsNight: true}
	b, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got forecast.Outlook
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	day, isKnown := got.On(monday.Add(time.Hour))
	if !isKnown || got.Place != want.Place || *got.Now != *want.Now {
		t.Errorf("outlook = %+v, want %+v", got, want)
	}
	if sent := want.Days[0]; len(day.Curve) != 24 || day.SolarKWh != sent.SolarKWh || !day.Sunrise.Equal(sent.Sunrise) {
		t.Errorf("%d points and %v kWh from %v, want 24 points and %v kWh from %v",
			len(day.Curve), day.SolarKWh, day.Sunrise, sent.SolarKWh, sent.Sunrise)
	}
}

func outlook(from time.Time) forecast.Outlook {
	o := forecast.Outlook{Zone: zone}
	for d := range 2 {
		midnight := from.AddDate(0, 0, d)
		sunrise, sunset := midnight.Add(6*time.Hour), midnight.Add(18*time.Hour)
		day := forecast.Day{Date: midnight.Format(dateFormat), Sunrise: sunrise, Sunset: sunset}
		for h := range 24 {
			at := midnight.Add(time.Duration(h)*time.Hour + 30*time.Minute)
			day.Sunlight = append(day.Sunlight, forecast.Point{At: at, Value: sunlight(at)})
		}
		o.Days = append(o.Days, day)
	}
	return o
}

// recorded is some days of a home that uses 1 kW, and 3 kW at weekends, with panels that are in the shade after noon.
func recorded(days int) []recording.Sample {
	var samples []recording.Sample
	var made float64
	for at := monday; at.Before(monday.AddDate(0, 0, days)); at = at.Add(5 * time.Minute) {
		if at.Hour() == 0 && at.Minute() == 0 {
			made = 0
		}
		sun, solar, use := sunlight(at), sunlight(at)*10, 1000.0
		if at.Hour() >= 12 {
			solar /= 5
		}
		if dayKind(at) == weekend {
			use = 3000
		}
		made += solar / 1000 / 12
		s := recording.Sample{At: at.UTC(), SolarW: &solar, SunlightWm2: &sun, HomeW: &use, SolarKWh: value(made)}
		samples = append(samples, s)
	}
	return samples
}

// sunlight is even from 06:00 to 18:00.
func sunlight(at time.Time) float64 {
	if h := at.In(zone).Hour(); h >= 6 && h < 18 {
		return 500
	}
	return 0
}

func value(v float64) *float64 { return &v }
