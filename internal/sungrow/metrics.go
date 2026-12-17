// Package sungrow reads the registers of Sungrow hybrid inverters.
package sungrow

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"sungrow-manager/internal/modbus"
)

// Metrics is one reading of the inverter. Fields that could not be read stay zero and are absent from Valid, which is
// keyed by JSON name.
type Metrics struct {
	Timestamp         time.Time `json:"timestamp"`
	PVPowerW          float64   `json:"pv_power_w"`
	GridPowerW        float64   `json:"grid_power_w"`    // positive when importing
	BatteryPowerW     float64   `json:"battery_power_w"` // positive when discharging
	BatterySOCPercent float64   `json:"battery_soc_percent"`
	BatteryVoltageV   float64   `json:"battery_voltage_v"`
	MPPT1VoltageV     float64   `json:"mppt1_voltage_v"`
	MPPT2VoltageV     float64   `json:"mppt2_voltage_v"`
	MPPT3VoltageV     float64   `json:"mppt3_voltage_v"`
	MPPT1CurrentA     float64   `json:"mppt1_current_a"`
	MPPT2CurrentA     float64   `json:"mppt2_current_a"`
	MPPT3CurrentA     float64   `json:"mppt3_current_a"`
	InverterPowerW    float64   `json:"inverter_power_w"`
	InverterLossW     float64   `json:"inverter_loss_w"` // derived: solar and battery power minus the AC output
	HomeLoadW         float64   `json:"home_load_w"`
	ExportPowerW      float64   `json:"export_power_w"` // positive when exporting

	PVTodayKWh               float64 `json:"pv_today_kwh"`
	HomeTodayKWh             float64 `json:"home_today_kwh"` // derived from the other counters
	BatteryChargeTodayKWh    float64 `json:"battery_charge_today_kwh"`
	BatteryDischargeTodayKWh float64 `json:"battery_discharge_today_kwh"`
	ImportTodayKWh           float64 `json:"import_today_kwh"`
	ExportTodayKWh           float64 `json:"export_today_kwh"`

	Valid map[string]bool `json:"-"`
	Notes []string        `json:"notes,omitempty"`
}

// MarshalJSON writes null for values that could not be read.
func (m Metrics) MarshalJSON() ([]byte, error) {
	type plain Metrics
	b, err := json.Marshal(plain(m))
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	for name, v := range out {
		if _, isNumber := v.(float64); isNumber && !m.Valid[name] {
			out[name] = nil
		}
	}
	return json.Marshal(out)
}

// Text returns text when the named field was read, and a dash otherwise.
func (m Metrics) Text(field, text string) string {
	if !m.Valid[field] {
		return "—"
	}
	return text
}

// LimitStatus is whether the inverter limits what it exports, and to how much.
type LimitStatus struct {
	IsEnabled bool
	LimitKW   float64
	RawEnable uint16
	RawLimit  uint16
}

// Client reads registers, whose addresses count from 0.
type Client interface {
	ReadInput(addr, qty uint16) ([]byte, error)
	ReadHolding(addr, qty uint16) ([]byte, error)
	Close() error
}

// Reader reads an inverter.
type Reader struct {
	C      Client
	Logger *slog.Logger
}

// ReadMetrics reads every metric block. A block that fails is recorded in Notes; an error is returned when the
// inverter is unreachable or no block could be read.
func (r *Reader) ReadMetrics() (Metrics, error) {
	m := Metrics{Timestamp: time.Now(), Valid: map[string]bool{}}
	blocks := []struct {
		name       string
		start, qty uint16
		decode     func(block)
	}{
		{"solar", regMPPT1Voltage, 8, m.decodeSolar},
		{"battery power", regBatteryPower, 2, m.decodeBatteryPower},
		{"load and battery", regLoadPower, 16, m.decodeLoadAndBattery},
		{"inverter power", regInverterPower, 2, m.decodeInverterPower},
		{"solar energy", regPVToday, 1, m.decodeSolarEnergy},
		{"battery and grid energy", regDischargeToday, 20, m.decodeBatteryAndGridEnergy},
	}
	var errs []error
	for _, blk := range blocks {
		b, err := readRegs(r.C.ReadInput, blk.start, blk.qty)
		if errors.Is(err, modbus.ErrConnect) {
			return m, err
		}
		if err != nil {
			err = fmt.Errorf("%s read failed: %w", blk.name, err)
			errs = append(errs, err)
			m.Notes = append(m.Notes, err.Error())
			if r.Logger != nil {
				r.Logger.Debug("block read failed", "err", err)
			}
			continue
		}
		blk.decode(block{b, blk.start})
	}
	m.deriveInverterLoss()
	m.deriveHomeEnergy()
	if len(errs) == len(blocks) {
		return m, errors.Join(errs...)
	}
	return m, nil
}

func (m *Metrics) decodeSolar(b block) {
	m.setU16("mppt1_voltage_v", &m.MPPT1VoltageV, b, regMPPT1Voltage)
	m.setU16("mppt1_current_a", &m.MPPT1CurrentA, b, regMPPT1Current)
	m.setU16("mppt2_voltage_v", &m.MPPT2VoltageV, b, regMPPT2Voltage)
	m.setU16("mppt2_current_a", &m.MPPT2CurrentA, b, regMPPT2Current)
	m.setU16("mppt3_voltage_v", &m.MPPT3VoltageV, b, regMPPT3Voltage)
	m.setU16("mppt3_current_a", &m.MPPT3CurrentA, b, regMPPT3Current)
	if v := b.u32(regPVPower); v != math.MaxUint32 {
		m.PVPowerW = float64(v)
		m.Valid["pv_power_w"] = true
	}
}

