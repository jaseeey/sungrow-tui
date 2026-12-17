package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDashboardSettings(t *testing.T) {
	t.Setenv("SUNGROW_MORNING", "")
	t.Setenv("SUNGROW_IMPORT_ALERT_W", "")
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("dashboard:\n  morning: 06:30\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, _ := Resolve(path, Config{})
	if want := (Dashboard{Morning: "06:30", ImportAlertW: 200}); c.Dashboard != want {
		t.Errorf("from the file: %+v, want %+v", c.Dashboard, want)
	}
	t.Setenv("SUNGROW_MORNING", "08:15")
	t.Setenv("SUNGROW_IMPORT_ALERT_W", "500")
	c, _ = Resolve(path, Config{})
	if want := (Dashboard{Morning: "08:15", ImportAlertW: 500}); c.Dashboard != want {
		t.Errorf("from the environment: %+v, want %+v", c.Dashboard, want)
	}
}

func TestMorningTime(t *testing.T) {
	if at, err := defaultDashboard().MorningTime(); err != nil || at.Hour() != 7 || at.Minute() != 0 {
		t.Errorf("default morning = %v, %v, want 07:00", at, err)
	}
	for _, bad := range []string{"7am", "25:00"} {
		if _, err := (Dashboard{Morning: bad}).MorningTime(); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}
