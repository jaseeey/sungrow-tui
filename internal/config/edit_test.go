package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestEditKeepsTheRest(t *testing.T) {
	town := "Springfield, Illinois, US"
	text, c := edit(t, `# my house
host: 10.0.0.1 # in the garage
interval: 5s

dashboard:
  # earlier in summer
  morning: 06:30
forecast:
  location: Old Town # gone
future: kept
`, Change{Path: []string{"host"}, Value: "10.0.0.2"}, Change{Path: []string{"port"}, Value: 1502},
		Change{Path: []string{"forecast", "location"}, Value: "39.8, -89.6", Comment: &town})
	want := Config{Host: "10.0.0.2", Port: 1502, Interval: 5 * time.Second}
	want.Dashboard.Morning, want.Forecast.Location = "06:30", "39.8, -89.6"
	if !reflect.DeepEqual(c, want) {
		t.Errorf("config = %+v, want %+v", c, want)
	}
	for _, want := range []string{
		"# my house", "10.0.0.2 # in the garage", "# earlier in summer", "39.8, -89.6 # " + town, "future: kept",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "gone") {
		t.Errorf("the old town is still there:\n%s", text)
	}
}

func TestEditFilesWithoutSettings(t *testing.T) {
	for _, before := range []string{
		"", "# just a note", "# a note\n\n", "---\n", "{}\n", "null\n", "forecast:\n", "forecast: # off\n",
	} {
		host := Change{Path: []string{"host"}, Value: "10.0.0.2"}
		text, c := edit(t, before, host, Change{Path: []string{"forecast", "location"}, Value: "1.0, 2.0"})
		if c.Host != "10.0.0.2" || c.Forecast.Location != "1.0, 2.0" {
			t.Errorf("%q became %+v, want both settings:\n%s", before, c, text)
		}
		if strings.Contains(before, "note") && !strings.Contains(text, "note") {
			t.Errorf("%q lost its note:\n%s", before, text)
		}
	}
}

func TestEditTurnsOffAndOn(t *testing.T) {
	off := Change{Path: []string{"forecast", "location"}, Value: ""}
	on := Change{Path: []string{"forecast", "location"}, Value: "1.0, 2.0"}
	text, c := edit(t, "host: a\nforecast:\n  # mine\n  location: b\n  # later\n", off)
	if c.Forecast.Location != "" || c.Host != "a" || !strings.Contains(text, "# mine") || !strings.Contains(text, "# later") {
		t.Errorf("config = %+v, want host a, no location and both notes:\n%s", c, text)
	}
	if text, _ := edit(t, "forecast: {}\n", on); text != "forecast:\n  location: 1.0, 2.0\n" {
		t.Errorf("became %q, want the location below forecast", text)
	}
	if _, c := edit(t, "x: &x {location: b}\nforecast:\n  <<: *x\n", off); c.Forecast.Location != "" {
		t.Errorf("a shared location stays: %+v", c)
	}
}

func edit(t *testing.T, before string, changes ...Change) (string, Config) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Edit(path, changes...); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	c, err := LoadYAML(path)
	if err != nil {
		t.Fatalf("%v:\n%s", err, after)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode())
	}
	return string(after), c
}

func TestEditLeavesBrokenFilesAlone(t *testing.T) {
	for _, before := range []string{"host: [", "- a list\n", "host: a\nforecast: town\n", "host: a\n---\nhost: b\n"} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		_ = os.WriteFile(path, []byte(before), 0o644)
		if err := Edit(path, Change{Path: []string{"forecast", "location"}, Value: "b"}); err == nil {
			t.Errorf("%q was accepted", before)
		}
		if after, _ := os.ReadFile(path); string(after) != before {
			t.Errorf("%q became %q", before, after)
		}
	}
}

func TestEditFollowsLinks(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "dotfiles.yaml"), filepath.Join(dir, "config.yaml")
	_ = os.WriteFile(target, []byte("host: a\n"), 0o644)
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	if err := Edit(link, Change{Path: []string{"host"}, Value: "b"}); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(target); string(after) != "host: b\n" {
		t.Errorf("target = %q, want host b", after)
	}
	_ = os.Remove(target)
	if err := Edit(link, Change{Path: []string{"host"}, Value: "b"}); err == nil {
		t.Error("a link to nothing was replaced")
	}
}

func TestEditPath(t *testing.T) {
	home, xdg := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	inXDG := filepath.Join(xdg, "sungrow-manager", "config.yaml")
	inHome := filepath.Join(home, ".config", "sungrow-manager", "config.yaml")
	if got, _ := EditPath(""); got != inXDG {
		t.Errorf("new file = %q, want %q", got, inXDG)
	}
	if err := Edit(inHome, Change{Path: []string{"host"}, Value: "a"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := EditPath(""); got != inHome {
		t.Errorf("file in use = %q, want %q", got, inHome)
	}
	if got, _ := EditPath("other.yaml"); got != "other.yaml" {
		t.Errorf("given file = %q, want other.yaml", got)
	}
}
