package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Dashboard holds the settings for the dashboard's warnings.
type Dashboard struct {
	Morning      string `yaml:"morning"`        // when solar takes over again, or empty to follow the sun
	ImportAlertW int    `yaml:"import_alert_w"` // how much has to come from the grid for a warning
}

func defaultDashboard() Dashboard {
	return Dashboard{ImportAlertW: 200}
}

func dashboardFromEnv() Dashboard {
	d := Dashboard{Morning: strings.TrimSpace(os.Getenv("SUNGROW_MORNING"))}
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("SUNGROW_IMPORT_ALERT_W"))); err == nil && n > 0 {
		d.ImportAlertW = n
	}
	return d
}

func (d Dashboard) overlay(b Dashboard) Dashboard {
	if b.Morning != "" {
		d.Morning = b.Morning
	}
	if b.ImportAlertW > 0 {
		d.ImportAlertW = b.ImportAlertW
	}
	return d
}

// MorningTime is the time of day that Morning stands for, or a usual one when it is not set.
func (d Dashboard) MorningTime() (time.Time, error) {
	if d.Morning == "" {
		d.Morning = "07:00"
	}
	t, err := time.Parse("15:04", d.Morning)
	if err != nil {
		return t, fmt.Errorf("invalid morning %q: use 24-hour time, such as 07:00", d.Morning)
	}
	return t, nil
}
