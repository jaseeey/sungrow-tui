package config

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestPanelsAreSavedAndLoaded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("host: a # mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := Panels{{KW: 10, Tilt: 22.5, Direction: 0}, {KW: 6.6, Tilt: 15, Direction: 270}}
	if err := Edit(path, Change{Path: []string{"panels"}, Value: want}); err != nil {
		t.Fatal(err)
	}
	c, err := Resolve(path, Config{})
	if err != nil || c.Host != "a" || !slices.Equal(c.Panels, want) || c.Panels.Validate() != nil {
		t.Errorf("config = %+v, %v, want host a and %v", c, err, want)
	}
	if c.Panels.KW() != 16.6 || c.Panels.String() != "10 + 6.6 kW" {
		t.Errorf("size = %v, %q, want 16.6 and 10 + 6.6 kW", c.Panels.KW(), c.Panels)
	}
	if err := Edit(path, Change{Path: []string{"panels"}, Value: Panels{}}); err != nil {
		t.Fatal(err)
	}
	if c, err := Resolve(path, Config{}); err != nil || len(c.Panels) != 0 {
		t.Errorf("panels = %v, %v, want none", c.Panels, err)
	}
}

func TestImpossiblePanelsAreRejected(t *testing.T) {
	for _, g := range []PanelGroup{
		{KW: 0}, {KW: 6600}, {KW: math.NaN()}, {KW: 5, Tilt: 91}, {KW: 5, Tilt: -1}, {KW: 5, Direction: 361},
	} {
		if (Panels{{KW: 5}, g}).Validate() == nil {
			t.Errorf("%+v is accepted, want an error", g)
		}
	}
}
