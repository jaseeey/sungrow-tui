package sungrow

import (
	"math"
	"testing"

	"github.com/grid-x/modbus"
)

func TestReadBattery(t *testing.T) {
	f := newFakeInverter()
	f.input[5639] = 3041
	f.holding[13059], f.holding[13100] = 50, 20
	b, err := (&Reader{C: f}).ReadBattery()
	if err != nil || b != (Battery{CapacityKWh: 30.41, FloorPercent: 20}) {
		t.Fatalf("battery = %+v, %v", b, err)
	}
	if got := b.UsableKWh(70); math.Abs(got-15.205) > 1e-9 {
		t.Errorf("usable at 70%% = %v", got)
	}
	if got := b.UsableKWh(10); got != 0 {
		t.Errorf("usable below the floor = %v", got)
	}
	f.holding[13100] = 5
	f.holding[13059] = 100
	if b, _ := (&Reader{C: f}).ReadBattery(); b.FloorPercent != 10 {
		t.Errorf("floor = %v, want the higher minimum", b.FloorPercent)
	}
	for _, size := range []uint16{0, 0xFFFF} {
		f.input[5639] = size
		if _, err := (&Reader{C: f}).ReadBattery(); err == nil {
			t.Errorf("size %d should not be available", size)
		}
	}
}

// withoutReserve refuses the backup reserve register with err.
type withoutReserve struct {
	*fakeInverter
	err error
}

func (w withoutReserve) ReadHolding(addr, qty uint16) ([]byte, error) {
	if addr+1 == 13100 {
		return nil, w.err
	}
	return w.fakeInverter.ReadHolding(addr, qty)
}

func TestReadBatteryNeedsTheReserveOnlyWhenThereIsOne(t *testing.T) {
	f := newFakeInverter()
	f.input[5639], f.holding[13059] = 1000, 50
	unsupported := &modbus.Error{FunctionCode: 0x83, ExceptionCode: modbus.ExceptionCodeIllegalDataAddress}
	if b, err := (&Reader{C: withoutReserve{f, unsupported}}).ReadBattery(); err != nil || b.FloorPercent != 5 {
		t.Errorf("without a reserve: %+v, %v", b, err)
	}
	if _, err := (&Reader{C: f}).ReadBattery(); err == nil {
		t.Error("a failed read of the reserve should be reported")
	}
}
