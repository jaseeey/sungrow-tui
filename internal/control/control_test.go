package control

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var errLost = errors.New("connection lost")

// fakeInverter applies writes at once and, like the real one, leaves external EMS mode when the heartbeat stops.
type fakeInverter struct {
	holding  map[uint16]uint16
	now      time.Time
	lastBeat time.Time
	writes   []uint16
	isLost   bool
	refuses  map[uint16]bool // acknowledges writes to these registers without applying them
	failsOn  uint16

	ignoresHandover bool // leaves the heartbeat as it was when the mode changes
}

func newInverter() *fakeInverter {
	return &fakeInverter{
		holding: map[uint16]uint16{regMode: 0, regCommand: commandStop, regPower: 0, regHeartbeat: 0,
			regMaxChargePower: 3000, regMaxChargePower + 1: 1500},
		now:     time.Date(2026, 12, 17, 18, 0, 0, 0, time.UTC),
		refuses: map[uint16]bool{},
	}
}

func (f *fakeInverter) ReadInput(_, _ uint16) ([]byte, error) {
	if f.isLost {
		return nil, errLost
	}
	return []byte{0, 200}, nil // rated at 20 kW
}

func (f *fakeInverter) ReadHolding(addr, qty uint16) ([]byte, error) {
	if f.isLost {
		return nil, errLost
	}
	var b []byte
	for reg := addr + 1; reg <= addr+qty; reg++ {
		b = binary.BigEndian.AppendUint16(b, f.holding[reg])
	}
	return b, nil
}

func (f *fakeInverter) WriteHolding(addr, value uint16) error {
	reg := addr + 1
	if f.isLost || reg == f.failsOn {
		return errLost
	}
	f.writes = append(f.writes, reg)
	if f.refuses[reg] {
		return nil
	}
	if reg == regMode && value == modeExternalEMS && !f.ignoresHandover {
		f.holding[regHeartbeat], f.lastBeat = 20, f.now // whatever was set before
	}
	if reg == regHeartbeat {
		f.lastBeat = f.now
	}
	f.holding[reg] = value
	return nil
}

func (f *fakeInverter) wait(d time.Duration) {
	f.now = f.now.Add(d)
	if f.holding[regMode] == modeExternalEMS && f.now.Sub(f.lastBeat) > time.Duration(f.holding[regHeartbeat])*time.Second {
		f.holding[regMode] = modeSelfConsumption
	}
}

func (f *fakeInverter) setting() Setting {
	return Setting{f.holding[regMode], f.holding[regCommand], f.holding[regPower]}
}

func open(t *testing.T, f *fakeInverter, path string) *Controller {
	t.Helper()
	c, err := New(f, path)
	if err != nil {
		t.Fatal(err)
	}
	c.now, c.pause = func() time.Time { return f.now }, 0
	return c
}

func started(t *testing.T) (*fakeInverter, *Controller, string) {
	t.Helper()
	f, path := newInverter(), filepath.Join(t.TempDir(), "nested", "session.json")
	c := open(t, f, path)
	if _, err := c.Start(Discharge, 5000, 30*time.Minute); err != nil {
		t.Fatal(err)
	}
	return f, c, path
}

var (
	running = Setting{modeExternalEMS, uint16(Discharge), 5000}
	stopped = Setting{modeSelfConsumption, commandStop, 0}
)

func TestStartArmsTheAutomaticStopBeforeTheBattery(t *testing.T) {
	f, _, _ := started(t)
	if f.setting() != running {
		t.Errorf("inverter has %+v, want %+v", f.setting(), running)
	}
	if f.holding[regHeartbeat] != 60 || !slices.Equal(f.writes, []uint16{regMode, regHeartbeat, regPower, regCommand}) {
		t.Errorf("heartbeat is %d s after writes to %v", f.holding[regHeartbeat], f.writes)
	}
}

func TestStartRefuses(t *testing.T) {
	for _, tc := range []struct {
		name     string
		action   Action
		power    int
		duration time.Duration
		prepare  func(*fakeInverter)
	}{
		{"more than the discharge limit", Discharge, 15001, time.Hour, nil},
		{"more than the rated power", Charge, 20001, time.Hour, nil},
		{"no power", Charge, 0, time.Hour, nil},
		{"power that wraps around", Charge, 65536 + 1000, time.Hour, nil},
		{"no duration", Charge, 1000, 0, nil},
		{"endless duration", Charge, 1000, 13 * time.Hour, nil},
		{"unknown command", Action(0xCC), 1000, time.Hour, nil},
		{"another controller", Charge, 1000, time.Hour, func(f *fakeInverter) { f.holding[regMode] = 4 }},
		{"lost connection", Charge, 1000, time.Hour, func(f *fakeInverter) { f.isLost = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newInverter()
			if tc.prepare != nil {
				tc.prepare(f)
			}
			status, err := open(t, f, filepath.Join(t.TempDir(), "s.json")).Start(tc.action, tc.power, tc.duration)
			if err == nil || status.Session != nil || len(f.writes) != 0 {
				t.Errorf("err %v, session %v, writes %v", err, status.Session, f.writes)
			}
		})
	}
}

