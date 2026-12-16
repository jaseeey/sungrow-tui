package output

import (
	"strings"
	"testing"

	"sungrow-manager/internal/sungrow"
)

func TestRenderMetricsRowMarksMissingValues(t *testing.T) {
	var sb strings.Builder
	RenderMetricsRow(&sb, sungrow.Metrics{HomeLoadW: 2000, Valid: map[string]bool{"home_load_w": true}})
	if got := strings.Join(strings.Fields(sb.String())[1:], " "); got != "— — — — — 2000" {
		t.Errorf("row = %q", got)
	}
}
