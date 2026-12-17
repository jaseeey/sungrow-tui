// Package control charges and discharges the battery at a set power for a set time.
//
// The inverter has no timer for this, so a session runs in its external EMS mode, where it returns to self-consumption
// by itself unless the app keeps in touch. A crash or lost connection therefore ends a session within autoStop.
package control

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jaseeey/sungrow-tui/internal/modbus"
	"github.com/jaseeey/sungrow-tui/internal/sungrow"
)

// Registers, numbered from 1 as in Sungrow's Communication Protocol of Residential Hybrid Inverter, V1.1.17.
const (
	regRatedPower        uint16 = 5628  // input, 0.1 kW
	regMode              uint16 = 13050 // followed by the command and the power in W
	regCommand           uint16 = 13051
	regPower             uint16 = 13052
	regHeartbeat         uint16 = 13080 // s left before the inverter returns to self-consumption, counting down
	regMaxChargePower    uint16 = 33047 // 0.01 kW, followed by the discharge limit
	modeSelfConsumption  uint16 = 0
	modeExternalEMS      uint16 = 3
	commandStop          uint16 = 0xCC
	registerNotAvailable uint16 = 0xFFFF
)

// CheckEvery is how often Check must be called to keep a session going.
const CheckEvery = 20 * time.Second

// The least and most that a session can be set to. The inverter decides the most power.
const (
	MinPowerW   = 100
	MinDuration = 5 * time.Minute
	MaxDuration = 12 * time.Hour
)

const (
	autoStop      = 60 * time.Second
	readBackTries = 6
)

// Action is a battery command, with the value its register takes.
type Action uint16

// The battery commands.
const (
	Charge    Action = 0xAA
	Discharge Action = 0xBB
)

// Registers is the access to the inverter that control needs.
type Registers interface {
	ReadInput(addr, qty uint16) ([]byte, error)
	ReadHolding(addr, qty uint16) ([]byte, error)
	WriteHolding(addr, value uint16) error
}

// Session is a charge or discharge started by this app.
type Session struct {
	Action Action    `json:"action"`
	PowerW uint16    `json:"power_w"`
	EndsAt time.Time `json:"ends_at"`
}

// Setting is what the inverter has been told to do.
type Setting struct {
	Mode    uint16
	Command uint16
	PowerW  uint16
}

// IsSelfConsumption reports whether the inverter is running itself.
func (s Setting) IsSelfConsumption() bool {
	return s.Mode == modeSelfConsumption
}

func (s Setting) runs(session Session) bool {
	return s == Setting{modeExternalEMS, uint16(session.Action), session.PowerW}
}

// Status is the outcome of a request. Session is nil unless this app has a session that it has not yet ended.
type Status struct {
	Setting Setting
	Session *Session
	Note    string // why a session ended without being asked to
}

// Limits are the highest battery powers the inverter is set up for.
type Limits struct {
	ChargeW    int
	DischargeW int
}

// For returns the limit for an action.
func (l Limits) For(action Action) int {
	if action == Charge {
		return l.ChargeW
	}
	return l.DischargeW
}

// Controller starts, keeps alive and stops sessions. It is safe for concurrent use.
type Controller struct {
	registers Registers
	path      string
	now       func() time.Time
	pause     time.Duration // between attempts to read back a change

	mu      sync.Mutex
	session *Session
	setting Setting
}

// New returns a controller that picks up the session recorded in path, if there is one.
func New(registers Registers, path string) (*Controller, error) {
	c := &Controller{registers: registers, path: path, now: time.Now, pause: 500 * time.Millisecond}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read the saved battery session: %w", err)
	}
	var session Session
	// A damaged record is no loss, as what it started still shows and can be stopped.
	if json.Unmarshal(b, &session) == nil {
		c.session = &session
	}
	return c, nil
}

// SessionPath is where the session of one inverter is recorded.
func SessionPath(host string, port int, unitID uint8) (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	name := fmt.Sprintf("session-%s-%d-%d.json", url.PathEscape(host), port, unitID)
	return filepath.Join(dir, "sungrow-tui", name), nil
}

