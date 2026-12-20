package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/jaseeey/sungrow-tui/internal/config"
	"github.com/jaseeey/sungrow-tui/internal/sungrow"
)

func TestArrowsMoveWithThePower(t *testing.T) {
	inward, outward, still := 1, -1, 0
	for _, tc := range []struct {
		name    string
		metrics sungrow.Metrics
		want    [nodeCount]int // solar, battery, grid, home
	}{
		{"charging and exporting", flowMetrics(8000, 2000, 1000, -5000), [nodeCount]int{inward, outward, outward, outward}},
		{"night on battery", flowMetrics(0, 1500, 0, 1500), [nodeCount]int{still, inward, still, outward}},
		{"night on grid", flowMetrics(0, 1500, -1500, 0), [nodeCount]int{still, still, inward, outward}},
		{"battery to grid", flowMetrics(0, 1000, 4000, 5000), [nodeCount]int{still, inward, outward, outward}},
		{"grid to battery", flowMetrics(0, 1000, -5000, -4000), [nodeCount]int{still, outward, inward, outward}},
		{"meter noise", flowMetrics(10, 20, -20, 30), [nodeCount]int{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for n := range nodeCount {
				m := showing(tc.metrics)
				before := arrows(m, n)
				m.phase[n] = 1
				after := arrows(m, n)
				if tc.want[n] == still {
					if len(before)+len(after) != 0 {
						t.Errorf("node %d should be still, got %v then %v", n, before, after)
					}
					continue
				}
				gap := arrowGap(n)
				if len(before) == 0 || len(after) == 0 {
					t.Fatalf("node %d has no arrows", n)
				}
				if moved := (after[0] - before[0] + gap) % gap; moved != (tc.want[n]+gap)%gap {
					t.Errorf("node %d moved %d of %d, want %d", n, moved, gap, tc.want[n])
				}
			}
		})
	}
}

func TestArrowsPointWithThePower(t *testing.T) {
	for _, tc := range []struct {
		name    string
		metrics sungrow.Metrics
		want    map[node]rune
	}{
		{"battery to grid", flowMetrics(0, 1000, 4000, 5000), map[node]rune{battery: '▶', grid: '▶', home: '▼'}},
		{"solar and grid to battery", flowMetrics(2000, 1000, -3000, -4000), map[node]rune{solar: '▼', battery: '◀', grid: '◀'}},
	} {
		m := showing(tc.metrics)
		rows := strings.Split(m.View(), "\n")
		for n, want := range tc.want {
			p := m.layout().linePath(n)[arrows(m, n)[0]]
			if got := []rune(rows[p.y])[p.x]; got != want {
				t.Errorf("%s: node %d shows %q, want %q", tc.name, n, got, want)
			}
		}
	}
}

func TestMorePowerMovesFaster(t *testing.T) {
	m := showing(flowMetrics(8000, 2000, 1000, -5000))
	next, cmd := m.Update(frameMsg{})
	got := next.(model).phase
	if cmd == nil {
		t.Error("the next frame was not scheduled")
	}
	if !(got[battery] > got[grid] && got[grid] > 0) {
		t.Errorf("phase after one frame = %v, want the battery faster than the grid", got)
	}
}

func TestPauseStopsTheArrows(t *testing.T) {
	m := press(showing(flowMetrics(8000, 2000, 1000, -5000)), "a")
	next, cmd := m.Update(frameMsg{})
	if next.(model).phase != m.phase {
		t.Error("arrows moved while paused")
	}
	if cmd == nil {
		t.Error("frames must keep coming so that the animation can resume")
	}
	next, _ = press(m, "a").Update(frameMsg{})
	if next.(model).phase == m.phase {
		t.Error("arrows did not resume")
	}
}

func TestViewShowsReadings(t *testing.T) {
	view := showing(flowMetrics(8000, 2000, 850, -5000)).View()
	for _, want := range []string{"live", "8.0 kW", "2.0 kW", "5.0 kW charging", "━━━━━━━━━━━━────  76%", "850 W", "exporting"} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q in:\n%s", want, view)
		}
	}
}

func TestViewShowsTodaysEnergy(t *testing.T) {
	metrics := flowMetrics(8000, 2000, 1000, -5000)
	metrics.PVTodayKWh, metrics.Valid["pv_today_kwh"] = 41.2, true
	m := showing(metrics)
	rows := strings.Split(m.View(), "\n")
	got := strings.Fields(rows[m.layout().totalsTop()+m.layout().totalsHeight/2])
	if strings.Join(got, " ") != "│ 41.2 kWh │ — │ — │ — │ — │ — │" {
		t.Errorf("today's row = %v, want solar and then dashes", got)
	}
}

