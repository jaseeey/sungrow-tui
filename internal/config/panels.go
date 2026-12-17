package config

import (
	"errors"
	"strconv"
	"strings"
)

// MaxPanelsKW is more than a home inverter takes, so a larger size is in watts by mistake.
const MaxPanelsKW = 200

// Panels holds the solar panels, with those that face the same way in one group. They are optional.
type Panels []PanelGroup

// PanelGroup is the panels that face one way.
type PanelGroup struct {
	KW        float64 `yaml:"kw"`
	Tilt      float64 `yaml:"tilt"`      // in degrees, where 0 is flat and 90 is upright
	Direction float64 `yaml:"direction"` // in degrees on a compass, where 0 is north and 90 is east
}

func (p Panels) overlay(b Panels) Panels {
	if len(b) > 0 {
		return b
	}
	return p
}

// Validate checks that every group can exist.
func (p Panels) Validate() error {
	for _, g := range p {
		if !(g.KW > 0 && g.KW <= MaxPanelsKW && g.Tilt >= 0 && g.Tilt <= 90 && g.Direction >= 0 && g.Direction <= 360) {
			return errors.New("each group of panels needs a kw above 0, a tilt of 0 to 90 and a direction of 0 to 360")
		}
	}
	return nil
}

// KW is the size of all panels together.
func (p Panels) KW() float64 {
	var total float64
	for _, g := range p {
		total += g.KW
	}
	return total
}

// String lists the sizes.
func (p Panels) String() string {
	var sizes []string
	for _, g := range p {
		sizes = append(sizes, strconv.FormatFloat(g.KW, 'f', -1, 64))
	}
	return strings.Join(sizes, " + ") + " kW"
}
