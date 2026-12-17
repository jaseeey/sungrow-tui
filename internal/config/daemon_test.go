package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDaemonSettings(t *testing.T) {
	for _, name := range []string{"SUNGROW_DAEMON", "SUNGROW_DAEMON_LISTEN", "SUNGROW_DAEMON_DATA", "STATE_DIRECTORY"} {
		t.Setenv(name, "")
	}
	t.Setenv("SUNGROW_DAEMON_PASSWORD", "from-the-environment")
	t.Setenv("XDG_STATE_HOME", "/state")
	path := filepath.Join(t.TempDir(), "config.yaml")
	_ = os.WriteFile(path, []byte("daemon:\n  address: server\n  password: from-the-file\n"), 0o600)
	c, err := Resolve(path, Config{})
	if err != nil || c.Daemon != (Daemon{Address: "server", Password: "from-the-environment", Listen: ":8765"}) {
		t.Errorf("daemon = %+v, %v", c.Daemon, err)
	}
	if dir, _ := c.Daemon.DataPath(); dir != "/state/sungrow-manager" {
		t.Errorf("folder = %q", dir)
	}
	if err := c.Daemon.Validate(); err != nil {
		t.Error(err)
	}
	if (Daemon{Password: "short"}).Validate() == nil || (Daemon{}).Validate() == nil {
		t.Error("a weak password is accepted")
	}
}

func TestDaemonHostPort(t *testing.T) {
	for address, want := range map[string]string{"server": "server:8765", "server:80": "server:80", "::1": "[::1]:8765", "[::1]": "[::1]:8765", "[::1]:80": "[::1]:80"} {
		if got := (Daemon{Address: address}).HostPort(); got != want {
			t.Errorf("%s: %s, want %s", address, got, want)
		}
	}
}

func TestDaemonOnThisComputer(t *testing.T) {
	for listen, want := range map[string]string{":9000": "127.0.0.1:9000", "0.0.0.0:9000": "127.0.0.1:9000", "192.168.1.5:8765": "192.168.1.5:8765", "": "127.0.0.1:8765"} {
		if got := (Daemon{Address: ThisComputer, Listen: listen}).HostPort(); got != want {
			t.Errorf("listening on %q: %s, want %s", listen, got, want)
		}
	}
}

func TestResolveReportsABrokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	_ = os.WriteFile(path, []byte("host: [\n"), 0o600)
	if _, err := Resolve(path, Config{}); err == nil {
		t.Error("it is ignored")
	}
}

func TestEditHidesThePassword(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	_ = os.WriteFile(path, []byte("daemon:\n  password: secret\n"), 0o644)
	if err := Edit(path, Change{Path: []string{"host"}, Value: "10.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", info.Mode())
	}
}
