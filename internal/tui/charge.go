package tui

import (
	"fmt"
	"math"
	"time"
)

const (
	chargeStep   = 5 * time.Minute
	chargedAt    = 99.5 // percent
	enoughToTell = 0.15 // of the day's best solar, before what the panels make says anything about the rest of the day
)

// chargeOutlook says when the battery should be full, or how far it gets today. The home is taken to go on using what
// it does now, or what it usually uses when that is more. In the afternoon, what usually runs may have been switched
// off, so the evening stands for it.
func (m model) chargeOutlook() (advice, bool) {
	now, outlook, percent := m.lastUpdate, m.forecast.outlook, m.metrics.BatterySOCPercent
	isCharging := m.metrics.Valid["battery_soc_percent"] && m.metrics.BatteryPowerW <= -idleWatts
	if !isCharging || percent >= 100 || m.batteryInfo.CapacityKWh == 0 || m.isBatteryControlled() {
		return advice{}, false
	}
	if m.metrics.GridPowerW >= m.importAlertW {
		return m.gridChargeOutlook()
	}
	recent, isRecentKnown := m.recentPower(now)
	day, isDayKnown := m.forecastOn(now)
	if !isRecentKnown || !isDayKnown || !outlook.HasSolar {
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
		if percent >= chargedAt {
			return fullBy(at.Add(chargeStep)), true
		}
		best = max(best, percent)
	}
	if best < m.metrics.BatterySOCPercent+noticeableLevel {
		return advice{}, false
	}
	today := fmt.Sprintf("%.0f%% today", math.Floor(best))
	return advice{text: "reaches " + today, short: today, color: dimColor}, true
}

// gridChargeOutlook says when the battery is full if it goes on charging as fast as it does. It only charges from the
// grid when it was told to, so neither solar nor the home's use changes that.
func (m model) gridChargeOutlook() (advice, bool) {
	rate := -m.recentDischarge(m.lastUpdate) / 1000 / m.batteryInfo.CapacityKWh
	percent := m.metrics.BatterySOCPercent
	for at := m.lastUpdate; rate > 0 && at.Sub(m.lastUpdate) < 24*time.Hour; at = at.Add(chargeStep) {
		percent += min(rate, fastestCharge(percent)) * chargeStep.Hours() * 100
		if percent >= chargedAt {
			return fullBy(at.Add(chargeStep)), true
		}
	}
	return advice{}, false
}

func fullBy(at time.Time) advice {
	text := at.Round(10 * time.Minute).Format("15:04")
	return advice{text: "full by " + text, short: "full " + text, color: dimColor}
}

// fastestCharge is how much of its capacity a battery takes in an hour, which drops towards the end.
//
// shortcut: this was measured on one SBH battery, until the recordings are used to learn it for each.
func fastestCharge(percent float64) float64 {
	return 0.03 + 0.04*(100-percent)
}