func TestStartNeedsTheAutomaticStop(t *testing.T) {
	f := newInverter()
	f.refuses[regHeartbeat], f.ignoresHandover = true, true
	status, err := open(t, f, filepath.Join(t.TempDir(), "s.json")).Start(Charge, 1000, time.Hour)
	if err == nil || status.Session != nil || f.setting() != stopped {
		t.Errorf("err %v, session %v, inverter %+v", err, status.Session, f.setting())
	}
}

func TestStartThatDoesNotTakeIsUndone(t *testing.T) {
	for name, prepare := range map[string]func(*fakeInverter){
		"power ignored":  func(f *fakeInverter) { f.refuses[regPower] = true },
		"command failed": func(f *fakeInverter) { f.failsOn = regCommand },
	} {
		t.Run(name, func(t *testing.T) {
			f, path := newInverter(), filepath.Join(t.TempDir(), "s.json")
			prepare(f)
			status, err := open(t, f, path).Start(Charge, 1000, time.Hour)
			if err == nil || status.Session != nil || f.setting() != stopped {
				t.Errorf("err %v, session %v, inverter %+v", err, status.Session, f.setting())
			}
			if _, err := os.Stat(path); err == nil {
				t.Error("the record was left behind")
			}
		})
	}
}

func TestStartNeedsAShortAutomaticStop(t *testing.T) {
	f := newInverter()
	f.holding[regHeartbeat], f.refuses[regHeartbeat], f.ignoresHandover = 1000, true, true
	if _, err := open(t, f, filepath.Join(t.TempDir(), "s.json")).Start(Charge, 1000, time.Hour); err == nil || f.setting() != stopped {
		t.Errorf("err %v, inverter %+v", err, f.setting())
	}
}

func TestStartNeedsARecord(t *testing.T) {
	f, file := newInverter(), filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c := open(t, f, filepath.Join(t.TempDir(), "s.json"))
	c.path = filepath.Join(file, "s.json") // its folder cannot be created
	if status, err := c.Start(Charge, 1000, time.Hour); err == nil || status.Session != nil || f.setting() != stopped {
		t.Errorf("err %v, session %v, inverter %+v", err, status.Session, f.setting())
	}
}

func TestSecondStartIsRefused(t *testing.T) {
	f, c, _ := started(t)
	f.holding[regMode] = modeSelfConsumption // not yet noticed
	if status, err := c.Start(Charge, 1000, time.Hour); err == nil || status.Session.Action != Discharge {
		t.Errorf("err %v, session %v", err, status.Session)
	}
}

func TestOldCommandIsClearedBeforeTakingOver(t *testing.T) {
	f := newInverter()
	f.holding[regCommand] = uint16(Charge) // left by the automatic stop
	if _, err := open(t, f, filepath.Join(t.TempDir(), "s.json")).Start(Discharge, 1000, time.Hour); err != nil {
		t.Fatal(err)
	}
	if slices.Index(f.writes, regCommand) > slices.Index(f.writes, regMode) {
		t.Errorf("writes = %v", f.writes)
	}
}

