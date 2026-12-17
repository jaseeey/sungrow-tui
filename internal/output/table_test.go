package output

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jaseeey/sungrow-tui/internal/sungrow"
)

func TestRenderMetricsRowMarksMissingValues(t *testing.T) {
	var sb strings.Builder
	RenderMetricsRow(&sb, sungrow.Metrics{HomeLoadW: 2000, Valid: map[string]bool{"home_load_w": true}})
	if got := strings.Join(strings.Fields(sb.String())[1:], " "); got != "— — — — — 2000" {
		t.Errorf("row = %q, want dashes and then 2000", got)
	}
}

func TestTableLinesUp(t *testing.T) {
	var sb strings.Builder
	RenderMetricsTableHeader(&sb)
	RenderMetricsRow(&sb, sungrow.Metrics{Timestamp: time.Now()})
	RenderMetricsRow(&sb, sungrow.Metrics{
		Timestamp: time.Now().UTC(),
		PVPowerW:  -12345,
		Valid:     map[string]bool{"pv_power_w": true},
	})
	lines := strings.Split(strings.TrimSuffix(sb.String(), "\n"), "\n")
	for _, line := range lines {
		if got, want := utf8.RuneCountInString(line), len(lines[0]); got != want {
			t.Errorf("a line is %d wide, want %d as the header:\n%s", got, want, sb.String())
		}
	}
}