// Start begins a session. It refuses while anything else controls the battery, and undoes a start that did not take.
func (c *Controller) Start(action Action, powerW int, duration time.Duration) (Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session != nil {
		return c.status(), errors.New("a session is already running")
	}
	if err := c.validate(action, powerW, duration); err != nil {
		return c.status(), err
	}
	if err := c.readSetting(); err != nil {
		return c.status(), err
	}
	if !c.setting.IsSelfConsumption() {
		return c.status(), errors.New("something else is controlling the battery")
	}
	// Round drops the monotonic clock, which stands still while the computer is asleep.
	c.session = &Session{Action: action, PowerW: uint16(powerW), EndsAt: c.now().Add(duration).Round(0)}
	if err := c.save(); err != nil {
		c.session = nil
		return c.status(), fmt.Errorf("not started, as the session could not be saved: %w", err)
	}
	if err := c.begin(); err != nil {
		err = errors.Join(fmt.Errorf("not started: %w", err), c.end())
		return c.status(), err
	}
	return c.status(), nil
}

func (c *Controller) validate(action Action, powerW int, duration time.Duration) error {
	if action != Charge && action != Discharge {
		return fmt.Errorf("unknown battery command %#x", uint16(action))
	}
	if duration < MinDuration || duration > MaxDuration {
		return fmt.Errorf("duration must be between %v and %v", MinDuration, MaxDuration)
	}
	limits, err := c.Limits()
	if err != nil {
		return err
	}
	if powerW < MinPowerW || powerW > limits.For(action) {
		return fmt.Errorf("power must be between %d and %d W", MinPowerW, limits.For(action))
	}
	return nil
}

// Limits reads the highest power allowed in each direction.
func (c *Controller) Limits() (Limits, error) {
	rated, err := c.registers.ReadInput(modbus.To0Based(regRatedPower), 1)
	if err != nil {
		return Limits{}, fmt.Errorf("cannot read the battery's rated power: %w", err)
	}
	set, err := c.registers.ReadHolding(modbus.To0Based(regMaxChargePower), 2)
	if err != nil {
		return Limits{}, fmt.Errorf("cannot read the battery's power limits: %w", err)
	}
	if len(rated) < 2 || len(set) < 4 {
		return Limits{}, errors.New("cannot read the battery's power limits: short reply")
	}
	ratedPower, charge, discharge := sungrow.U16(rated, 0), sungrow.U16(set, 0), sungrow.U16(set, 1)
	if ratedPower == registerNotAvailable || charge == registerNotAvailable || discharge == registerNotAvailable {
		return Limits{}, errors.New("the inverter does not report the battery's power limits")
	}
	highest := min(int(ratedPower)*100, int(registerNotAvailable)-1)
	return Limits{ChargeW: min(int(charge)*10, highest), DischargeW: min(int(discharge)*10, highest)}, nil
}

func (c *Controller) begin() error {
	if c.setting.Command != commandStop { // left by an automatic stop, and would apply as soon as the mode changes
		if err := c.registers.WriteHolding(modbus.To0Based(regCommand), commandStop); err != nil {
			return err
		}
	}
	if err := c.registers.WriteHolding(modbus.To0Based(regMode), modeExternalEMS); err != nil {
		return err
	}
	if err := c.setAutoStop(); err != nil {
		return err
	}
	for _, w := range []struct{ reg, value uint16 }{
		{regPower, c.session.PowerW},
		{regCommand, uint16(c.session.Action)},
	} {
		if err := c.registers.WriteHolding(modbus.To0Based(w.reg), w.value); err != nil {
			return err
		}
	}
	return c.waitFor(func(s Setting) bool { return s.runs(*c.session) })
}

// setAutoStop arms the inverter's own timeout and checks that it took. It must follow the change of mode, which resets
// the timeout to 20 s.
func (c *Controller) setAutoStop() error {
	if err := c.heartbeat(); err != nil {
		return err
	}
	var seconds uint16
	for range readBackTries {
		b, err := c.registers.ReadHolding(modbus.To0Based(regHeartbeat), 1)
		if err != nil {
			return fmt.Errorf("cannot check the automatic stop: %w", err)
		}
		if len(b) < 2 {
			return errors.New("cannot check the automatic stop: short reply")
		}
		if seconds = sungrow.U16(b, 0); seconds > 0 && seconds <= uint16(autoStop.Seconds()) {
			return nil
		}
		time.Sleep(c.pause)
	}
	return fmt.Errorf("the inverter did not accept the automatic stop (it reports %d s)", seconds)
}

