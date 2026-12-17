package tui

import (
	"fmt"
	"strings"
)

const (
	darkShare         = 0.1 // of full sun, below which the share of it says little
	fullSunW          = 1000.0
	limitMargin       = 100.0 // W that the output can stay below a limit that holds it back
	nearlyAll         = 0.98
	nearlyFullPercent = 95 // from which a battery charges ever slower
)

func (m model) panelLines() []labeled {
	size := m.forecast.outlook.PanelsKW
	if size == 0 {
		return nil
	}
	share := m.panelsText()
	if share == "" {
		share = fmt.Sprintf("%.4g kW", size)
	}
	var parts []string
	if percent, isKnown := m.panelsNow(); isKnown {
		parts = append(parts, fmt.Sprintf("%.0f%% now", percent))
	}
	if percent, isKnown := m.panelsToday(); isKnown {
		parts = append(parts, fmt.Sprintf("%.0f%% today", percent))
	}
	efficiency := "—"
	if len(parts) > 0 {
		efficiency = strings.Join(parts, ", ") + ", for the sunlight"
	}
	return []labeled{{"Panels", share}, {"Panel efficiency", efficiency}}
}

// panelsText is how much of their size the panels make, or empty when that is not known or they make nothing.
func (m model) panelsText() string {
	size, watts := m.forecast.outlook.PanelsKW, m.metrics.PVPowerW
	if size == 0 || !m.metrics.Valid["pv_power_w"] || watts < idleWatts {
		return ""
	}
	share := fmt.Sprintf("%.0f%%", watts/1000/size*100)
	if _, hasSun := m.panelsNow(); hasSun && m.isSolarHeldBack() {
		return share + " · held back"
	}
	return fmt.Sprintf("%s of %.4g kW", share, size)
}

// panelsNow is what the panels make as a percentage of what their size should give in the sunlight there is.
func (m model) panelsNow() (percent float64, isKnown bool) {
	day, hasForecast := m.forecastOn(m.lastUpdate)
	rated, size := day.RatedAt(m.lastUpdate), m.forecast.outlook.PanelsKW
	if !hasForecast || size == 0 || rated < darkShare*fullSunW*size || !m.metrics.Valid["pv_power_w"] {
		return 0, false
	}
	return m.metrics.PVPowerW / rated * 100, true
}

// isSolarHeldBack reports whether the inverter makes less than the panels could, as nothing can take more.
func (m model) isSolarHeldBack() bool {
	d := m.metrics
	isCharging, isDischarging := d.BatteryPowerW <= -idleWatts, d.BatteryPowerW >= idleWatts
	if isDischarging {
		return false
	}
	margin := max(limitMargin, d.ExportLimitW*(1-nearlyAll))
	isAtLimit := d.Valid["export_limit_w"] && d.Valid["export_power_w"] && d.ExportPowerW >= d.ExportLimitW-margin
	isNearlyFull := d.Valid["battery_soc_percent"] && d.BatterySOCPercent >= nearlyFullPercent
	if isAtLimit && (d.ExportLimitW > margin || !isCharging || isNearlyFull) { // or the battery may take it all
		return true
	}
	isKnown := d.Valid["inverter_rated_w"] && d.Valid["inverter_power_w"]
	return isKnown && !isCharging && d.InverterPowerW >= d.InverterRatedW*nearlyAll
}

// panelsToday is the same for the day so far, once there has been enough sunlight.
func (m model) panelsToday() (percent float64, isKnown bool) {
	day, hasForecast := m.forecastOn(m.lastUpdate)
	rated, size := day.RatedBefore(m.lastUpdate), m.forecast.outlook.PanelsKW
	if !hasForecast || size == 0 || rated < size/2 || !m.metrics.Valid["pv_today_kwh"] {
		return 0, false
	}
	return m.metrics.PVTodayKWh / rated * 100, true
}
