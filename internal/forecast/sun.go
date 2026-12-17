package forecast

import "time"

const panelsWake = time.Hour // from sunrise until solar is worth having, when it is not known what the panels make

// Point is how much the panels are expected to make at a moment.
type Point struct {
	At    time.Time
	Watts float64
}

// HasSun reports whether the sun rises and sets that day, as far as is known.
func (d Day) HasSun() bool {
	return d.Sunset.After(d.Sunrise)
}

// Noon is when the sun is highest.
func (d Day) Noon() time.Time {
	return d.Sunrise.Add(d.Sunset.Sub(d.Sunrise) / 2)
}

// PowerAt is how much the panels are expected to make at a moment of the day.
func (d Day) PowerAt(at time.Time) float64 {
	return valueAt(d.Curve, at)
}

// TemperatureAt is the temperature at a moment of the day in °C, when it is known.
func (d Day) TemperatureAt(at time.Time) (float64, bool) {
	return valueAt(d.Temperature, at), len(d.Temperature) >= 24
}

// SunlightAt is the sunlight at a moment of the day in W/m².
func (d Day) SunlightAt(at time.Time) float64 {
	return valueAt(d.Sunlight, at)
}

func valueAt(points []Point, at time.Time) float64 {
	for i := 1; i < len(points); i++ {
		a, b := points[i-1], points[i]
		if !at.Before(a.At) && !at.After(b.At) {
			return a.Watts + (b.Watts-a.Watts)*float64(at.Sub(a.At))/float64(b.At.Sub(a.At))
		}
	}
	return 0
}

// IsRising reports whether the panels should make more soon than they do at a moment.
func (d Day) IsRising(at time.Time) bool {
	if len(d.Curve) == 0 {
		return at.Before(d.Noon())
	}
	return d.PowerAt(at.Add(10*time.Minute)) > d.PowerAt(at)
}

// BestAfter is the most that the panels are expected to make in the rest of the day.
func (d Day) BestAfter(at time.Time) float64 {
	best := d.PowerAt(at)
	for _, p := range d.Curve {
		if p.At.After(at) {
			best = max(best, p.Watts)
		}
	}
	return best
}

// SolarReturns is the next time that solar should start to run the home by itself, which uses the given power when the
// day does not say more. On a day too dark for that it is when solar is at its best, and it is a while after sunrise when
// the home's use or what the panels make is not known.
func (o Outlook) SolarReturns(after time.Time, watts float64) (time.Time, bool) {
	for _, day := range o.Days {
		if at, isKnown := day.solarReturns(after, watts); isKnown {
			return at, true
		}
	}
	return time.Time{}, false
}

func (d Day) solarReturns(after time.Time, watts float64) (time.Time, bool) {
	if len(d.Curve) == 0 || watts == 0 && len(d.Use) == 0 {
		at := d.Sunrise.Add(panelsWake)
		return at, d.HasSun() && at.After(after)
	}
	best, before := d.Curve[0], 0.0
	for i, p := range d.Curve {
		if p.Watts > best.Watts {
			best = p
		}
		spare := p.Watts - watts
		if len(d.Use) > 0 {
			spare = p.Watts - valueAt(d.Use, p.At)
		}
		if i == 0 || spare < 0 || before >= 0 || p.Watts == 0 {
			before = spare
			continue
		}
		last := d.Curve[i-1].At
		at := last.Add(time.Duration(-before / (spare - before) * float64(p.At.Sub(last))))
		if at.Before(d.Sunrise) {
			at = d.Sunrise // the first hour of light is spread over the dark part of it
		}
		return at, at.After(after) // a dip later in the day does not count as solar being away
	}
	return best.At, best.Watts > 0 && best.At.After(after)
}
