package tui

import (
	"fmt"
	"math"
	"slices"
	"time"
)

const (
	useAverage      = 10 * time.Minute // which evens out an air conditioner that switches on and off
	minUseKnown     = 5 * time.Minute
	extraUse        = 1500.0 // W above the usual use, which is worth advice
	easeOffStep     = 10 * time.Minute
	solarMargin     = 0.7   // of the forecast, as solar often drops faster than that late in the day, and clouds come too
	batteryLoss     = 0.05  // each way
	inverterUse     = 100.0 // W that the inverter takes itself, which the home's use leaves out
	fullEnough      = 0.99
	heldBackWithin  = 100.0 // W
	noticeableLevel = 1.0   // percent
)

// period is a stretch of time with what to expect of the panels and of the home without its extra use.
type period struct {
	start        time.Time
	hours        float64
	solar, usual float64 // W
}

// easeOffText says how long the home can go on using more than usual, with the battery still full at the end of the day
// and lasting until solar returns. It is empty when there is nothing to say, such as in the morning.
//
// shortcut: the battery is taken to charge and discharge as fast as needed, which matters with more than its rated power.
func (m model) easeOffText() string {
	recent, isKnown := m.recentPower(m.lastUpdate)
	periods, homeW := m.restOfDay(m.lastUpdate, recent), recent[home]
	isBatteryKnown := m.metrics.Valid["battery_soc_percent"] && m.batteryInfo.UsableKWh(100) > 0
	if !isKnown || len(periods) == 0 || !isBatteryKnown || m.isBatteryControlled() || homeW < periods[0].usual+extraUse {
		return ""
	}
	bestNow, _ := m.batteryAfter(periods, homeW, 0)
	if bestNow == 0 {
		return "" // it is empty, with no solar left to charge it
	}
	full, night := -1, -1
	for stop := range len(periods) + 1 {
		best, isLasting := m.batteryAfter(periods, homeW, stop)
		if periods[0].solar > 0 && best >= fullEnough*m.batteryInfo.UsableKWh(100) {
			full = stop
		}
		if isLasting {
			night = stop
		}
	}
	// Nobody plans for the small hours, so a limit that late goes unsaid.
	isLate := night > 0 && night < len(periods) && !isSameDay(m.lastUpdate, periods[night].start)
	by := func(stop int) string {
		if stop == 0 {
			return "now"
		}
		return "by " + periods[stop].start.Format("15:04")
	}
	if full >= 0 {
		text := "Ease off " + by(full) + " for a full battery"
		switch {
		case isLate:
			return text
		case night < 0:
			return text + ", which may not last the night"
		case night == len(periods):
			return text + "; it lasts the night either way"
		}
		return text + ", " + by(night) + " to last the night"
	}
	percent, likely := m.batteryInfo.FloorPercent+bestNow/m.batteryInfo.CapacityKWh*100, ""
	if percent >= m.metrics.BatterySOCPercent+noticeableLevel {
		likely = fmt.Sprintf(" (likely %.0f%% or more today)", percent)
	}
	switch {
	case night < 0:
		return "Ease off now, as the battery may not last the night" + likely
	case night == len(periods) || isLate:
		return ""
	}
	return "Ease off " + by(night) + " to last the night" + likely
}

// recentPower is the average power of each node lately.
func (m model) recentPower(now time.Time) (watts [nodeCount]float64, isKnown bool) {
	var count float64
	var oldest time.Time
	for i := len(m.history) - 1; i >= 0 && now.Sub(m.history[i].at) <= useAverage; i-- {
		s := m.history[i]
		if slices.ContainsFunc(s.watts[:], math.IsNaN) {
			continue
		}
		for n, w := range s.watts {
			watts[n] += w
		}
		count, oldest = count+1, s.at
	}
	for n := range watts {
		watts[n] /= max(count, 1)
	}
	return watts, count > 0 && now.Sub(oldest) >= minUseKnown
}

// restOfDay is what to expect until solar returns tomorrow, or nothing before noon or when that is not known. When the
// panels make less than was forecast, the rest of the day is taken to go the same way.
//
// shortcut: panels that an export limit above zero holds back look like clouds, until the limit is read with the rest.
func (m model) restOfDay(now time.Time, recent [nodeCount]float64) []period {
	outlook := m.forecast.outlook
	day, isKnown := m.forecastOn(now)
	if !isKnown || !outlook.HasSolar || !day.HasSun() || now.Before(day.Noon()) || outlook.UseAt(now) <= 0 {
		return nil
	}
	factor := solarMargin
	// Panels that match the home exactly while the battery is full are held back, as nothing may be exported.
	isHeldBack := m.metrics.BatterySOCPercent >= fullEnough*100 && recent[solar] >= idleWatts &&
		math.Abs(recent[grid]) < heldBackWithin && math.Abs(recent[battery]) < heldBackWithin
	if expected := day.PowerAt(now.Add(-useAverage / 2)); expected > 0 && !isHeldBack {
		factor *= min(recent[solar]/expected, 1)
	}
	returns, _ := m.solarReturns(day.Sunset.In(now.Location()))
	// What usually runs in the afternoon may be the very thing to switch off, so the evening stands for it.
	evening := outlook.UseAt(day.Sunset.Add(time.Hour))
	var periods []period
	for at := now; at.Before(returns); {
		next := at.Truncate(easeOffStep).Add(easeOffStep)
		p := period{start: at, hours: next.Sub(at).Hours(), usual: outlook.UseAt(at)}
		if at.Before(day.Sunset) {
			p.solar, p.usual = day.PowerAt(at.Add(next.Sub(at)/2))*factor, min(p.usual, evening)
		}
		periods = append(periods, p)
		at = next
	}
	return periods
}

// batteryAfter follows the battery when the extra use stops at the start of a period. Best is the most energy it has
// from then on, in kWh above its floor. It does not last when it runs empty and is not charged again.
func (m model) batteryAfter(periods []period, homeW float64, stop int) (best float64, isLasting bool) {
	size := m.batteryInfo.UsableKWh(100)
	level := m.batteryInfo.UsableKWh(m.metrics.BatterySOCPercent)
	isLasting = true
	for i, p := range periods {
		use := p.usual
		if i < stop {
			use = max(homeW, p.usual)
		} else {
			best = max(best, level)
		}
		power := batteryPower(p.solar, use)
		level = min(level+power/1000*p.hours, size)
		if level <= 0 {
			level, isLasting = 0, false
		} else if power > 0 {
			isLasting = true
		}
	}
	return best, isLasting
}

// batteryPower is what is left of solar to charge the battery after the home's use, or, below zero, what the battery
// has to give.
func batteryPower(solarW, homeW float64) float64 {
	power := solarW - homeW - inverterUse
	if power > 0 {
		return power * (1 - batteryLoss)
	}
	return power / (1 - batteryLoss)
}
