// Sungrowctl shows and records what a Sungrow hybrid inverter does, and can charge or discharge its battery.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"math"
	"os"
	"strings"
	"time"

	"github.com/jaseeey/sungrow-tui/internal/build"
	"github.com/jaseeey/sungrow-tui/internal/config"
	"github.com/jaseeey/sungrow-tui/internal/control"
	"github.com/jaseeey/sungrow-tui/internal/daemon"
	"github.com/jaseeey/sungrow-tui/internal/forecast"
	"github.com/jaseeey/sungrow-tui/internal/logging"
	"github.com/jaseeey/sungrow-tui/internal/modbus"
	"github.com/jaseeey/sungrow-tui/internal/output"
	"github.com/jaseeey/sungrow-tui/internal/poller"
	"github.com/jaseeey/sungrow-tui/internal/sungrow"
	"github.com/jaseeey/sungrow-tui/internal/tui"
)

const mostRegisters = 125 // in one Modbus request

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}
	run, isKnown := map[string]func(args []string) error{
		"setup":   runSetup,
		"ping":    runPing,
		"limit":   runLimit,
		"metrics": runMetrics,
		"watch":   runWatch,
		"probe":   runProbe,
		"dash":    runDash,
		"serve":   runServe,
		"version": runVersion,
		"update":  runUpdate,
	}[os.Args[1]]
	if !isKnown {
		usage()
		os.Exit(1)
	}
	if err := run(os.Args[2:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `sungrowctl <command> [flags]

Commands:
  setup		Find the inverter or a daemon, and set the forecast's town and the panels
  ping		Read and print device serial
  limit get	Read export limit enable/value
  metrics	Single-shot metrics (JSON)
  watch		Stream metrics
  probe		Read-only register dump
  dash		Interactive dashboard (full-screen); --control allows charging and discharging
  serve		Record the inverter around the clock for dashboards to use
  version	Print the version of this program
  update	Replace this program with the latest release; --check only looks for one
`)
}

func runPing(args []string) error {
	_, reader, err := openInverter(newFlags("ping"), args)
	if err != nil {
		return err
	}
	defer reader.C.Close()
	serial, err := reader.ReadSerial()
	if err != nil {
		return err
	}
	fmt.Println(serial)
	return nil
}

func runLimit(args []string) error {
	if len(args) == 0 {
		return errors.New("limit requires a subcommand: get")
	}
	if args[0] != "get" {
		return errors.New("unsupported subcommand for limit: " + args[0])
	}
	_, reader, err := openInverter(newFlags("limit get"), args[1:])
	if err != nil {
		return err
	}
	defer reader.C.Close()
	limit, err := reader.ReadLimitStatus()
	if err != nil {
		return err
	}
	status := "disabled"
	if limit.IsEnabled {
		status = "enabled"
	}
	fmt.Printf("export_limit: %s\nlimit_kw: %.2f\n", status, limit.LimitKW)
	fmt.Printf("raw_enable: %d\nraw_limit: %d\n", limit.RawEnable, limit.RawLimit)
	return nil
}

func runMetrics(args []string) error {
	c, reader, err := openInverter(newFlags("metrics"), args)
	if err != nil {
		return err
	}
	defer reader.C.Close()
	m, err := reader.ReadMetrics()
	if err != nil {
		return err
	}
	return output.RenderJSON(os.Stdout, m, strings.EqualFold(c.Output, "json"))
}

func runWatch(args []string) error {
	c, reader, err := openInverter(newFlags("watch"), args)
	if err != nil {
		return err
	}
	isTable := !strings.EqualFold(c.Output, "json")
	if isTable {
		output.RenderMetricsTableHeader(os.Stdout)
	}
	onResult := func(m sungrow.Metrics) {
		if isTable {
			output.RenderMetricsRow(os.Stdout, m)
			return
		}
		if err := output.RenderJSON(os.Stdout, m, false); err != nil {
			reader.Logger.Warn("cannot write the reading", "err", err)
		}
	}
	onError := func(err error) { reader.Logger.Warn("poll error", "err", err) }
	poller.Run(c.Interval, reader.ReadMetrics, onResult, onError)
	return nil
}

func runProbe(args []string) error {
	fs := newFlags("probe")
	kind := fs.String("type", "", "Register type: holding|input (required)")
	start := fs.Uint("start", 0, "Start address (1-based)")
	count := fs.Uint("count", 1, fmt.Sprintf("Register count (max %d)", mostRegisters))
	_, reader, err := openInverter(fs, args, func() error {
		switch {
		case *kind != "holding" && *kind != "input":
			return errors.New("--type must be holding or input")
		case *count == 0 || *count > mostRegisters:
			return fmt.Errorf("--count must be 1..%d", mostRegisters)
		case *start == 0 || *start > math.MaxUint16+1-*count:
			return errors.New("--start must be at least 1, and the last register at most 65535")
		}
		return nil
	})
	if err != nil {
		return err
	}
	defer reader.C.Close()
	read := reader.C.ReadInput
	if *kind == "holding" {
		read = reader.C.ReadHolding
	}
	b, err := read(modbus.To0Based(uint16(*start)), uint16(*count))
	if err != nil {
		return err
	}
	for i := range int(*count) {
		v := sungrow.U16(b, i)
		fmt.Printf("%d\t%d\t0x%04X\n", int(*start)+i, v, v)
	}
	return nil
}

