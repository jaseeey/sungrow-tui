package sungrow

import (
	"errors"
	"math"

	"github.com/jaseeey/sungrow-tui/internal/modbus"
)

// Battery is what the inverter knows about the battery that rarely changes.
type Battery struct {
	CapacityKWh  float64
	FloorPercent float64 // the level it stops discharging at
}

// UsableKWh is the energy left above the floor at a battery level.
func (b Battery) UsableKWh(percent float64) float64 {
	return b.CapacityKWh * max(percent-b.FloorPercent, 0) / 100
}

// ReadBattery reads the battery's size and the level it stops at, which is the higher of the minimum and what is kept
// for backup.
func (r *Reader) ReadBattery() (Battery, error) {
	size, err := readRegs(r.C.ReadInput, regBatteryCapacity, 1)
	if err != nil {
		return Battery{}, err
	}
	minimum, err := readRegs(r.C.ReadHolding, regMinSOC, 1)
	if err != nil {
		return Battery{}, err
	}
	reserve, err := readRegs(r.C.ReadHolding, regReservedSOC, 1)
	if err != nil && !modbus.IsUnsupported(err) {
		return Battery{}, err
	}
	b := Battery{CapacityKWh: float64(U16(size, 0)) / 100, FloorPercent: float64(U16(minimum, 0)) / 10}
	if err == nil && U16(reserve, 0) <= 100 {
		b.FloorPercent = max(b.FloorPercent, float64(U16(reserve, 0)))
	}
	if U16(size, 0) == math.MaxUint16 || b.CapacityKWh == 0 || b.FloorPercent > 100 {
		return Battery{}, errors.New("battery size is not available")
	}
	return b, nil
}
