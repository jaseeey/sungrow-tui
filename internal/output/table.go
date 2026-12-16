package output

import (
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"sungrow-manager/internal/sungrow"
)

func RenderMetricsTableHeader(w io.Writer) {
	fmt.Fprintln(w, "Time\tPV W\tGrid W\tBattery W\tSOC %\tInv W\tHome W")
}

func RenderMetricsRow(w io.Writer, m sungrow.Metrics) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	num := func(field, format string, v float64) string {
		return m.Text(field, fmt.Sprintf(format, v))
	}
	fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
		m.Timestamp.Format(time.RFC3339),
		num("pv_power_w", "%.0f", m.PVPowerW),
		num("grid_power_w", "%.0f", m.GridPowerW),
		num("battery_power_w", "%.0f", m.BatteryPowerW),
		num("battery_soc_percent", "%.1f", m.BatterySOCPercent),
		num("inverter_power_w", "%.0f", m.InverterPowerW),
		num("home_load_w", "%.0f", m.HomeLoadW),
	)
	_ = tw.Flush()
}
