package main

import (
	"bufio"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/jaseeey/sungrow-tui/internal/config"
	"github.com/jaseeey/sungrow-tui/internal/daemon"
	"github.com/jaseeey/sungrow-tui/internal/discover"
	"github.com/jaseeey/sungrow-tui/internal/forecast"
)

const mostChoices = 10

// settingNames are the environment variables that take the place of what setup saves.
var settingNames = []string{
	"SUNGROW_HOST", "SUNGROW_PORT", "SUNGROW_UNIT", "SUNGROW_LOCATION", "SUNGROW_DAEMON", "SUNGROW_DAEMON_PASSWORD",
}

var errCancelled = errors.New("setup was cancelled, so nothing was saved")

// setup asks for the settings that the dashboard needs. Its functions reach the network.
type setup struct {
	in            *bufio.Reader
	out           io.Writer
	networks      func() ([]netip.Prefix, error)
	otherNetworks func(known []netip.Prefix) []netip.Prefix
	scan          func([]netip.Prefix) []discover.Inverter
	readSerial    func(host string) (string, error)
	places        func(town string) ([]forecast.Place, error)
	here          func() (forecast.Place, error)
	checkDaemon   func(config.Daemon) error
}

func runSetup(args []string) error {
	fs := newFlags("setup")
	defaults := config.Default()
	port := fs.Int("port", 0, fmt.Sprintf("Modbus TCP port to look for and save (default %d)", defaults.Port))
	unit := fs.Int("unit", 0, fmt.Sprintf("Modbus unit-id to look for and save (default %d)", defaults.UnitID))
	configPath := fs.String("config", "", "Config file path (~/.config/sungrow-tui/config.yaml if unset)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *port < 0 || *port > 65535 || *unit < 0 || *unit > 255 {
		return errors.New("the port goes up to 65535 and the unit up to 255")
	}
	path, err := config.EditPath(*configPath)
	if err != nil {
		return err
	}
	saved, err := config.LoadYAML(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("cannot read %s: %w", path, err)
	}
	c := config.Overlay(config.Overlay(defaults, saved), config.FromEnv())
	c = config.Overlay(c, config.Config{Port: *port, UnitID: uint8(*unit)})
	s := setup{
		in:            bufio.NewReader(os.Stdin),
		out:           os.Stdout,
		networks:      discover.Networks,
		otherNetworks: discover.OtherNetworks,
		scan:          func(n []netip.Prefix) []discover.Inverter { return discover.Scan(n, c.Port, c.UnitID) },
		readSerial:    func(host string) (string, error) { return discover.ReadSerial(host, c.Port, c.UnitID) },
		places:        forecast.Places,
		here:          forecast.Here,
		checkDaemon: func(d config.Daemon) error {
			return daemon.NewClient(d.HostPort(), d.Password, c.Timeout).Check()
		},
	}
	changes, err := s.ask(saved)
	if err != nil {
		return err
	}
	if *port > 0 {
		changes = append(changes, config.Change{Path: []string{"port"}, Value: *port})
	}
	if *unit > 0 {
		changes = append(changes, config.Change{Path: []string{"unit"}, Value: *unit})
	}
	if len(changes) == 0 {
		fmt.Println("\nNothing has changed.")
		return nil
	}
	if err := config.Edit(path, changes...); err != nil {
		return err
	}
	fmt.Printf("\nSaved to %s\n", path)
	for _, name := range settingNames {
		if os.Getenv(name) != "" {
			fmt.Printf("%s is set on this computer and is used instead of what the file says.\n", name)
		}
	}
	var option string
	if *configPath != "" {
		option = fmt.Sprintf(" --config %q", path)
	}
	if c, err := config.LoadYAML(path); err == nil && c.Daemon.Address == config.ThisComputer {
		fmt.Printf("Run 'sungrowctl serve%s' to start the daemon, or see the README to have it always running.\n", option)
		address := "this computer's address"
		if _, port, err := net.SplitHostPort(c.Daemon.HostPort()); err == nil && c.Daemon.Listen != "" {
			address += ", followed by :" + port
		}
		fmt.Printf("On your other computers, run setup and enter %s, with this password: %s\n", address, c.Daemon.Password)
	}
	fmt.Printf("Run 'sungrowctl dash%s' to open the dashboard.\n", option)
	return nil
}