func TestEndIsWallClockTime(t *testing.T) {
	c := open(t, newInverter(), filepath.Join(t.TempDir(), "s.json"))
	c.now = time.Now
	status, err := c.Start(Charge, 1000, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(status.Session.EndsAt.String(), "m=") {
		t.Error("the end would slip by the time the computer is asleep")
	}
}

func TestUnconfirmedStopIsNotReportedAsDone(t *testing.T) {
	f, c, _ := started(t)
	f.refuses[regMode] = true
	if status, err := c.Stop(); err == nil || status.Session == nil {
		t.Errorf("err %v, session %v", err, status.Session)
	}
}

func TestChecksKeepTheSessionGoingUntilItsEnd(t *testing.T) {
	f, c, path := started(t)
	for elapsed := CheckEvery; elapsed < 30*time.Minute; elapsed += CheckEvery {
		f.wait(CheckEvery)
		if status, err := c.Check(); err != nil || status.Session == nil || f.setting() != running {
			t.Fatalf("after %v: err %v, session %v, inverter %+v", elapsed, err, status.Session, f.setting())
		}
	}
	f.wait(CheckEvery)
	status, err := c.Check()
	if err != nil || status.Session != nil || f.setting() != stopped {
		t.Errorf("at the end: err %v, session %v, inverter %+v", err, status.Session, f.setting())
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("the record was left behind")
	}
}

func TestStopReturnsToSelfConsumption(t *testing.T) {
	f, c, _ := started(t)
	status, err := c.Stop()
	if err != nil || status.Session != nil || f.setting() != stopped {
		t.Errorf("err %v, session %v, inverter %+v", err, status.Session, f.setting())
	}
}

func TestFailedStopIsRetriedAndNeverKeptAlive(t *testing.T) {
	f, c, _ := started(t)
	f.isLost = true
	if status, err := c.Stop(); err == nil || status.Session == nil {
		t.Fatalf("err %v, session %v", err, status.Session)
	}
	f.isLost, f.writes = false, nil
	if status, err := c.Check(); err != nil || status.Session != nil || f.setting() != stopped {
		t.Errorf("err %v, session %v, inverter %+v", err, status.Session, f.setting())
	}
	for _, reg := range f.writes {
		if reg == regHeartbeat {
			t.Error("a stopped session was kept alive")
		}
	}
}

func TestReopenedAppContinuesTheSession(t *testing.T) {
	f, _, path := started(t)
	f.wait(30 * time.Second)
	c := open(t, f, path)
	status, err := c.Check()
	if err != nil || status.Session == nil || status.Session.PowerW != 5000 || f.setting() != running {
		t.Fatalf("err %v, session %v, inverter %+v", err, status.Session, f.setting())
	}
	f.wait(50 * time.Second) // more than the automatic stop since the first app's last sign of life
	if f.setting() != running {
		t.Error("the reopened app did not keep the session going")
	}
	if left := status.Session.EndsAt.Sub(f.now); left != 30*time.Minute-80*time.Second {
		t.Errorf("%v left", left)
	}
	if _, err := c.Stop(); err != nil || f.setting() != stopped {
		t.Errorf("stop: err %v, inverter %+v", err, f.setting())
	}
}

func TestSessionIsNotRestartedAfterTheAutomaticStop(t *testing.T) {
	f, _, path := started(t)
	f.wait(2 * time.Minute)
	if f.setting().Mode != modeSelfConsumption {
		t.Fatal("the fake did not stop by itself")
	}
	f.writes = nil
	status, err := open(t, f, path).Check()
	if err != nil || status.Session != nil || status.Note == "" || len(f.writes) != 0 {
		t.Errorf("err %v, status %+v, writes %v", err, status, f.writes)
	}
}

func TestReopenedAppEndsAnExpiredSession(t *testing.T) {
	f, _, path := started(t)
	f.now = f.now.Add(time.Hour) // as if the automatic stop had not worked
	if status, err := open(t, f, path).Check(); err != nil || status.Session != nil || f.setting() != stopped {
		t.Errorf("err %v, session %v, inverter %+v", err, status.Session, f.setting())
	}
}

func TestOthersAreLeftAlone(t *testing.T) {
	for _, theirs := range []Setting{{modeExternalEMS, uint16(Charge), 3000}, {2, uint16(Discharge), 5000}, {4, commandStop, 0}} {
		for _, elapsed := range []time.Duration{time.Minute, time.Hour} {
			f, c, _ := started(t)
			f.holding[regMode], f.holding[regCommand], f.holding[regPower] = theirs.Mode, theirs.Command, theirs.PowerW
			f.now, f.writes = f.now.Add(elapsed), nil
			status, err := c.Check()
			if err != nil || status.Session != nil || status.Setting != theirs || len(f.writes) != 0 {
				t.Errorf("%+v after %v: err %v, status %+v, writes %v", theirs, elapsed, err, status, f.writes)
			}
		}
	}
}

func TestStopEndsWhatOthersStarted(t *testing.T) {
	f := newInverter()
	f.holding[regMode], f.holding[regCommand], f.holding[regPower] = 2, uint16(Charge), 3000
	if _, err := open(t, f, filepath.Join(t.TempDir(), "s.json")).Stop(); err != nil || f.setting() != stopped {
		t.Errorf("err %v, inverter %+v", err, f.setting())
	}
}

func TestDamagedRecordIsIgnored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.json")
	if err := os.WriteFile(path, []byte(`{"action`), 0o600); err != nil {
		t.Fatal(err)
	}
	f := newInverter()
	if status, err := open(t, f, path).Check(); err != nil || status.Session != nil || len(f.writes) != 0 {
		t.Errorf("err %v, status %+v, writes %v", err, status, f.writes)
	}
}

func TestSessionPathIsOneFilePerInverter(t *testing.T) {
	a, err := SessionPath("../evil/host", 502, 1)
	if err != nil {
		t.Skip(err)
	}
	b, _ := SessionPath("../evil/host", 502, 2)
	if a == b || strings.Count(filepath.Base(a), "evil") != 1 {
		t.Errorf("paths %q and %q", a, b)
	}
}
