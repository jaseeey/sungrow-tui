package sungrow

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"testing"

	"sungrow-manager/internal/modbus"
)

// fakeInverter serves registers keyed by their documented 1-based number.
type fakeInverter struct {
	input   map[uint16]uint16
	holding map[uint16]uint16
	err     error
	reads   int
}

func (f *fakeInverter) ReadInput(addr, qty uint16) ([]byte, error) {
	return f.read(f.input, addr, qty)
}

func (f *fakeInverter) ReadHolding(addr, qty uint16) ([]byte, error) {
	return f.read(f.holding, addr, qty)
}

func (f *fakeInverter) Close() error { return nil }

func (f *fakeInverter) read(regs map[uint16]uint16, addr, qty uint16) ([]byte, error) {
	f.reads++
	if f.err != nil {
		return nil, f.err
	}
	var b []byte
	for reg := addr + 1; reg <= addr+qty; reg++ {
		v, ok := regs[reg]
		if !ok {
			return nil, errors.New("illegal data address")
		}
		b = binary.BigEndian.AppendUint16(b, v)
	}
	return b, nil
}

// put32 stores a 32-bit value the way Sungrow does: low word first.
func (f *fakeInverter) put32(reg uint16, v int32) {
	f.input[reg] = uint16(uint32(v))
	f.input[reg+1] = uint16(uint32(v) >> 16)
}

func TestReadMetricsDecodesEveryValue(t *testing.T) {
	m, err := (&Reader{C: newFakeInverter()}).ReadMetrics()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		key       string
		got, want float64
	}{
		{"pv_power_w", m.PVPowerW, 8000},
		{"mppt1_voltage_v", m.MPPT1VoltageV, 400},
		{"mppt1_current_a", m.MPPT1CurrentA, 10},
		{"mppt2_voltage_v", m.MPPT2VoltageV, 350},
		{"mppt2_current_a", m.MPPT2CurrentA, 8},
		{"mppt3_voltage_v", m.MPPT3VoltageV, 300},
		{"mppt3_current_a", m.MPPT3CurrentA, 4},
		{"battery_power_w", m.BatteryPowerW, -5000},
		{"battery_voltage_v", m.BatteryVoltageV, 512},
		{"battery_soc_percent", m.BatterySOCPercent, 75.6},
		{"home_load_w", m.HomeLoadW, 2000},
		{"export_power_w", m.ExportPowerW, 1000},
		{"grid_power_w", m.GridPowerW, -1000},
		{"inverter_power_w", m.InverterPowerW, 3000},
		{"pv_today_kwh", m.PVTodayKWh, 41.2},
		{"battery_discharge_today_kwh", m.BatteryDischargeTodayKWh, 5.1},
		{"import_today_kwh", m.ImportTodayKWh, 0.4},
		{"battery_charge_today_kwh", m.BatteryChargeTodayKWh, 9.8},
		{"export_today_kwh", m.ExportTodayKWh, 18.3},
		{"home_today_kwh", m.HomeTodayKWh, 18.6},
	} {
		if math.Abs(tc.got-tc.want) > 1e-6 || !m.Valid[tc.key] {
			t.Errorf("%s = %v (valid %v), want %v", tc.key, tc.got, m.Valid[tc.key], tc.want)
		}
	}
	if len(m.Notes) != 0 {
		t.Errorf("unexpected notes: %v", m.Notes)
	}
}

func TestReadMetricsDecodesGridImport(t *testing.T) {
	f := newFakeInverter()
	f.put32(13010, -2500)
	m, err := (&Reader{C: f}).ReadMetrics()
	if err != nil || m.ExportPowerW != -2500 || m.GridPowerW != 2500 {
		t.Errorf("export %v, grid %v, err %v, want -2500 and 2500", m.ExportPowerW, m.GridPowerW, err)
	}
}

func TestReadMetricsKeepsOtherBlocksWhenOneFails(t *testing.T) {
	f := newFakeInverter()
	delete(f.input, 5214)
	m, err := (&Reader{C: f}).ReadMetrics()
	if err != nil {
		t.Fatal(err)
	}
	if m.Valid["battery_power_w"] || !m.Valid["home_load_w"] || len(m.Notes) != 1 {
		t.Errorf("valid = %v, notes = %v, want home_load_w without battery_power_w, and 1 note", m.Valid, m.Notes)
	}
}

func TestInverterLoss(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		pv, battery, inverter int32
		want                  float64
	}{
		{"battery idle", 12841, 0, 12391, 450},
		{"charging", 8000, -5000, 2800, 200},
		{"discharging", 0, 2500, 2400, 100},
	} {
		f := newFakeInverter()
		f.put32(5017, tc.pv)
		f.put32(5214, tc.battery)
		f.put32(13034, tc.inverter)
		m, err := (&Reader{C: f}).ReadMetrics()
		if err != nil || m.InverterLossW != tc.want || !m.Valid["inverter_loss_w"] {
			t.Errorf("%s: loss = %v, want %v, err = %v", tc.name, m.InverterLossW, tc.want, err)
		}
		delete(f.input, 5214)
		if m, _ := (&Reader{C: f}).ReadMetrics(); m.Valid["inverter_loss_w"] {
			t.Errorf("%s: loss shown without a battery reading", tc.name)
		}
	}
}