func TestMissingReadingsAreNotShownAsZero(t *testing.T) {
	next, _ := newModel(Source{}, config.Default()).Update(metricsMsg{err: errors.New("inverter offline")})
	for _, m := range []model{next.(model), press(next.(model), "d"), showing(sungrow.Metrics{})} {
		view := m.View()
		if strings.Contains(view, "0 W") || strings.Contains(view, "0.0") || strings.Contains(view, "0%") ||
			strings.Contains(view, "idle") || strings.Contains(view, "▶─") {
			t.Errorf("a missing reading is shown as a value:\n%s", view)
		}
	}
	if view := next.View(); !strings.Contains(view, "inverter offline") || !strings.Contains(view, "○ offline") {
		t.Errorf("want the error and ○ offline:\n%s", view)
	}
}

func TestFailedReadFreezesLastMetrics(t *testing.T) {
	m := showing(flowMetrics(8000, 2000, 1000, -5000))
	next, _ := m.Update(metricsMsg{err: errors.New("inverter offline")})
	got := next.(model)
	if got.metrics.PVPowerW != 8000 || got.lastUpdate != m.lastUpdate {
		t.Errorf("failed read changed the last good metrics: %+v", got.metrics)
	}
	if want := "○ offline  last reading " + m.lastUpdate.Format("15:04:05"); !strings.Contains(got.View(), want) {
		t.Errorf("missing %q in:\n%s", want, got.View())
	}
	if moved, _ := got.Update(frameMsg{}); moved.(model).phase != got.phase {
		t.Error("arrows moved while offline")
	}
}

func TestOldReadingIsNotLive(t *testing.T) {
	m := showing(flowMetrics(8000, 2000, 1000, -5000))
	m.lastUpdate = time.Now().Add(-time.Minute)
	if view := m.View(); !strings.Contains(view, "○ offline") {
		t.Errorf("a minute-old reading is shown as live:\n%s", view)
	}
}

func TestSlowReadsStayLive(t *testing.T) {
	next, _ := newModel(Source{}, config.Default()).Update(metricsMsg{m: flowMetrics(8000, 2000, 1000, -5000), took: 25 * time.Second})
	m := next.(model)
	m.lastUpdate = time.Now().Add(-27 * time.Second)
	if !m.isLive() {
		t.Error("offline while the next slow read is still on time")
	}
	m.lastUpdate = time.Now().Add(-38 * time.Second)
	if m.isLive() {
		t.Error("still live after the next read is overdue")
	}
}

func TestGoodReadRecoversFromFailure(t *testing.T) {
	next, _ := newModel(Source{}, config.Default()).Update(metricsMsg{err: errors.New("inverter offline")})
	next, _ = next.Update(metricsMsg{m: flowMetrics(8000, 2000, 1000, -5000)})
	if view := next.View(); !strings.Contains(view, "● live") || strings.Contains(view, "inverter offline") {
		t.Errorf("want ● live and no error:\n%s", view)
	}
}

func TestOfflineDiagramIsDimmed(t *testing.T) {
	m := showing(flowMetrics(8000, 2000, 1000, -5000))
	l := m.layout()
	corner := l.corner(solar)
	for _, want := range []bool{false, true} {
		c := newCanvas(l.width, l.height)
		m.drawNode(c, l, solar, m.nodes()[solar])
		m.drawToday(c, l)
		for _, row := range [][]cell{c[corner.y], c[corner.y+1], c[l.totalsTop()+l.totalsHeight/2][1 : l.width-1]} {
			isDimmed := true
			for _, at := range row {
				isDimmed = isDimmed && (at.r == ' ' || at.r == '│' || at.color == dimColor)
			}
			if isDimmed != want {
				t.Errorf("dimmed = %v, want %v: %v", isDimmed, want, row)
			}
		}
		m.lastErr = errors.New("inverter offline")
	}
}