// ask returns what to change in the saved settings.
func (s setup) ask(saved config.Config) ([]config.Change, error) {
	changes, err := s.askDaemon(saved.Daemon)
	if err != nil || isElsewhere(saved.Daemon, changes) {
		return changes, err
	}
	host, err := s.askHost(saved.Host)
	if err != nil {
		return nil, err
	}
	if host != saved.Host {
		changes = append(changes, config.Change{Path: []string{"host"}, Value: host})
	}
	location, name, err := s.askLocation(saved.Forecast.Location)
	if err != nil {
		return nil, err
	}
	if location != saved.Forecast.Location {
		change := config.Change{Path: []string{"forecast", "location"}, Value: location, Comment: &name}
		changes = append(changes, change)
	}
	if location == "" { // the panels are compared with the sunlight there
		return changes, nil
	}
	panels, err := s.askPanels(saved.Panels)
	if err != nil {
		return nil, err
	}
	if !slices.Equal(panels, saved.Panels) {
		changes = append(changes, config.Change{Path: []string{"panels"}, Value: panels})
	}
	return changes, nil
}

// askDaemon asks whether a daemon reads the inverter, here or on another computer.
func (s setup) askDaemon(current config.Daemon) ([]config.Change, error) {
	s.say("A daemon on a computer that is always on can record the inverter and learn from it. It is optional.")
	isHere, choices := current.Address == config.ThisComputer, "[y/N]"
	if isHere {
		choices = "[Y/n]"
	}
	answer, err := s.read("Run the daemon on this computer? " + choices + " ")
	if err != nil {
		return nil, err
	}
	if isYes(answer) || isHere && answer == "" {
		next := current
		next.Address = config.ThisComputer
		if next.Validate() != nil {
			next.Password = rand.Text()
		}
		return daemonChanges(current, next), nil
	}
	prompt := "Address of a daemon on another computer (Enter for none): "
	if current.Address != "" && !isHere {
		prompt = fmt.Sprintf("Address of a daemon on another computer (- for none, Enter to keep %s): ", current.Address)
	}
	for {
		next := current
		answer, err := s.read(prompt)
		if err != nil {
			return nil, err
		}
		if answer == "" && !isHere {
			return nil, nil
		}
		if answer == "" || answer == "-" {
			next.Address = ""
			return daemonChanges(current, next), nil
		}
		next.Address = answer
		password, err := s.read("Its password, which setup showed on that computer: ")
		if err != nil {
			return nil, err
		}
		if password != "" {
			next.Password = password
		}
		if err = s.checkDaemon(next); err == nil {
			s.say("The daemon answers.")
			return daemonChanges(current, next), nil
		}
		s.say("%v", err)
		answer, err = s.read("Use it anyway? [y/N] ")
		if err != nil {
			return nil, err
		}
		if isYes(answer) {
			return daemonChanges(current, next), nil
		}
	}
}

func daemonChanges(before, after config.Daemon) []config.Change {
	var changes []config.Change
	if after.Address != before.Address {
		changes = append(changes, config.Change{Path: []string{"daemon", "address"}, Value: after.Address})
	}
	if after.Password != before.Password {
		changes = append(changes, config.Change{Path: []string{"daemon", "password"}, Value: after.Password})
	}
	return changes
}

// isElsewhere reports whether another computer runs the daemon, which then has the inverter's address and the town.
func isElsewhere(saved config.Daemon, changes []config.Change) bool {
	address := saved.Address
	for _, c := range changes {
		if c.Path[1] == "address" {
			address = c.Value.(string)
		}
	}
	return address != "" && address != config.ThisComputer
}

func (s setup) askHost(current string) (string, error) {
	prompt := "Inverter address (Enter to scan your network): "
	if current != "" {
		prompt = fmt.Sprintf("Inverter address (Enter to keep %s, ? to scan your network): ", current)
	}
	for {
		answer, err := s.read(prompt)
		if err != nil {
			return "", err
		}
		var host string
		switch {
		case answer == "" && current != "":
			return current, nil
		case answer == "" || answer == "?":
			host, err = s.scanNearby()
		case strings.Contains(answer, "/"):
			host, err = s.scanNetwork(answer)
		default:
			host, err = s.checkHost(answer)
		}
		if host != "" || err != nil {
			return host, err
		}
	}
}

// scanNearby scans the networks of this computer, and then others in the home when there is no inverter.
func (s setup) scanNearby() (string, error) {
	networks, err := s.networks()
	if err != nil {
		s.say("%v", err)
		return "", nil
	}
	found := s.scanAll(networks)
	if len(found) == 0 {
		s.say("No inverter on this computer's network. Looking for other networks in your home…")
		found = s.scanAll(s.otherNetworks(networks))
	}
	return s.chooseHost(found)
}