func TestHomeEnergyNeedsEveryCounter(t *testing.T) {
	f := newFakeInverter()
	f.input[13036] = 0xFFFF
	m, err := (&Reader{C: f}).ReadMetrics()
	if err != nil || m.Valid["home_today_kwh"] || !m.Valid["pv_today_kwh"] {
		t.Errorf("valid = %v, err = %v, want pv_today_kwh without home_today_kwh", m.Valid, err)
	}
}

func TestHomeEnergyIsNeverNegative(t *testing.T) {
	f := newFakeInverter()
	f.input[13002] = 0
	if m, err := (&Reader{C: f}).ReadMetrics(); err != nil || m.HomeTodayKWh != 0 {
		t.Errorf("home = %v, err = %v, want 0", m.HomeTodayKWh, err)
	}
}

func TestReadMetricsFailsWhenEveryBlockFails(t *testing.T) {
	if _, err := (&Reader{C: &fakeInverter{}}).ReadMetrics(); err == nil {
		t.Error("want an error when nothing could be read")
	}
}

func TestReadMetricsStopsWhenInverterIsUnreachable(t *testing.T) {
	f := &fakeInverter{err: fmt.Errorf("%w: refused", modbus.ErrConnect)}
	_, err := (&Reader{C: f}).ReadMetrics()
	if !errors.Is(err, modbus.ErrConnect) || f.reads != 1 {
		t.Errorf("err = %v after %d reads, want ErrConnect after 1", err, f.reads)
	}
}

func TestReadMetricsTreatsSentinelsAsMissing(t *testing.T) {
	f := newFakeInverter()
	f.input[5015], f.input[5016] = 0xFFFF, 0xFFFF
	f.put32(13008, math.MaxInt32)
	f.put32(5017, -1)
	m, err := (&Reader{C: f}).ReadMetrics()
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"mppt3_voltage_v", "mppt3_current_a", "home_load_w", "pv_power_w"} {
		if m.Valid[key] {
			t.Errorf("%s should be missing", key)
		}
	}
	if !m.Valid["mppt1_voltage_v"] || !m.Valid["export_power_w"] {
		t.Error("neighbouring values should still be valid")
	}
}

func newFakeInverter() *fakeInverter {
	f := &fakeInverter{input: map[uint16]uint16{}, holding: map[uint16]uint16{}}
	for reg := uint16(13008); reg <= 13023; reg++ {
		f.input[reg] = 0
	}
	f.input[5011], f.input[5012] = 4000, 100
	f.input[5013], f.input[5014] = 3500, 80
	f.input[5015], f.input[5016] = 3000, 40
	f.put32(5017, 8000)
	f.put32(5214, -5000)
	f.put32(13008, 2000)
	f.put32(13010, 1000)
	f.input[13020] = 5120
	f.input[13022] = 5000
	f.input[13023] = 756
	f.put32(13034, 3000)
	for reg := uint16(13026); reg <= 13045; reg++ {
		if _, isSet := f.input[reg]; !isSet {
			f.input[reg] = 0
		}
	}
	f.input[13002] = 412
	f.input[13026], f.input[13036] = 51, 4
	f.input[13040], f.input[13045] = 98, 183
	return f
}

func TestMetricsJSONUsesNullForMissingValues(t *testing.T) {
	b, err := json.Marshal(Metrics{Valid: map[string]bool{"home_load_w": true}})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if v, ok := got["pv_power_w"]; !ok || v != nil {
		t.Errorf("missing pv_power_w = %v, want null", v)
	}
	if got["home_load_w"] != 0.0 {
		t.Errorf("measured home_load_w = %v, want 0", got["home_load_w"])
	}
}

func TestReadSerial(t *testing.T) {
	f := &fakeInverter{input: map[uint16]uint16{4989: 0x5858}}
	for i := uint16(0); i < 10; i++ {
		f.input[4990+i] = 0
	}
	f.input[4990], f.input[4991] = 0x4132, 0x3334
	got, err := (&Reader{C: f}).ReadSerial()
	if err != nil || got != "A234" {
		t.Errorf("serial = %q, err = %v, want A234", got, err)
	}
}

func TestReadLimitStatus(t *testing.T) {
	for mode, want := range map[uint16]bool{0xAA: true, 0x55: false} {
		f := &fakeInverter{holding: map[uint16]uint16{13074: 5000, 13087: mode}}
		got, err := (&Reader{C: f}).ReadLimitStatus()
		if err != nil || got.IsEnabled != want || got.LimitKW != 5 {
			t.Errorf("mode %#x: %+v, err = %v, want enabled %v at 5 kW", mode, got, err, want)
		}
	}
}
