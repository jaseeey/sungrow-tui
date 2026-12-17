package main

import (
	"bufio"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jaseeey/sungrow-tui/internal/config"
	"github.com/jaseeey/sungrow-tui/internal/discover"
	"github.com/jaseeey/sungrow-tui/internal/forecast"
)

const (
	password        = "the-right-password"
	inIllinois      = "forecast.location=39.8, -89.6 # Springfield, Illinois, US"
	inMassachusetts = "forecast.location=42.1, -72.6 # Springfield, Massachusetts, US"
)

var (
	illinois      = forecast.Place{Name: "Springfield, Illinois, US", Latitude: 39.8, Longitude: -89.6}
	massachusetts = forecast.Place{Name: "Springfield, Massachusetts, US", Latitude: 42.1, Longitude: -72.6}
)

func TestSetup(t *testing.T) {
	one := []discover.Inverter{{Host: "10.0.0.5", Serial: "A2340000005"}}
	two := append(one, discover.Inverter{Host: "10.0.0.6", Serial: "A2340000006"})
	other := []discover.Inverter{{Host: "192.168.1.7", Serial: "A2340000007"}}
	saved := config.Config{Host: "10.0.0.1", Forecast: config.Forecast{Location: "Old Town"}}
	withPanels := saved
	withPanels.Panels = config.Panels{{KW: 10, Tilt: 20, Direction: 45}}
	for name, c := range map[string]struct {
		saved     config.Config
		inverters []discover.Inverter
		answers   []string
		want      string
	}{
		"scan and skip the town": {config.Config{}, one, []string{"", "", "", "", ""}, "host=10.0.0.5"},
		"choose an inverter":     {config.Config{}, two, []string{"", "", "", "3", "2", ""}, "host=10.0.0.6"},
		"refuse, then type":      {config.Config{}, one, []string{"", "", "", "n", "10.0.0.9", ""}, "host=10.0.0.9"},
		"none found, then type":  {config.Config{}, nil, []string{"", "", "", "10.0.0.9", ""}, "host=10.0.0.9"},
		"no answer, then use it": {config.Config{}, nil, []string{"", "", "10.0.0.8", "", "10.0.0.7", "y", ""}, "host=10.0.0.7"},
		"keep everything":        {saved, nil, []string{"", "", "", "", ""}, ""},
		"scan another network": {
			config.Config{}, other, []string{"", "", "8.8.8.0/24", "192.168.0.0/16", "192.168.1.0/24", "", ""}, "host=192.168.1.7",
		},
		"find another network": {config.Config{}, other, []string{"", "", "", "", ""}, "host=192.168.1.7"},
		"scan again":           {saved, one, []string{"", "", "?", "y", "", ""}, "host=10.0.0.5"},
		"choose a town":        {saved, nil, []string{"", "", "", "Springfield", "1", ""}, inIllinois},
		"a full name":          {saved, nil, []string{"", "", "", "Springfield, Illinois, US", "", ""}, inIllinois},
		"guess the town":       {saved, nil, []string{"", "", "", "?", "", ""}, inMassachusetts},
		"a wrong guess, then type": {
			saved, nil, []string{"", "", "", "?", "n", "Nowhere", "Springfield", "", "Springfield", "2", ""}, inMassachusetts,
		},
		"coordinates": {saved, nil, []string{"", "", "", "1.23, 4.56", "", ""}, "forecast.location=1.2, 4.6"},
		"no forecast": {saved, nil, []string{"", "", "", "-"}, "forecast.location="},
		"panels": {
			saved, nil, []string{"", "", "", "", "0", "6600", "10 kW", "up", "North", "steep", "22.5", ""},
			"panels=10 kW [{10 22.5 0}]",
		},
		"panels that face two ways": {
			saved, nil, []string{"", "", "", "", "10", "nw", "20", "6.6", "90", "0", ""},
			"panels=10 + 6.6 kW [{10 20 315} {6.6 0 90}]",
		},
		"panels that face every way": {saved, nil, []string{"", "", "", "", "19.8", ""}, "panels=19.8 kW [{19.8 0 0}]"},
		"keep the panels":            {withPanels, nil, []string{"", "", "", "", ""}, ""},
		"forget the panels":          {withPanels, nil, []string{"", "", "", "", "-"}, "panels= kW []"},
	} {
		if got, out, err := answering(c.saved, c.inverters, c.answers...); err != nil || got != c.want {
			t.Errorf("%s: changes %q, %v, want %q:\n%s", name, got, err, c.want, out)
		}
	}
}

