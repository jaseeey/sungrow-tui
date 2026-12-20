package daemon

import (
	"slices"
	"time"

	"github.com/jaseeey/sungrow-tui/internal/forecast"
	"github.com/jaseeey/sungrow-tui/internal/recording"
)

const (
	learnDays = 28
	minSun    = 1.0 // kWh/m² before the panels are judged by it
	// How much is seen at one hour before it counts as much as what is usual at any hour.
	usualSun       = 0.01 // kWh/m², as the first hour of the day sees little more than 0.1
	usualSlots     = 24.0
	usualDays      = 3.0
	fullDay        = 250 // averages out of 288 before the total of a day is trusted
	slotHours      = float64(recording.SlotLength) / float64(time.Hour)
	predictAfter   = 18 // o'clock, for the next day
	dateFormat     = time.DateOnly
	minCorrection  = 0.5
	maxCorrection  = 1.5
	correctedHours = 6.0    // ahead, from which on a forecast is corrected in full
	hotAbove       = 24.0   // °C, when homes start to cool
	coldBelow      = 16.0   // °C, when homes start to heat
	usualWarmth    = 5000.0 // °C² before use is taken to follow the temperature, which is a few days that differ
)

// The kinds of day that habits tell apart.
const (
	weekday = iota
	weekend
)

// habits is what the recordings say about the home and its panels.
type habits struct {
	yield    [24]float64 // kW for each kW/m² of forecast sunlight, at each hour
	hasYield bool
	use      [2][24]float64 // W at each hour, of weekdays and of weekends
	hasUse   bool
	heat     sensitivity
	cold     sensitivity
	made     map[string]float64 // kWh on the days that were recorded in full, by date
}

// sensitivity is how the home's use follows the temperature.
type sensitivity struct {
	watts float64        // for each degree too many
	usual [2][24]float64 // degrees at each hour, which the usual use of weekdays and weekends already includes
}

// prediction is what was expected of a day on the evening before. It is kept as sunlight, so that a change in what the
// panels make of it does not count as a wrong forecast.
type prediction struct {
	Sunlight [24]float64   `json:"sunlight"` // kWh/m² in each hour
	Kind     forecast.Kind `json:"kind"`
}

// learn goes by the sun's time for the panels, and by the home's for its use, as only people follow daylight saving.
func learn(samples []recording.Sample, zone, homeZone *time.Location) habits {
	var solar, sun [24]float64
	var use, count [2][24]float64
	var allSolar, allSun float64
	recorded, made := map[string]int{}, map[string]float64{}
	for _, s := range samples {
		at := s.At.In(zone)
		hour := at.Hour()
		if s.SolarW != nil && s.SunlightWm2 != nil {
			solar[hour] += *s.SolarW / 1000 * slotHours
			sun[hour] += *s.SunlightWm2 / 1000 * slotHours
			allSolar += *s.SolarW / 1000 * slotHours
			allSun += *s.SunlightWm2 / 1000 * slotHours
		}
		if s.HomeW != nil {
			home := s.At.In(homeZone)
			use[dayKind(home)][home.Hour()] += *s.HomeW
			count[dayKind(home)][home.Hour()]++
		}
		date := at.Format(dateFormat)
		recorded[date]++
		midnight := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, zone)
		if s.SolarKWh != nil && at.Sub(midnight) > forecast.MidnightSlop {
			made[date] = max(made[date], *s.SolarKWh)
		}
	}
	h := habits{hasYield: allSun >= minSun, hasUse: true, made: made}
	for date := range made {
		if recorded[date] < fullDay {
			delete(made, date)
		}
	}
	for hour := range 24 {
		if h.hasYield {
			h.yield[hour] = (solar[hour] + usualSun*allSolar/allSun) / (sun[hour] + usualSun)
		}
		h.hasUse = h.hasUse && count[weekday][hour]+count[weekend][hour] > 0
	}
	h.use = usualByHour(use, count)
	h.heat = learnSensitivity(samples, homeZone, degreesHot)
	h.cold = learnSensitivity(samples, homeZone, degreesCold)
	return h
}

// learnSensitivity compares the use at the same hour on days of the same kind with different temperatures.
func learnSensitivity(samples []recording.Sample, zone *time.Location, degrees func(celsius float64) float64) sensitivity {
	var use, warmth, count [2][24]float64
	known := slices.DeleteFunc(slices.Clone(samples), func(s recording.Sample) bool {
		return s.HomeW == nil || s.TemperatureC == nil
	})
	for _, s := range known {
		at := s.At.In(zone)
		kind, hour := dayKind(at), at.Hour()
		use[kind][hour] += *s.HomeW
		warmth[kind][hour] += degrees(*s.TemperatureC)
		count[kind][hour]++
	}
	var together, spread float64
	for _, s := range known {
		at := s.At.In(zone)
		kind, hour := dayKind(at), at.Hour()
		off := degrees(*s.TemperatureC) - warmth[kind][hour]/count[kind][hour]
		together += off * (*s.HomeW - use[kind][hour]/count[kind][hour])
		spread += off * off
	}
	return sensitivity{watts: max(together/(spread+usualWarmth), 0), usual: usualByHour(warmth, count)}
}

