package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jaseeey/sungrow-tui/internal/config"
)

const everyWay = -1.0

var compass = []string{"n", "ne", "e", "se", "s", "sw", "w", "nw"}

// askPanels asks for each group of panels that faces the same way. Panels that face every way count as flat ones, as
// they get about the same sunlight together.
func (s setup) askPanels(current config.Panels) (config.Panels, error) {
	s.say("\nWith the size of your solar panels, the dashboard can show how well they are doing. It is optional.")
	prompt := "Total size of the panels in kW (Enter to skip): "
	if len(current) > 0 {
		prompt = fmt.Sprintf("Total size of the panels in kW (- for none, Enter to keep %s): ", current)
	}
	var panels config.Panels
	for {
		answer, err := s.read(prompt)
		if err != nil {
			return nil, err
		}
		switch {
		case answer == "" && len(panels) == 0:
			return current, nil
		case answer == "":
			return panels, nil
		case answer == "-" && len(panels) == 0:
			return nil, nil
		}
		size, err := parseNumber(strings.TrimSuffix(strings.ToLower(answer), "kw"), 0.1, config.MaxPanelsKW)
		if err != nil {
			s.say("%v", err)
			continue
		}
		group := config.PanelGroup{KW: size}
		direction, err := s.askValue("The way they face, such as N or NW (Enter if they face several ways): ", parseDirection)
		if err != nil {
			return nil, err
		}
		if direction == everyWay {
			return append(panels, group), nil
		}
		group.Direction = direction
		group.Tilt, err = s.askValue("Their tilt in degrees, where 0 is flat and most roofs are 15 to 30: ", parseTilt)
		if err != nil {
			return nil, err
		}
		panels = append(panels, group)
		prompt = "Size in kW of more panels that face another way (Enter when that is all): "
	}
}

// askValue asks until the answer can be used.
func (s setup) askValue(prompt string, parse func(string) (float64, error)) (float64, error) {
	for {
		answer, err := s.read(prompt)
		if err != nil {
			return 0, err
		}
		value, err := parse(answer)
		if err == nil {
			return value, nil
		}
		s.say("%v", err)
	}
}

func parseTilt(text string) (float64, error) {
	return parseNumber(text, 0, 90)
}

// parseDirection returns compass degrees, or everyWay for an empty answer.
func parseDirection(text string) (float64, error) {
	if text == "" {
		return everyWay, nil
	}
	short := strings.NewReplacer("north", "n", "east", "e", "south", "s", "west", "w", "-", "", " ", "").
		Replace(strings.ToLower(text))
	for i, name := range compass {
		if short == name {
			return float64(i) * 360 / float64(len(compass)), nil
		}
	}
	degrees, err := parseNumber(text, 0, 360)
	if err != nil {
		return 0, errors.New("use N, NE, E, SE, S, SW, W, NW or compass degrees, or press Enter if they face several ways")
	}
	return degrees, nil
}

func parseNumber(text string, lowest, highest float64) (float64, error) {
	n, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(text, "°")), 64)
	if err != nil || !(n >= lowest && n <= highest) {
		return 0, fmt.Errorf("use a number from %v to %v", lowest, highest)
	}
	return n, nil
}
