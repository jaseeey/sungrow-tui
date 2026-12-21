package tui

import (
	"fmt"
	"math"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/jaseeey/sungrow-tui/internal/sungrow"
)

const (
	importAlertAfter = 30 * time.Second // so that a short burst does not raise a warning
	outlookAverage   = 2 * time.Minute  // the battery's use is averaged over this to say how long it lasts
	batteryInfoRetry = time.Minute
)

// advice is the text under a node's power. Its frame takes the color of the text when it is a warning.
type advice struct {
	text, short string // short is for boxes that show it beside the power
	color       lipgloss.Color
	isWarning   bool
}

func (m model) adviceFor(n node, v nodeView) advice {
	state := m.stateText(v)
	a := advice{text: state, short: state, color: dimColor}
	switch n {
	case solar:
		if watts, percent, isKnown := m.spareSolar(); isKnown {
			a.text, a.short = "none spare", "none spare"
			if watts > 0 {
				a.text, a.color = formatPower(watts)+" spare", textColor
				a.short = fmt.Sprintf("%s (%.0f%%)", a.text, percent)
				break
			}
		}
		if text, isKnown := m.sunText(m.lastUpdate); isKnown && state != "" {
			a.text, a.short = text, text
		}
	case battery:
		if outlook, isKnown := m.batteryOutlook(); isKnown {
			return outlook
		}
		if outlook, isKnown := m.chargeOutlook(); isKnown {
			return outlook
		}
	case grid:
		if m.isImportHigh() {
			a.color, a.isWarning = errorColor, true
		}
	}
	return a
}

// spareSolar is the solar power the home is not using: what is exported or charging the battery. Solar that the
// inverter holds back, such as for an export limit, is not reported and not included.
func (m model) spareSolar() (watts, percent float64, isKnown bool) {
	d := m.metrics
	hasBattery := d.Valid["battery_power_w"] || d.Valid["battery_soc_percent"]
	isRead := d.Valid["pv_power_w"] && d.Valid["grid_power_w"] && (!hasBattery || d.Valid["battery_power_w"])
	if !isRead || d.PVPowerW < idleWatts {
		return 0, 0, false
	}
	watts = min(-d.GridPowerW-d.BatteryPowerW, d.PVPowerW)
	if watts < idleWatts {
		return 0, 0, true
	}
	return watts, watts / d.PVPowerW * 100, true
}

// isImportHigh reports whether the home has been drawing on the grid for a while. The battery only charges from the
// grid when it was told to, so that does not count.
func (m model) isImportHigh() bool {
	maxGap := max(importAlertAfter, m.staleAfter())
	var newest, later time.Time
	for i := len(m.history) - 1; i >= 0; i-- {
		s := m.history[i]
		if math.IsNaN(s.watts[grid]) {
			continue // a failed read says nothing either way
		}
		if newest.IsZero() {
			newest, later = s.at, s.at
		}
		if later.Sub(s.at) > maxGap || s.watts[grid] < m.importAlertW || s.watts[battery] <= -idleWatts {
			return false
		}
		if newest.Sub(s.at) >= importAlertAfter {
			return true
		}
		later = s.at
	}
	return false
}

// batteryOutlook says how long the battery lasts at its recent rate. Running out before solar runs the home again
// is a warning, unless solar can still make up for it today.
func (m model) batteryOutlook() (advice, bool) {
	d, now := m.metrics, m.lastUpdate
	watts := m.recentDischarge(now)
	usable := m.batteryInfo.UsableKWh(d.BatterySOCPercent)
	isDischarging := d.BatteryPowerW >= idleWatts && watts >= idleWatts
	if !d.Valid["battery_soc_percent"] || !isDischarging || usable == 0 || m.isBatteryControlled() {
		return advice{}, false
	}
	hours := usable * 1000 / watts
	returns, _ := m.solarReturns(now)
	if hours >= returns.Sub(now).Hours() {
		return advice{"lasts past " + returns.Format("15:04"), m.stateText(m.nodes()[battery]), dimColor, false}, true
	}
	left := time.Duration(hours * float64(time.Hour))
	a := advice{text: fmt.Sprintf("lasts %.0f min", left.Minutes()), color: dimColor}
	a.short = fmt.Sprintf("%.0f min left", left.Minutes())
	if left >= time.Hour {
		end := now.Add(left).Round(10 * time.Minute).Format("15:04") // rounded, so that it does not keep changing
		a.text, a.short = "lasts until "+end, "until "+end
	}
	if m.isToday(returns, now) || !m.isSolarAhead(now) {
		a.color, a.isWarning = solarColor, true
	}
	return a, true
}

// recentDischarge is the battery's average power lately, leaving out when it was following a command.
func (m model) recentDischarge(now time.Time) float64 {
	var total, count float64
	for i := len(m.history) - 1; i >= 0 && now.Sub(m.history[i].at) <= outlookAverage; i-- {
		if watts := m.history[i].watts[battery]; !math.IsNaN(watts) && m.history[i].at.After(m.lastControlled) {
			total += watts
			count++
		}
	}
	return total / max(count, 1)
}

// isBatteryControlled reports whether the battery is following a command, so its rate says nothing about the home.
func (m model) isBatteryControlled() bool {
	b := m.battery
	return b.isKnown && (b.status.Session != nil || !b.status.Setting.IsSelfConsumption())
}

// nextTimeOfDay is the first moment after now with the hour and minute of at.
func nextTimeOfDay(now, at time.Time) time.Time {
	next := time.Date(now.Year(), now.Month(), now.Day(), at.Hour(), at.Minute(), 0, 0, now.Location())
	if !next.After(now) {
		next = time.Date(now.Year(), now.Month(), now.Day()+1, at.Hour(), at.Minute(), 0, 0, now.Location())
	}
	return next
}

type batteryInfoMsg struct {
	battery sungrow.Battery
	err     error
}

// readBatteryInfo reads the battery's size once, trying again now and then when it fails.
func (m model) readBatteryInfo() (model, tea.Cmd) {
	isDue := time.Since(m.batteryInfoTried) >= batteryInfoRetry
	if m.reader == nil || m.batteryInfo != (sungrow.Battery{}) || !isDue || !m.metrics.Valid["battery_soc_percent"] {
		return m, nil
	}
	m.batteryInfoTried = time.Now()
	reader := m.reader
	return m, func() tea.Msg {
		info, err := reader.ReadBattery()
		return batteryInfoMsg{info, err}
	}
}
