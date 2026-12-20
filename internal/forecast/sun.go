package forecast

import "time"

const panelsWake = time.Hour // from sunrise until solar is worth having, when it is not known what the panels make

// Point is a value at a moment, in the unit of the list that it is in.
type Point struct {
	At    time.Time
	Value float64 `json:"Watts"` // the name that daemons and dashboards of other versions use
}

// TemperatureAt is the temperature at a moment of the day in °C, when it is known.
func (d Day) TemperatureAt(at time.Time) (float64, bool) {
	points := d.Temperature
	if len(points) < 24 || at.Before(points[0].At) || at.After(points[len(points)-1].At) {
		return 0, false
	}
	return valueAt(points, at), true
}

// SunlightAt is the sunlight at a moment of the day in W/m².
func (d Day) SunlightAt(at time.Time) float64 {
	return valueAt(d.Sunlight, at)
}

// RatedAt is what the size of the panels should give at a moment of the day in W.
func (d Day) RatedAt(at time.Time) float64 {
	return valueAt(d.Rated, at)
}

// RatedBefore is what the size of the panels should have given in the day by a moment, in kWh.
func (d Day) RatedBefore(at time.Time) float64 {
	var total float64
	for _, p := range d.Rated { // each of which stands for the hour around it
		total += p.Value / 1000 * min(max(at.Sub(p.At.Add(-30*time.Minute)).Hours(), 0), 1)
	}
	return total
}

// IsRising reports whether the panels should make more soon than they do at a moment.
func (d Day) IsRising(at time.Time) bool {
	if len(d.Curve) == 0 {
		return at.Before(d.Noon())
	}
	return d.PowerAt(at.Add(10*time.Minute)) > d.PowerAt(at)
}

// Noon is when the sun is highest.
func (d Day) Noon() time.Time {
	return d.Sunrise.Add(d.Sunset.Sub(d.Sunrise) / 2)
}

// BestAfter is the most that the panels are expected to make in the rest of the day.
func (d Day) BestAfter(at time.Time) float64 {
	best := d.PowerAt(at)
	for _, p := range d.Curve {
		if p.At.After(at) {
			best = max(best, p.Value)
		}
	}
	return best
}

// PowerAt is how much the panels are expected to make at a moment of the day.
func (d Day) PowerAt(at time.Time) float64 {
	return valueAt(d.Curve, at)
}

// SolarReturns is the next time that solar should start to run the home by itself, which uses the given power when the
// day does not say more. On a day too dark for that it is when solar is at its best, and it is a while after sunrise
// when the home's use or what the panels make is not known.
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
		if p.Value > best.Value {
			best = p
		}
		spare := p.Value - watts
		if len(d.Use) > 0 {
			spare = p.Value - valueAt(d.Use, p.At)
		}
		if i == 0 || spare < 0 || before >= 0 || p.Value == 0 {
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
	return best.At, best.Value > 0 && best.At.After(after)
}

// UseAt is the power that the home should use at a moment, or zero when that is not known yet.
func (o Outlook) UseAt(at time.Time) float64 {
	day, _ := o.On(at)
	for _, p := range day.Use { // each of which stands for the hour around it
		if at.Sub(p.At).Abs() <= 30*time.Minute {
			return p.Value
		}
	}
	return o.TypicalUseKWh * 1000 / 24
}

// HasSun reports whether the sun rises and sets that day, as far as is known.
func (d Day) HasSun() bool {
	return d.Sunset.After(d.Sunrise)
}

func valueAt(points []Point, at time.Time) float64 {
	for i := 1; i < len(points); i++ {
		a, b := points[i-1], points[i]
		if !at.Before(a.At) && !at.After(b.At) {
			return a.Value + (b.Value-a.Value)*float64(at.Sub(a.At))/float64(b.At.Sub(a.At))
		}
	}
	return 0
}