func TestDiagramFillsAnyWindow(t *testing.T) {
	metrics := flowMetrics(12300, 12300, -12300, 12300)
	for width := flowMinWidth; width <= 240; width += 7 {
		for height := flowMinHeight; height <= 80; height += 3 {
			next, _ := showing(metrics).Update(tea.WindowSizeMsg{Width: width, Height: height})
			m := next.(model)
			m.isPaused = true
			view := m.View()
			rows := strings.Split(view, "\n")
			l := m.layout()
			if lipgloss.Width(view) != width || len(rows) != height {
				t.Fatalf("%dx%d: view is %dx%d", width, height, lipgloss.Width(view), len(rows))
			}
			for _, corner := range []string{"╭", "╮", "╰", "╯"} {
				want := 6 // the toolbar, four nodes and today's totals
				if l.isRoomy() {
					want++ // the inverter
				}
				if l.graphHeight > 0 {
					want++
				}
				for _, icon := range append(nodeIcons[:], inverterIcon) {
					if l.hasIcons() && (&icon[0] != &inverterIcon[0] || 2*l.hubReach.x+1 == l.boxWidth) {
						want += strings.Count(strings.Join(icon, ""), corner)
					}
				}
				if strings.Count(view, corner) != want {
					t.Fatalf("%dx%d: boxes overlap:\n%s", width, height, view)
				}
			}
			for _, want := range []string{"discharging", "Discharged", "Exported", "q quit"} {
				if !strings.Contains(view, want) {
					t.Fatalf("%dx%d: %q is cut off:\n%s", width, height, want, view)
				}
			}
			for n, edge := range map[node]point{solar: {0, -1}, home: {0, 1}, battery: {-1, 0}, grid: {1, 0}} {
				path := l.linePath(n)
				outer, inner := path[0], path[len(path)-1]
				if r := []rune(rows[outer.y+edge.y])[outer.x+edge.x]; !strings.ContainsRune("│─", r) {
					t.Fatalf("%dx%d: line %d does not touch its box:\n%s", width, height, n, view)
				}
				if !l.isHub(point{inner.x - edge.x, inner.y - edge.y}) {
					t.Fatalf("%dx%d: line %d does not reach the inverter:\n%s", width, height, n, view)
				}
			}
		}
	}
}

func TestRoomyWindowShowsLargeNumbers(t *testing.T) {
	metrics := flowMetrics(12840, 6700, 5700, 0)
	metrics.InverterPowerW, metrics.Valid["inverter_power_w"] = 12390, true
	next, _ := showing(metrics).Update(tea.WindowSizeMsg{Width: 120, Height: 45})
	view := next.View()
	for _, want := range []string{"╺┓ ╺━┓ ┏━┓", " ┃ ┏━┛ ┣━┫", " ╹ ┗━╸.┗━┛ kW", "─ Inverter ─", "12.4 kW"} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q in:\n%s", want, view)
		}
	}
}

func TestRoomyBoxesHaveSpaceAboveTheBottom(t *testing.T) {
	for _, height := range []int{45, 92} {
		next, _ := showing(flowMetrics(12840, 6700, 5700, -400)).Update(tea.WindowSizeMsg{Width: 120, Height: height})
		m := next.(model)
		l := m.layout()
		rows := strings.Split(m.View(), "\n")
		isBlank := func(n node, row int) bool {
			corner := l.corner(n)
			inside := []rune(rows[corner.y+row])[corner.x+2+iconWidth : corner.x+l.boxWidth-1]
			return strings.TrimSpace(string(inside)) == ""
		}
		for n, v := range m.nodes() {
			if !isBlank(node(n), l.boxHeight-2) {
				t.Errorf("height %d: %s has text against its bottom border", height, v.title)
			}
		}
		for _, n := range []node{battery, grid} {
			if height == 92 && !(isBlank(n, 2) && !isBlank(n, 3) && isBlank(n, 6) && !isBlank(n, 7)) {
				t.Errorf("box %d does not line up with the others in a tall window", n)
			}
		}
	}
}

func TestChargeBarColors(t *testing.T) {
	for percent, want := range map[float64]lipgloss.Color{76: batteryColor, 21: batteryColor, 20: errorColor} {
		metrics := flowMetrics(0, 0, 0, 0)
		metrics.BatterySOCPercent = percent
		c := newCanvas(30, 1)
		showing(metrics).drawCharge(c, point{}, 30)
		if c[0][0] != (cell{'━', want}) || c[0][24] != (cell{'─', dimColor}) {
			t.Errorf("%v%% bar runs from %v to %v, want %v and then dim", percent, c[0][0], c[0][24], want)
		}
	}
}