// openInverter parses the flags, runs any checks on them, and connects to the inverter that they or the settings name.
func openInverter(fs *flag.FlagSet, args []string, checks ...func() error) (config.Config, *sungrow.Reader, error) {
	o := commonFlags(fs)
	if err := fs.Parse(args); err != nil {
		return config.Config{}, nil, err
	}
	c, err := o.resolve()
	if err != nil {
		return c, nil, err
	}
	if err := config.ValidateHost(c); err != nil {
		return c, nil, err
	}
	for _, check := range checks {
		if err := check(); err != nil {
			return c, nil, err
		}
	}
	client, err := connect(c)
	if err != nil {
		return c, nil, err
	}
	return c, &sungrow.Reader{C: client, Logger: o.logger()}, nil
}

func runDash(args []string) error {
	fs := newFlags("dash")
	canControl := fs.Bool("control", false, "Connect straight to the inverter and allow charging and discharging the battery")
	isDirect := fs.Bool("direct", false, "Connect straight to the inverter instead of the daemon")
	o := commonFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := o.resolve()
	if err != nil {
		return err
	}
	if _, err := c.Dashboard.MorningTime(); err != nil {
		return err
	}
	if err := c.Panels.Validate(); err != nil {
		return err
	}
	if c.Daemon.Address != "" && !*isDirect && !*canControl && o.host == "" {
		client := daemon.NewClient(c.Daemon.HostPort(), c.Daemon.Password, c.Timeout)
		name := "through the daemon at " + c.Daemon.Address
		source := tui.Source{Name: name, Inverter: client, Forecast: client, History: client}
		source.DaemonVersion = client.DaemonVersion
		return tui.RunDashboard(source, c, nil)
	}
	if err := config.ValidateHost(c); err != nil {
		return err
	}
	// It is never closed, as that would wait for a read in progress. Exiting drops the connection anyway.
	client, err := connect(c)
	if err != nil {
		return err
	}
	source := tui.Source{Name: fmt.Sprintf("%s (unit %d)", c.Host, c.UnitID), Inverter: &sungrow.Reader{C: client}}
	if c.Forecast.Location != "" {
		path, err := forecast.MemoryPath(c.Host, c.Port, c.UnitID)
		if err != nil {
			return err
		}
		source.Forecast = forecast.New(c.Forecast.Location, path, c.Panels...)
	}
	if !*canControl {
		return tui.RunDashboard(source, c, nil)
	}
	path, err := control.SessionPath(c.Host, c.Port, c.UnitID)
	if err != nil {
		return err
	}
	controller, err := control.New(client, path)
	if err != nil {
		return err
	}
	return tui.RunDashboard(source, c, controller)
}

// runVersion prints what the update of an older version compares with the release, so it cannot change.
func runVersion([]string) error {
	fmt.Println("sungrowctl", build.Version())
	return nil
}

func connect(c config.Config) (*modbus.TCPClient, error) {
	client := modbus.NewTCPClient(c.Host, c.Port, c.UnitID, c.Timeout, c.Timeout)
	return client, client.Connect()
}

func newFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	return fs
}

// options holds the flags that most commands share.
type options struct {
	host, output, configPath string
	port, unit               int
	timeout, interval        time.Duration
	isVerbose                bool
}

func commonFlags(fs *flag.FlagSet) *options {
	var o options
	defaults := config.Default()
	fs.StringVar(&o.host, "host", "", "Inverter host/IP (or set SUNGROW_HOST)")
	fs.IntVar(&o.port, "port", 0, fmt.Sprintf("Modbus TCP port (default %d)", defaults.Port))
	fs.IntVar(&o.unit, "unit", 0, fmt.Sprintf("Modbus unit-id (default %d)", defaults.UnitID))
	fs.DurationVar(&o.timeout, "timeout", 0, fmt.Sprintf("Request timeout (default %v)", defaults.Timeout))
	fs.DurationVar(&o.interval, "interval", 0,
		fmt.Sprintf("Polling interval for watch, dash and serve (default %v)", defaults.Interval))
	fs.StringVar(&o.output, "o", "", "Output format: json|table")
	fs.BoolVar(&o.isVerbose, "v", false, "Verbose logging")
	fs.StringVar(&o.configPath, "config", "", "Config file path (~/.config/sungrow-tui/config.yaml if unset)")
	return &o
}

// resolve puts the flags over the other settings. Values that cannot be right count as not given.
func (o *options) resolve() (config.Config, error) {
	flags := config.Config{Host: o.host, Port: o.port, Timeout: o.timeout, Interval: o.interval, Output: o.output}
	if o.unit > 0 && o.unit <= 255 {
		flags.UnitID = uint8(o.unit)
	}
	return config.Resolve(o.configPath, flags)
}

func (o *options) logger() *slog.Logger {
	if o.isVerbose {
		return logging.New(slog.LevelDebug)
	}
	return logging.New(slog.LevelInfo)
}
