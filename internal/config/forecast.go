package config

import (
	"os"
	"strings"
)

// Forecast holds the settings for the solar forecast, which is off without a location.
type Forecast struct {
	Location string `yaml:"location"` // a town, optionally with its country or state, or a latitude and longitude
}

func forecastFromEnv() Forecast {
	return Forecast{Location: strings.TrimSpace(os.Getenv("SUNGROW_LOCATION"))}
}

func (f Forecast) overlay(b Forecast) Forecast {
	if b.Location != "" {
		f.Location = b.Location
	}
	return f
}