func TestInverterBoxMatchesTheOthers(t *testing.T) {
	metrics := flowMetrics(12840, 6700, 5700, 0)
	metrics.InverterPowerW, metrics.Valid["inverter_power_w"] = 12390, true
	metrics.InverterLossW, metrics.Valid["inverter_loss_w"] = 450, true
	next, _ := showing(metrics).Update(tea.WindowSizeMsg{Width: 252, Height: 92})
	l := next.(model).layout()
	if 2*l.hubReach.x+1 != l.boxWidth || 2*l.hubReach.y+1 != l.boxHeight {
		t.Errorf("inverter reaches %v from its middle, other boxes are %dx%d", l.hubReach, l.boxWidth, l.boxHeight)
	}
	if view := next.View(); !strings.Contains(view, "loss 450 W") {
		t.Errorf("no loss in:\n%s", view)
	}
	for _, size := range []point{{84, 92}, {252, 45}} {
		if small := layoutFor(size.x, size.y); small.hubReach.y != 1 {
			t.Errorf("a %v window has no room for a full inverter box: %+v", size, small)
		}
	}
}

func TestLargeNumbersCoverEveryPower(t *testing.T) {
	for _, text := range []string{"0 W", "999 W", "12.3 kW", "45.6 kW", "78.9 kW", "-12.3 kW", "—"} {
		rows := largeText(text)
		for _, row := range rows {
			if lipgloss.Width(row) != lipgloss.Width(rows[0]) || lipgloss.Width(row) > boxTextWidth {
				t.Errorf("%q has uneven or wide rows: %q", text, rows)
			}
		}
	}
}

func TestLinesAreColoredOnlyWhenPowerFlows(t *testing.T) {
	m := showing(flowMetrics(8000, 2000, 6000, 0))
	l := m.layout()
	c := newCanvas(l.width, l.height)
	for n, v := range m.nodes() {
		m.drawLine(c, l, node(n), m.nodes())
		want := solarColor // the only source
		if node(n) == battery {
			want = dimColor
		}
		for _, p := range l.linePath(node(n)) {
			if got := c[p.y][p.x].color; got != want {
				t.Errorf("%s line at %v has color %q, want %q", v.title, p, got, want)
			}
		}
	}
}

func TestLinesEndInWindowsOfAnySize(t *testing.T) {
	for width := range 260 {
		for height := range 110 {
			l := layoutFor(width, height)
			for n := range nodeCount {
				if got := len(l.linePath(n)); got > max(width, height) {
					t.Fatalf("%dx%d: line %d has %d cells", width, height, n, got)
				}
			}
		}
	}
}

func TestDiagramGrowsWithTheWindow(t *testing.T) {
	small, large := layoutFor(80, 24), layoutFor(252, 92)
	if large.boxWidth <= small.boxWidth || large.boxHeight <= small.boxHeight ||
		len(large.linePath(battery)) <= len(small.linePath(battery)) ||
		len(large.linePath(solar)) <= len(small.linePath(solar)) {
		t.Errorf("small %+v, large %+v, want larger boxes and longer lines", small, large)
	}
}

func TestPhaseWrapsWithoutAJump(t *testing.T) {
	for n := range nodeCount {
		if phaseCycle%(patternLength*arrowGap(n)) != 0 {
			t.Errorf("phase cycle %d does not fit a pattern of %d arrows %d apart", phaseCycle, patternLength, arrowGap(n))
		}
	}
}

func TestIdleThreshold(t *testing.T) {
	m := showing(flowMetrics(49, 50, 0, 0))
	if len(arrows(m, solar)) != 0 || len(arrows(m, home)) == 0 {
		t.Errorf("49 W arrows %v, 50 W arrows %v, want none and some", arrows(m, solar), arrows(m, home))
	}
}

// arrows returns the positions along a line, counted from its outer end, that hold an arrow.
func arrows(m model, n node) []int {
	rows := strings.Split(m.View(), "\n")
	var found []int
	for i, p := range m.layout().linePath(n) {
		row := []rune(rows[p.y])
		if p.x < len(row) && strings.ContainsRune("▶◀▲▼", row[p.x]) {
			found = append(found, i)
		}
	}
	return found
}

func TestOutOfRangeBatteryLevel(t *testing.T) {
	metrics := flowMetrics(0, 0, 0, 0)
	metrics.BatterySOCPercent = 6000
	if view := showing(metrics).View(); !strings.Contains(view, "━━━━━━━━━━━━━━━━ 100%") {
		t.Errorf("want a full bar at 100%%:\n%s", view)
	}
}

