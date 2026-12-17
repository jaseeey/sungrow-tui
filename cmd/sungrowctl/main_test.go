package main

import (
	"strings"
	"testing"
)

func TestProbeRefusesRegistersThatDoNotExist(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "") // so that the settings of this computer are not used
	for _, flags := range []string{"--start 0", "--start 65536", "--start 70000", "--start 65535 --count 2"} {
		args := append([]string{"--host", "127.0.0.1", "--port", "1", "--type", "input"}, strings.Fields(flags)...)
		if err := runProbe(args); err == nil || !strings.Contains(err.Error(), "--start") {
			t.Errorf("runProbe(%s) = %v, want an error about --start", flags, err)
		}
	}
}