func (m *Metrics) decodeBatteryPower(b block) {
	m.setS32("battery_power_w", &m.BatteryPowerW, b, regBatteryPower)
}

func (m *Metrics) decodeLoadAndBattery(b block) {
	m.setS32("home_load_w", &m.HomeLoadW, b, regLoadPower)
	m.setS32("export_power_w", &m.ExportPowerW, b, regExportPower)
	if m.Valid["export_power_w"] {
		m.GridPowerW = 0 - m.ExportPowerW // not unary minus, which would give -0
		m.Valid["grid_power_w"] = true
	}
	m.setU16("battery_voltage_v", &m.BatteryVoltageV, b, regBatteryVoltage)
	m.setU16("battery_soc_percent", &m.BatterySOCPercent, b, regBatterySOC)
}

func (m *Metrics) decodeInverterPower(b block) {
	m.setS32("inverter_power_w", &m.InverterPowerW, b, regInverterPower)
}

func (m *Metrics) decodeSolarEnergy(b block) {
	m.setU16("pv_today_kwh", &m.PVTodayKWh, b, regPVToday)
}

func (m *Metrics) decodeBatteryAndGridEnergy(b block) {
	m.setU16("battery_discharge_today_kwh", &m.BatteryDischargeTodayKWh, b, regDischargeToday)
	m.setU16("import_today_kwh", &m.ImportTodayKWh, b, regImportToday)
	m.setU16("battery_charge_today_kwh", &m.BatteryChargeTodayKWh, b, regChargeToday)
	m.setU16("export_today_kwh", &m.ExportTodayKWh, b, regExportToday)
}

// deriveInverterLoss fills in the power lost in conversion, which the inverter does not report. It is not clamped, so a
// negative value shows that the readings disagree.
func (m *Metrics) deriveInverterLoss() {
	if m.Valid["pv_power_w"] && m.Valid["battery_power_w"] && m.Valid["inverter_power_w"] {
		m.InverterLossW = m.PVPowerW + m.BatteryPowerW - m.InverterPowerW
		m.Valid["inverter_loss_w"] = true
	}
}

// deriveHomeEnergy fills in the home's use, which the inverter does not count, from the energy that came in and went
// out. Conversion losses are included in the result.
func (m *Metrics) deriveHomeEnergy() {
	for _, field := range []string{"pv_today_kwh", "battery_discharge_today_kwh", "import_today_kwh",
		"battery_charge_today_kwh", "export_today_kwh"} {
		if !m.Valid[field] {
			return
		}
	}
	in := m.PVTodayKWh + m.BatteryDischargeTodayKWh + m.ImportTodayKWh
	out := m.BatteryChargeTodayKWh + m.ExportTodayKWh
	m.HomeTodayKWh = math.Max(0, math.Round((in-out)*10)/10)
	m.Valid["home_today_kwh"] = true
}

// setU16 stores a value in tenths unless the register holds the "not available" marker.
func (m *Metrics) setU16(field string, dst *float64, b block, reg uint16) {
	if v := b.u16(reg); v != math.MaxUint16 {
		*dst = float64(v) / 10
		m.Valid[field] = true
	}
}

// setS32 stores a value in watts unless the registers hold the "not available" marker.
func (m *Metrics) setS32(field string, dst *float64, b block, reg uint16) {
	if v := int32(b.u32(reg)); v != math.MaxInt32 {
		*dst = float64(v)
		m.Valid[field] = true
	}
}

// block is a run of registers addressed by register number.
type block struct {
	data  []byte
	start uint16
}

func (b block) u16(reg uint16) uint16 {
	return U16(b.data, int(reg-b.start))
}

func (b block) u32(reg uint16) uint32 {
	return U32(b.data, int(reg-b.start))
}

// ReadSerial returns the serial number.
func (r *Reader) ReadSerial() (string, error) {
	b, err := readRegs(r.C.ReadInput, regSerial, 10)
	if err != nil {
		return "", err
	}
	return ASCIIFromRegs(b), nil
}

// ReadLimitStatus reads the export limit.
func (r *Reader) ReadLimitStatus() (LimitStatus, error) {
	limit, err := readRegs(r.C.ReadHolding, regExportLimit, 1)
	if err != nil {
		return LimitStatus{}, err
	}
	mode, err := readRegs(r.C.ReadHolding, regExportLimitMode, 1)
	if err != nil {
		return LimitStatus{}, err
	}
	ls := LimitStatus{RawEnable: U16(mode, 0), RawLimit: U16(limit, 0)}
	ls.IsEnabled = ls.RawEnable == exportLimitEnabled
	ls.LimitKW = float64(ls.RawLimit) / 1000
	return ls, nil
}

// readRegs reads qty registers from a 1-based register number and rejects short replies.
func readRegs(read func(addr, qty uint16) ([]byte, error), start, qty uint16) ([]byte, error) {
	b, err := read(modbus.To0Based(start), qty)
	if err != nil {
		return nil, err
	}
	if len(b) < int(qty)*2 {
		return nil, fmt.Errorf("short reply: %d bytes for %d registers", len(b), qty)
	}
	return b, nil
}