func TestLongErrorsAreReadable(t *testing.T) {
	long := strings.Repeat("cannot connect ", 10) + "refused"
	next, _ := newModel(Source{}, config.Default()).Update(metricsMsg{err: errors.New(long)})
	if view := next.View(); !strings.Contains(view, "…") {
		t.Errorf("nothing shows that the error is cut off:\n%s", view)
	}
	if view := press(next.(model), "d").View(); !strings.Contains(view, "refused") {
		t.Errorf("details do not show the whole error:\n%s", view)
	}
}

func TestDetailsView(t *testing.T) {
	metrics := flowMetrics(8000, 2000, 1000, -5000)
	metrics.MPPT1VoltageV, metrics.Valid["mppt1_voltage_v"] = 401.5, true
	metrics.InverterLossW, metrics.Valid["inverter_loss_w"] = 450, true
	metrics.Notes = []string{"inverter power read failed: timeout"}
	m := press(showing(metrics), "d")
	for _, want := range []string{"401.5 V", "String 3", "Inverter loss     450 W", "inverter power read failed"} {
		if !strings.Contains(m.View(), want) {
			t.Errorf("missing %q in:\n%s", want, m.View())
		}
	}
	if view := press(m, "d").View(); strings.Contains(view, "401.5 V") {
		t.Error("second d should return to the diagram")
	}
}

func TestDetailsCompareTheVersions(t *testing.T) {
	for _, c := range []struct {
		own, daemon string
		hasAnswered bool
		want        string
	}{
		{"v0.2.0", "", false, "v0.2.0"},
		{"v0.2.0", "v0.2.0", true, "v0.2.0, the daemon too"},
		{"v0.2.0", "v0.1.0", true, "v0.2.0, the daemon v0.1.0"},
		{"v0.2.0", "", true, "v0.2.0, the daemon older"},
		{"v0.2.1-0.20261219014657-4fded9840ace", "v0.2.0", true, "source 4fded98, the daemon v0.2.0"},
	} {
		if got := versionText(c.own, c.daemon, c.hasAnswered); got != c.want {
			t.Errorf("versionText(%q, %q, %v) = %q, want %q", c.own, c.daemon, c.hasAnswered, got, c.want)
		}
	}
	m := press(showing(flowMetrics(8000, 2000, 1000, -5000)), "d")
	m.daemonVersion = func() (string, bool) { return "v0.1.0", true }
	if view := m.View(); !strings.Contains(view, "the daemon v0.1.0") {
		t.Errorf("the daemon's version is missing:\n%s", view)
	}
}

func TestViewFitsTheTerminal(t *testing.T) {
	metrics := flowMetrics(12300, 12300, -12300, 12300)
	metrics.Notes = []string{strings.Repeat("a long failure ", 20)}
	cfg := config.Default()
	cfg.Host = strings.Repeat("inverter.", 12)
	for _, size := range []tea.WindowSizeMsg{
		{Width: 80, Height: 24},
		{Width: 77, Height: 23},
		{Width: 77, Height: 22},
		{Width: 76, Height: 23},
		{Width: 50, Height: 12},
	} {
		for _, key := range []string{"", "d"} {
			next, _ := newModel(Source{}, cfg).Update(metricsMsg{m: metrics})
			next, _ = next.Update(size)
			view := press(next.(model), key).View()
			if lipgloss.Width(view) > size.Width || lipgloss.Height(view) > size.Height {
				t.Errorf("%dx%d view for %dx%d terminal:\n%s",
					lipgloss.Width(view), lipgloss.Height(view), size.Width, size.Height, view)
			}
			if !strings.Contains(view, "q quit") {
				t.Errorf("keys are cut off at %dx%d:\n%s", size.Width, size.Height, view)
			}
			if key == "" && !strings.Contains(view, "12.3 kW discharging") {
				t.Errorf("battery power is cut off at %dx%d:\n%s", size.Width, size.Height, view)
			}
		}
	}
}

func press(m model, key string) model {
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
	return next.(model)
}

func TestFormatPower(t *testing.T) {
	for watts, want := range map[float64]string{-5000: "-5.0 kW", -20: "-20 W", 999: "999 W", 1500: "1.5 kW"} {
		if got := formatPower(watts); got != want {
			t.Errorf("formatPower(%v) = %q, want %q", watts, got, want)
		}
	}
}

