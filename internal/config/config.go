// Package config holds the settings, which come from a file, the environment and flags.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config holds all settings. Zero values stand for settings that are not given.
type Config struct {
	Host     string        `yaml:"host"`
	Port     int           `yaml:"port"`
	UnitID   uint8         `yaml:"unit"`
	Interval time.Duration `yaml:"interval"`
	Timeout  time.Duration `yaml:"timeout"`
	Output   string        `yaml:"output"`

	Dashboard Dashboard `yaml:"dashboard"`
	Forecast  Forecast  `yaml:"forecast"`
	Panels    Panels    `yaml:"panels"`
	Daemon    Daemon    `yaml:"daemon"`
}

// Resolve produces the final config from defaults, YAML, env, and flags (in that order).
// configPath may be empty to auto-discover.
func Resolve(configPath string, flags Config) (Config, error) {
	c := Default()
	if p := findConfigPath(configPath); p != "" {
		yc, err := LoadYAML(p)
		if err != nil {
			return c, fmt.Errorf("cannot read the config file %s: %w", p, err)
		}
		c = Overlay(c, yc)
	}
	c = Overlay(c, FromEnv())
	c = Overlay(c, flags)
	return c, nil
}

// Default returns the settings for when nothing is given.
func Default() Config {
	return Config{
		Port:      502,
		UnitID:    1,
		Interval:  2 * time.Second,
		Timeout:   5 * time.Second,
		Output:    "json",
		Dashboard: defaultDashboard(),
		Daemon:    defaultDaemon(),
	}
}

// Overlay merges b onto a. String fields overlay if non-empty. Int/Duration overlay if >0.
func Overlay(a, b Config) Config {
	c := a
	if b.Host != "" {
		c.Host = b.Host
	}
	if b.Port > 0 {
		c.Port = b.Port
	}
	if b.UnitID > 0 {
		c.UnitID = b.UnitID
	}
	if b.Interval > 0 {
		c.Interval = b.Interval
	}
	if b.Timeout > 0 {
		c.Timeout = b.Timeout
	}
	if b.Output != "" {
		c.Output = b.Output
	}
	c.Dashboard = c.Dashboard.overlay(b.Dashboard)
	c.Forecast = c.Forecast.overlay(b.Forecast)
	if len(b.Panels) > 0 {
		c.Panels = b.Panels
	}
	c.Daemon = c.Daemon.overlay(b.Daemon)
	return c
}

// FromEnv returns the settings in the environment. Values that cannot be right count as not given.
func FromEnv() Config {
	c := Config{Dashboard: dashboardFromEnv(), Forecast: forecastFromEnv(), Daemon: daemonFromEnv()}
	if v := strings.TrimSpace(os.Getenv("SUNGROW_HOST")); v != "" {
		c.Host = v
	}
	if v := strings.TrimSpace(os.Getenv("SUNGROW_PORT")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			c.Port = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("SUNGROW_UNIT")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= 255 {
			c.UnitID = uint8(n)
		}
	}
	if v := strings.TrimSpace(os.Getenv("SUNGROW_INTERVAL")); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			c.Interval = d
		}
	}
	if v := strings.TrimSpace(os.Getenv("SUNGROW_TIMEOUT")); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			c.Timeout = d
		}
	}
	if v := strings.TrimSpace(os.Getenv("SUNGROW_OUTPUT")); v != "" {
		c.Output = v
	}
	return c
}

// LoadYAML returns the settings in a file.
func LoadYAML(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var c Config
	if err := yaml.Unmarshal(b, &c); err != nil {
		return Config{}, err
	}
	return c, nil
}

func findConfigPath(provided string) string {
	if provided != "" {
		return provided
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		p := filepath.Join(xdg, "sungrow-manager", "config.yaml")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		p := filepath.Join(home, ".config", "sungrow-manager", "config.yaml")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// ValidateHost checks what is needed to connect to the inverter.
func ValidateHost(c Config) error {
	if strings.TrimSpace(c.Host) == "" {
		return errors.New("no inverter address is set; run 'sungrowctl setup', or use --host or SUNGROW_HOST")
	}
	if c.Port <= 0 || c.Port > 65535 {
		return fmt.Errorf("invalid port: %d", c.Port)
	}
	return nil
}