func (s setup) scanNetwork(text string) (string, error) {
	network, err := discover.ParseNetwork(text)
	if err != nil {
		s.say("%v", err)
		return "", nil
	}
	return s.chooseHost(s.scanAll([]netip.Prefix{network}))
}

func (s setup) scanAll(networks []netip.Prefix) []discover.Inverter {
	if len(networks) == 0 {
		return nil
	}
	var names []string
	for _, n := range networks {
		names = append(names, n.String())
	}
	s.say("Scanning %s…", strings.Join(names, ", "))
	return s.scan(networks)
}

// chooseHost returns nothing when there is no inverter or the user wants none of them.
func (s setup) chooseHost(found []discover.Inverter) (string, error) {
	if len(found) == 0 {
		s.say("No inverter answered. Check that Modbus TCP is on and that no other dashboard is connected to it.")
		s.say("You can also type its address, or a network to scan, such as 192.168.1.0/24.")
		return "", nil
	}
	var choices []string
	for _, i := range found {
		choices = append(choices, fmt.Sprintf("Sungrow inverter at %s (serial %s)", i.Host, i.Serial))
	}
	n, err := s.choose(choices)
	if err != nil || n < 0 {
		return "", err
	}
	return found[n].Host, nil
}

func (s setup) checkHost(host string) (string, error) {
	serial, err := s.readSerial(host)
	if err == nil {
		s.say("Found a Sungrow inverter (serial %s).", serial)
		return host, nil
	}
	s.say("No Sungrow inverter answered there: %v", err)
	answer, err := s.read("Use it anyway? [y/N] ")
	if err != nil || !isYes(answer) {
		return "", err
	}
	return host, nil
}

func (s setup) askLocation(current string) (location, name string, err error) {
	s.say("\nThe solar forecast needs a town. Its name is sent to Open-Meteo to find it.")
	s.say("Guessing it instead shows your internet address to GeoJS.")
	prompt := "Town (? to guess it from your internet connection, Enter to skip): "
	if current != "" {
		prompt = fmt.Sprintf("Town (? to guess it from your internet connection, - for no forecast, Enter to keep %s): ", current)
	}
	for {
		answer, err := s.read(prompt)
		if err != nil {
			return "", "", err
		}
		var places []forecast.Place
		switch answer {
		case "":
			return current, "", nil
		case "-":
			return "", "", nil
		case "?":
			var place forecast.Place
			place, err = s.here()
			places = []forecast.Place{place}
		default:
			places, err = s.places(answer)
		}
		if err != nil {
			s.say("%v", err)
			continue
		}
		var choices []string
		for _, p := range places[:min(len(places), mostChoices)] {
			choice := p.Name
			if isTown(p) {
				choice += fmt.Sprintf(" (%s)", p.Coordinates())
			}
			choices = append(choices, choice)
		}
		if len(places) > mostChoices {
			s.say("These are the first %d. Add the state or country, as in Springfield, Illinois, to narrow it down.", mostChoices)
		}
		n, err := s.choose(choices)
		if err != nil {
			return "", "", err
		}
		if n >= 0 {
			if isTown(places[n]) {
				name = places[n].Name
			}
			return places[n].Coordinates(), name, nil
		}
	}
}

// isTown reports whether a place has a name, instead of the coordinates that were typed.
func isTown(p forecast.Place) bool {
	return strings.ContainsFunc(p.Name, unicode.IsLetter)
}

// choose returns the index of the chosen option, or -1 for none.
func (s setup) choose(options []string) (int, error) {
	if len(options) == 1 {
		s.say("Found %s", options[0])
		answer, err := s.read("Use it? [Y/n] ")
		if err != nil || answer != "" && !isYes(answer) {
			return -1, err
		}
		return 0, nil
	}
	for i, option := range options {
		s.say("%3d. %s", i+1, option)
	}
	for {
		answer, err := s.read(fmt.Sprintf("Which one? (1-%d, Enter for none) ", len(options)))
		if err != nil || answer == "" {
			return -1, err
		}
		if n, err := strconv.Atoi(answer); err == nil && n >= 1 && n <= len(options) {
			return n - 1, nil
		}
	}
}

func (s setup) read(prompt string) (string, error) {
	fmt.Fprint(s.out, prompt)
	line, err := s.in.ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(s.out)
		return "", errCancelled
	}
	return strings.TrimSpace(line), nil
}

func (s setup) say(format string, args ...any) {
	fmt.Fprintf(s.out, format+"\n", args...)
}

func isYes(answer string) bool {
	return strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes")
}