func TestPollsDoNotOverlap(t *testing.T) {
	var m tea.Model = newModel(Source{}, config.Default())
	refresh := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")}
	if _, cmd := m.Update(refresh); cmd != nil {
		t.Error("refresh started a second read while the first was running")
	}
	m, cmd := m.Update(tickMsg(time.Now()))
	if cmd == nil {
		t.Error("a tick during a read must still schedule the next tick")
	}
	m, _ = m.Update(metricsMsg{})
	m, cmd = m.Update(refresh)
	if cmd == nil {
		t.Error("refresh should read once the previous read has finished")
	}
	if _, cmd := m.Update(refresh); cmd != nil {
		t.Error("second refresh overlapped the first")
	}
}

func TestTodayCellsArePaddedWhenThereIsRoom(t *testing.T) {
	for height, want := range map[int]int{24: 4, paddedHeight - 1: 4, paddedHeight: 6, 92: 6} {
		next, _ := showing(flowMetrics(12840, 6700, 5700, -400)).Update(tea.WindowSizeMsg{Width: 120, Height: height})
		m := next.(model)
		l := m.layout()
		if l.totalsHeight != want {
			t.Errorf("height %d: totals have %d rows, want %d", height, l.totalsHeight, want)
		}
		rows := strings.Split(m.View(), "\n")[l.totalsTop() : l.totalsTop()+l.totalsHeight]
		for _, row := range []int{1, l.totalsHeight - 2} {
			if isBlank := strings.Trim(rows[row], "│ ") == ""; isBlank != (want == 6) {
				t.Errorf("height %d: row %d is %q", height, row, rows[row])
			}
		}
	}
}

func TestFramesStayInTheBackground(t *testing.T) {
	next, _ := showing(flowMetrics(8000, 2000, 1000, -5000)).Update(tea.WindowSizeMsg{Width: 120, Height: 60})
	m := next.(model)
	l := m.layout()
	c := newCanvas(l.width, l.height)
	m.drawNode(c, l, solar, m.nodes()[solar])
	corner := l.corner(solar)
	if frame, title := c[corner.y][corner.x], c[corner.y][corner.x+3]; frame.color != dimColor || title.color != solarColor {
		t.Errorf("frame %v, title %v, want a dim frame and a solar title", frame, title)
	}
}

func TestGraphIsBoxed(t *testing.T) {
	for _, width := range []int{flowMinWidth, 120, 252} {
		next, _ := showing(flowMetrics(8000, 2000, 1000, -5000)).Update(tea.WindowSizeMsg{Width: width, Height: graphMinWindowHeight})
		m := next.(model).record()
		l := m.layout()
		rows := strings.Split(m.View(), "\n")
		top, bottom := rows[l.totalsTop()+l.totalsHeight+1], rows[l.height-l.bottom-1]
		if !strings.HasPrefix(top, "╭─ Last 10 minutes ─") || !strings.HasPrefix(bottom, "╰──") || !strings.HasSuffix(bottom, "╯") {
			t.Errorf("width %d, want the title at the top and a whole border:\n%s\n%s", width, top, bottom)
		}
	}
}

func showing(metrics sungrow.Metrics) model {
	next, _ := newModel(Source{}, config.Default()).Update(metricsMsg{m: metrics})
	return next.(model)
}

func flowMetrics(pv, load, export, battery float64) sungrow.Metrics {
	return sungrow.Metrics{
		PVPowerW: pv, HomeLoadW: load, ExportPowerW: export, GridPowerW: -export, BatteryPowerW: battery,
		BatterySOCPercent: 75.6,
		Valid: map[string]bool{"pv_power_w": true, "home_load_w": true, "export_power_w": true, "grid_power_w": true,
			"battery_power_w": true, "battery_soc_percent": true},
	}
}

func TestToolbarSitsAboveTheTotals(t *testing.T) {
	for _, size := range [][2]int{{77, 23}, {100, 35}, {140, 50}, {200, 70}} {
		m := showing(flowMetrics(8000, 2000, 1000, -5000))
		m.width, m.height = size[0], size[1]
		rows := strings.Split(m.View(), "\n")
		today := slices.IndexFunc(rows, func(row string) bool { return strings.Contains(row, "─ Today ─") })
		height := toolbarHeight
		if size[1] >= paddedHeight {
			height = 5 // with a blank row above and below the text
		}
		if today < height || !strings.Contains(rows[today-height], "─ Sungrow") ||
			!strings.Contains(rows[today-height/2-1], "● live") {
			t.Errorf("%v: the toolbar is not right above the totals:\n%s", size, m.View())
		}
		if !strings.Contains(rows[0], "─ Solar ─") {
			t.Errorf("%v: the diagram does not start at the top:\n%s", size, m.View())
		}
	}
}