// usualByHour averages totals for weekdays and weekends, which stay close to each other until enough was seen of both.
func usualByHour(totals, count [2][24]float64) (usual [2][24]float64) {
	for hour := range 24 {
		both := (totals[weekday][hour] + totals[weekend][hour]) / max(count[weekday][hour]+count[weekend][hour], 1)
		for kind := range usual {
			usual[kind][hour] = (totals[kind][hour] + usualSlots*both) / (count[kind][hour] + usualSlots)
		}
	}
	return usual
}

// improve replaces the estimates of a forecast with ones that go by the habits. The predictions are its own earlier
// ones, by date, which it corrects for and adds to. What was made is the last reading of today, if there is one.
func improve(
	o forecast.Outlook, h habits, predictions map[string]prediction, made forecast.Reading, now time.Time,
) forecast.Outlook {
	now = now.In(o.Zone)
	today, tomorrow := now.Format(dateFormat), now.AddDate(0, 0, 1).Format(dateFormat)
	o.Days = slices.Clone(o.Days)
	for i := range o.Days {
		day := &o.Days[i]
		midnight, err := time.ParseInLocation(dateFormat, day.Date, o.Zone)
		if err != nil {
			continue
		}
		if h.hasYield && len(day.Sunlight) > 0 {
			o.HasSolar = true
			factor := correction(predictions, h, day.Weather.Kind())
			expected := prediction{Kind: day.Weather.Kind()}
			day.Curve = nil
			for _, p := range day.Sunlight {
				hour := p.At.In(o.Zone).Hour()
				expected.Sunlight[hour] += p.Value / 1000
				// The forecast gets better as the hour comes closer, so less of it has to be corrected.
				weight := min(max(p.At.Sub(now).Hours()/correctedHours, 0), 1)
				watts := p.Value * h.yield[hour] * (1 + (factor-1)*weight)
				day.Curve = append(day.Curve, forecast.Point{At: p.At, Value: watts})
			}
			day.SolarKWh = energy(day.Curve, midnight)
			if day.Date == today {
				day.SolarKWh = made.SolarKWh + energy(day.Curve, made.At)
			}
			if day.Date == tomorrow && now.Hour() >= predictAfter {
				predictions[tomorrow] = expected
			}
		}
		if h.hasUse {
			kind := dayKind(midnight)
			day.Use, day.UseKWh = nil, 0
			for hour, watts := range h.use[kind] {
				at := midnight.Add(time.Duration(hour)*time.Hour + 30*time.Minute)
				if celsius, isKnown := day.TemperatureAt(at); isKnown {
					watts += h.heat.watts * (degreesHot(celsius) - h.heat.usual[kind][hour])
					watts += h.cold.watts * (degreesCold(celsius) - h.cold.usual[kind][hour])
					watts = max(watts, 0)
				}
				day.Use = append(day.Use, forecast.Point{At: at, Value: watts})
				day.UseKWh += watts / 1000
			}
		}
	}
	if h.hasUse {
		var weekdayKWh, weekendKWh float64
		for hour := range 24 {
			weekdayKWh += h.use[weekday][hour] / 1000
			weekendKWh += h.use[weekend][hour] / 1000
		}
		o.TypicalUseKWh = (5*weekdayKWh + 2*weekendKWh) / 7
	}
	return o
}

// correction is how much more or less was made than predicted the day before, mostly going by days with the same kind
// of weather. It starts at 1 and takes days to move.
func correction(predictions map[string]prediction, h habits, kind forecast.Kind) float64 {
	var all, alike struct{ predicted, actual, days float64 }
	for date, p := range predictions {
		var solar float64
		for hour, sunlight := range p.Sunlight {
			solar += sunlight * h.yield[hour]
		}
		actual, isKnown := h.made[date]
		if !isKnown || solar == 0 {
			continue
		}
		all.predicted, all.actual, all.days = all.predicted+solar, all.actual+actual, all.days+1
		if p.Kind == kind {
			alike.predicted, alike.actual, alike.days = alike.predicted+solar, alike.actual+actual, alike.days+1
		}
	}
	if all.predicted <= 0 {
		return 1
	}
	usual := usualDays * all.predicted / all.days
	factor := (all.actual + usual) / (all.predicted + usual)
	if alike.predicted > 0 {
		usual = usualDays * alike.predicted / alike.days
		factor = (alike.actual + usual*factor) / (alike.predicted + usual)
	}
	return min(max(factor, minCorrection), maxCorrection)
}

// energy is the kWh of hourly points after a moment. Each point stands for the hour around it.
func energy(curve []forecast.Point, after time.Time) float64 {
	var total float64
	for _, p := range curve {
		left := min(max(p.At.Add(30*time.Minute).Sub(after).Hours(), 0), 1)
		total += p.Value / 1000 * left
	}
	return total
}

func dayKind(at time.Time) int {
	if at.Weekday() == time.Saturday || at.Weekday() == time.Sunday {
		return weekend
	}
	return weekday
}

func degreesHot(celsius float64) float64 {
	return max(celsius-hotAbove, 0)
}

func degreesCold(celsius float64) float64 {
	return max(coldBelow-celsius, 0)
}