func TestSetupWithADaemon(t *testing.T) {
	away := config.Config{Daemon: config.Daemon{Address: "10.0.0.2", Password: password}}
	here := config.Config{Host: "10.0.0.1", Daemon: config.Daemon{Address: config.ThisComputer, Password: password}}
	for name, c := range map[string]struct {
		saved   config.Config
		answers []string
		want    string
	}{
		"on another computer": {
			config.Config{}, []string{"", "10.0.0.2", password},
			"daemon.address=10.0.0.2; daemon.password=" + password,
		},
		"a wrong password, then ok": {
			config.Config{}, []string{"", "10.0.0.2", "wrong", "n", "10.0.0.2", password},
			"daemon.address=10.0.0.2; daemon.password=" + password,
		},
		"use it while it is off": {
			config.Config{}, []string{"n", "10.0.0.3", password, "y"},
			"daemon.address=10.0.0.3; daemon.password=" + password,
		},
		"keep it":              {away, []string{"", ""}, ""},
		"stop using it":        {away, []string{"", "-", "10.0.0.9", ""}, "daemon.address=; host=10.0.0.9"},
		"keep it here":         {here, []string{"", "", ""}, ""},
		"stop running it here": {here, []string{"n", "", "", ""}, "daemon.address="},
		"move it here":         {away, []string{"y", "10.0.0.9", ""}, "daemon.address=127.0.0.1; host=10.0.0.9"},
	} {
		if got, out, err := answering(c.saved, nil, c.answers...); err != nil || got != c.want {
			t.Errorf("%s: changes %q, %v, want %q:\n%s", name, got, err, c.want, out)
		}
	}
	first, _, err := answering(config.Config{}, nil, "y", "10.0.0.9", "")
	second, _, secondErr := answering(config.Config{}, nil, "y", "10.0.0.9", "")
	if err != nil || secondErr != nil || first == second {
		t.Errorf("two new daemons here: %q, %v and %q, %v, want different passwords", first, err, second, secondErr)
	}
	created, hasAddress := strings.CutPrefix(first, "daemon.address=127.0.0.1; daemon.password=")
	created, hasHost := strings.CutSuffix(created, "; host=10.0.0.9")
	if !hasAddress || !hasHost || (config.Daemon{Password: created}).Validate() != nil {
		t.Errorf("a new daemon here: %q, want its address, a strong password and the host", first)
	}
}

func TestSetupCanBeCancelled(t *testing.T) {
	if got, out, err := answering(config.Config{}, nil, "", "", "10.0.0.9"); !errors.Is(err, errCancelled) || got != "" {
		t.Errorf("changes %q, %v, want none and %v:\n%s", got, err, errCancelled, out)
	}
}

// answering runs setup with one answer on each line.
func answering(saved config.Config, inverters []discover.Inverter, answers ...string) (string, string, error) {
	var out strings.Builder
	s := setup{
		in:            bufio.NewReader(strings.NewReader(strings.Join(answers, "\n") + "\n")),
		out:           &out,
		networks:      func() ([]netip.Prefix, error) { return []netip.Prefix{netip.MustParsePrefix("10.0.0.0/24")}, nil },
		otherNetworks: func([]netip.Prefix) []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24")} },
		scan: func(networks []netip.Prefix) []discover.Inverter {
			return slices.DeleteFunc(slices.Clone(inverters), func(i discover.Inverter) bool {
				return !networks[0].Contains(netip.MustParseAddr(i.Host))
			})
		},
		readSerial: func(host string) (string, error) {
			if host == "10.0.0.9" {
				return "A2340000009", nil
			}
			return "", errors.New("connection refused")
		},
		places: func(town string) ([]forecast.Place, error) {
			switch town {
			case "Springfield":
				return []forecast.Place{illinois, massachusetts}, nil
			case illinois.Name:
				return []forecast.Place{illinois}, nil
			case "1.23, 4.56":
				return []forecast.Place{{Name: town, Latitude: 1.2, Longitude: 4.6}}, nil
			}
			return nil, forecast.ErrLocation
		},
		here: func() (forecast.Place, error) { return massachusetts, nil },
		checkDaemon: func(d config.Daemon) error {
			if d.HostPort() != "10.0.0.2:8765" || d.Password != password {
				return errors.New("cannot reach the daemon")
			}
			return nil
		},
	}
	changes, err := s.ask(saved)
	var text []string
	for _, c := range changes {
		line := fmt.Sprintf("%s=%v", strings.Join(c.Path, "."), c.Value)
		if panels, isPanels := c.Value.(config.Panels); isPanels {
			line += fmt.Sprintf(" %v", []config.PanelGroup(panels))
		}
		if c.Comment != nil && *c.Comment != "" {
			line += " # " + *c.Comment
		}
		text = append(text, line)
	}
	return strings.Join(text, "; "), out.String(), err
}

func TestRunSetupSavesThePortAndUnit(t *testing.T) {
	for _, name := range settingNames {
		t.Setenv(name, "")
	}
	path, answers := filepath.Join(t.TempDir(), "config.yaml"), filepath.Join(t.TempDir(), "answers")
	run := func(text string) (config.Config, error) {
		_ = os.WriteFile(path, []byte("host: 10.0.0.1\n"), 0o600)
		_ = os.WriteFile(answers, []byte(text), 0o600)
		file, err := os.Open(answers)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		stdin := os.Stdin
		defer func() { os.Stdin = stdin }()
		os.Stdin = file
		err = runSetup([]string{"--config", path, "--port", "1502", "--unit", "2"})
		c, _ := config.LoadYAML(path)
		return c, err
	}
	if c, err := run("\n\n\n\n"); err != nil || c.Host != "10.0.0.1" || c.Port != 1502 || c.UnitID != 2 {
		t.Errorf("config = %+v, %v, want host 10.0.0.1, port 1502 and unit 2", c, err)
	}
	if c, err := run("\n\n\n"); !errors.Is(err, errCancelled) || c.Port != 0 {
		t.Errorf("after cancelling: %+v, %v, want no port and %v", c, err, errCancelled)
	}
}

func TestRunSetupStartsWithoutAFile(t *testing.T) {
	for _, name := range settingNames {
		t.Setenv(name, "")
	}
	path := filepath.Join(t.TempDir(), "new", "config.yaml")
	stdin := os.Stdin
	t.Cleanup(func() { os.Stdin = stdin })
	empty, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer empty.Close()
	os.Stdin = empty
	if err := runSetup([]string{"--config", path}); !errors.Is(err, errCancelled) {
		t.Errorf("runSetup without a file or answers = %v, want %v", err, errCancelled)
	}
}
