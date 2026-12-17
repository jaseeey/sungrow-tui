package config

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// ThisComputer is the address of a daemon that runs on the same computer.
const ThisComputer = "127.0.0.1"

const (
	daemonPort        = "8765"
	minPasswordLength = 12
)

// Daemon holds the settings of the background service, and of the dashboards that get their data from it.
type Daemon struct {
	Address  string `yaml:"address"`  // where dashboards find it, or empty to read the inverter directly
	Password string `yaml:"password"` // the same on both sides
	Listen   string `yaml:"listen"`   // the address and port it answers on
	Data     string `yaml:"data"`     // the folder it records in
}

func defaultDaemon() Daemon {
	return Daemon{Listen: ":" + daemonPort}
}

func daemonFromEnv() Daemon {
	return Daemon{
		Address:  strings.TrimSpace(os.Getenv("SUNGROW_DAEMON")),
		Password: strings.TrimSpace(os.Getenv("SUNGROW_DAEMON_PASSWORD")),
		Listen:   strings.TrimSpace(os.Getenv("SUNGROW_DAEMON_LISTEN")),
		Data:     strings.TrimSpace(os.Getenv("SUNGROW_DAEMON_DATA")),
	}
}

func (d Daemon) overlay(b Daemon) Daemon {
	for _, setting := range []struct {
		to   *string
		from string
	}{{&d.Address, b.Address}, {&d.Password, b.Password}, {&d.Listen, b.Listen}, {&d.Data, b.Data}} {
		if setting.from != "" {
			*setting.to = setting.from
		}
	}
	return d
}

// Validate checks what the daemon needs to run.
func (d Daemon) Validate() error {
	if len(d.Password) < minPasswordLength {
		return fmt.Errorf("the daemon needs a password of at least %d characters; run 'sungrowctl setup' "+
			"and answer y to running the daemon on this computer, which creates one", minPasswordLength)
	}
	return nil
}

// HostPort is the daemon's address with the usual port when it has none. On this computer it is where the daemon
// listens.
func (d Daemon) HostPort() string {
	if host, port, err := net.SplitHostPort(d.Listen); err == nil && d.Address == ThisComputer {
		if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
			host = ThisComputer
		}
		return net.JoinHostPort(host, port)
	}
	if _, _, err := net.SplitHostPort(d.Address); err == nil {
		return d.Address
	}
	return net.JoinHostPort(strings.Trim(d.Address, "[]"), daemonPort)
}

// DataPath is the folder to record in. A service manager can name one.
func (d Daemon) DataPath() (string, error) {
	if d.Data != "" {
		return d.Data, nil
	}
	if dir := os.Getenv("STATE_DIRECTORY"); dir != "" {
		return dir, nil
	}
	if dir := os.Getenv("XDG_STATE_HOME"); dir != "" {
		return filepath.Join(dir, "sungrow-manager"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "state", "sungrow-manager"), nil
}
