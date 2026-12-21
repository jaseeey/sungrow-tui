package tui

import (
	"fmt"
	"math"
	"time"
)

const (
	chargeStep   = 5 * time.Minute
	enoughToTell = 0.15 // of the day's best solar, before what the panels make says anything about the rest of the day
)

// chargeOutlook says when the battery should be full, or how far it gets today. The home is taken to go on using what
// it does now, or what it usually uses when that is more. In the afternoon, what usually runs may have been switched
// off, so the evening stands for it.
func (m model) chargeOutlook() (advice, bool) {
	now, outlook := m.lastUpdate, m.forecast.outlook
	recent, isRecentKnown := m.recentPower(now)
	day, isDayKnown := m.forecastOn(now)
	isCharging := m.metrics.Valid["battery_soc_percent"] && m.metrics.BatteryPowerW <= -idleWatts
	isKnown := isRecentKnown && isDayKnown && outlook.HasSolar && m.batteryInfo.CapacityKWh > 0
	percent := m.metrics.BatterySOCPercent
	if !isKnown || !isCharging || percent >= 100 || m.isBatteryControlled() {
		return advice{}, false
	}
	factor := 1.0
	if expected := day.PowerAt(now.Add(-useAverage / 2)); expected > enoughToTell*day.BestAfter(day.Sunrise) {
		factor = min(recent[solar]/expected, 1)
	}
	best, evening := percent, outlook.UseAt(day.Sunset.Add(time.Hour))
	for at := now; at.Before(day.Sunset); at = at.Add(chargeStep) {
		usual := outlook.UseAt(at)
		if now.After(day.Noon()) {
			usual = min(usual, evening)
		}
		use := max(recent[home], usual)
		rate := batteryPower(day.PowerAt(at.Add(chargeStep/2))*factor, use) / 1000 / m.batteryInfo.CapacityKWh
		percent += min(rate, fastestCharge(percent)) * chargeStep.Hours() * 100
		percent = max(percent, m.batteryInfo.FloorPercent)
		if percent >= 99.5 {
			full := at.Add(chargeStep).Round(10 * time.Minute).Format("15:04")
			return advice{text: "full by " + full, short: "full " + full, color: dimColor}, true
		}
		best = max(best, percent)
	}
	if best < m.metrics.BatterySOCPercent+noticeableLevel {
		return advice{}, false
	}
	today := fmt.Sprintf("%.0f%% today", math.Floor(best))
	return advice{text: "reaches " + today, short: today, color: dimColor}, true
}

// fastestCharge is how much of its capacity a battery takes in an hour, which drops towards the end.
//
// shortcut: this was measured on one SBH battery, until the recordings are used to learn it for each.
func fastestCharge(percent float64) float64 {
	return 0.03 + 0.04*(100-percent)
}
