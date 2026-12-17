package output

import (
	"fmt"
	"io"
	"time"

	"github.com/jaseeey/sungrow-tui/internal/sungrow"
)

const rowFormat = "%-25s  %7s  %7s  %9s  %6s  %7s  %7s\n"

// RenderMetricsTableHeader writes the names of the columns.
func RenderMetricsTableHeader(w io.Writer) {
	fmt.Fprintf(w, rowFormat, "Time", "PV W", "Grid W", "Battery W", "SOC %", "Inv W", "Home W")
}

// RenderMetricsRow writes one reading, with a dash for what could not be read.
func RenderMetricsRow(w io.Writer, m sungrow.Metrics) {
	num := func(field, format string, v float64) string {
		return m.Text(field, fmt.Sprintf(format, v))
	}
	fmt.Fprintf(w, rowFormat,
		m.Timestamp.Format(time.RFC3339),
		num("pv_power_w", "%.0f", m.PVPowerW),
		num("grid_power_w", "%.0f", m.GridPowerW),
		num("battery_power_w", "%.0f", m.BatteryPowerW),
		num("battery_soc_percent", "%.1f", m.BatterySOCPercent),
		num("inverter_power_w", "%.0f", m.InverterPowerW),
		num("home_load_w", "%.0f", m.HomeLoadW),
	)
}