// Check keeps the session going, ends it on time, and notices when the inverter or another app has ended it.
func (c *Controller) Check() (Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session != nil && !c.now().Before(c.session.EndsAt) {
		err := c.endExpired()
		return c.status(), err
	}
	if err := c.readSetting(); err != nil {
		return c.status(), err
	}
	if c.session == nil {
		return c.status(), nil
	}
	if !c.setting.runs(*c.session) {
		c.forget()
		status := c.status()
		status.Note = "The session ended early: something else changed the battery settings"
		if c.setting.IsSelfConsumption() {
			status.Note = "The session ended early: the inverter is back in self-consumption"
		}
		return status, nil
	}
	err := c.heartbeat()
	return c.status(), err
}

// Stop returns the inverter to self-consumption, whoever took it out of it.
func (c *Controller) Stop() (Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	err := c.end()
	return c.status(), err
}

// endExpired leaves the inverter alone when something else has taken over since the session was recorded.
func (c *Controller) endExpired() error {
	if err := c.readSetting(); err != nil {
		return err
	}
	isOurs := c.setting.runs(*c.session) || c.setting.Mode == modeExternalEMS && c.setting.Command == commandStop
	if !isOurs && !c.setting.IsSelfConsumption() {
		c.forget()
		return nil
	}
	return c.end()
}

// end is complete only once the inverter confirms it. Until then the session is kept as expired, so that the next check
// tries again instead of keeping it alive.
func (c *Controller) end() error {
	if c.session != nil && c.now().Before(c.session.EndsAt) {
		c.session.EndsAt = c.now()
		_ = c.save() // only matters if the app dies before the inverter has stopped, which then stops by itself
	}
	if err := c.registers.WriteHolding(modbus.To0Based(regMode), modeSelfConsumption); err != nil {
		return fmt.Errorf("not stopped yet: %w", err)
	}
	// Only tidying up: neither has any effect in self-consumption.
	_ = c.registers.WriteHolding(modbus.To0Based(regCommand), commandStop)
	_ = c.registers.WriteHolding(modbus.To0Based(regPower), 0)
	if err := c.waitFor(Setting.IsSelfConsumption); err != nil {
		return fmt.Errorf("not stopped yet: %w", err)
	}
	c.forget()
	return nil
}

func (c *Controller) heartbeat() error {
	err := c.registers.WriteHolding(modbus.To0Based(regHeartbeat), uint16(autoStop.Seconds()))
	if err != nil {
		return fmt.Errorf("cannot reset the automatic stop: %w", err)
	}
	return nil
}

// waitFor reads the setting back until it is as wanted, as the inverter can take a moment to apply a change.
func (c *Controller) waitFor(isDone func(Setting) bool) error {
	for range readBackTries {
		if err := c.readSetting(); err != nil {
			return err
		}
		if isDone(c.setting) {
			return nil
		}
		time.Sleep(c.pause)
	}
	return fmt.Errorf("the inverter reports mode %d, command %#x and %d W", c.setting.Mode, c.setting.Command, c.setting.PowerW)
}

func (c *Controller) readSetting() error {
	b, err := c.registers.ReadHolding(modbus.To0Based(regMode), 3)
	if err != nil {
		return fmt.Errorf("cannot read the battery settings: %w", err)
	}
	if len(b) < 6 {
		return errors.New("cannot read the battery settings: short reply")
	}
	c.setting = Setting{Mode: sungrow.U16(b, 0), Command: sungrow.U16(b, 1), PowerW: sungrow.U16(b, 2)}
	return nil
}

func (c *Controller) save() error {
	b, err := json.Marshal(c.session)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(c.path, b, 0o600)
}

func (c *Controller) forget() {
	c.session = nil
	_ = os.Remove(c.path) // a leftover is dropped when the app is next opened
}

func (c *Controller) status() Status {
	status := Status{Setting: c.setting}
	if c.session != nil {
		session := *c.session
		status.Session = &session
	}
	return status
}
