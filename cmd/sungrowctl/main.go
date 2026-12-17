package main

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"sungrow-manager/internal/config"
	"sungrow-manager/internal/control"
	"sungrow-manager/internal/daemon"
	"sungrow-manager/internal/forecast"
	"sungrow-manager/internal/logging"
	mdb "sungrow-manager/internal/modbus"
	"sungrow-manager/internal/output"
	"sungrow-manager/internal/poller"
	sg "sungrow-manager/internal/sungrow"
	"sungrow-manager/internal/tui"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}
	sub := os.Args[1]
	switch sub {
	case "setup":
		must(runSetup(os.Args[2:]))
	case "ping":
		must(runPing(os.Args[2:]))
	case "limit":
		must(runLimit(os.Args[2:]))
	case "metrics":
		must(runMetrics(os.Args[2:]))
	case "watch":
		must(runWatch(os.Args[2:]))
	case "probe":
		must(runProbe(os.Args[2:]))
	case "dash":
		must(runDash(os.Args[2:]))
	case "serve":
		must(runServe(os.Args[2:]))
	default:
		usage()
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, "sungrowctl <command> [flags]\n\n")
	fmt.Fprintf(os.Stderr, "Commands:\n")
	fmt.Fprintf(os.Stderr, "  setup\t\tFind the inverter or a daemon, and set the forecast's town\n")
	fmt.Fprintf(os.Stderr, "  ping\t\tRead and print device serial\n")
	fmt.Fprintf(os.Stderr, "  limit get\tRead export limit enable/value\n")
	fmt.Fprintf(os.Stderr, "  metrics\tSingle-shot metrics (JSON/table)\n")
	fmt.Fprintf(os.Stderr, "  watch\t\tStream metrics\n")
	fmt.Fprintf(os.Stderr, "  probe\t\tRead-only register dump\n")
	fmt.Fprintf(os.Stderr, "  dash\t\tInteractive dashboard (full-screen); --control allows charging and discharging\n")
	fmt.Fprintf(os.Stderr, "  serve\t\tRecord the inverter around the clock for dashboards to use\n")
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func commonFlags(fs *flag.FlagSet) (host *string, port *int, unit *int, timeout *time.Duration, interval *time.Duration, outputFmt *string, verbose *bool, configPath *string) {
	host = fs.String("host", "", "Inverter host/IP (or set SUNGROW_HOST)")
	port = fs.Int("port", 0, "Modbus TCP port (default 502)")
	unit = fs.Int("unit", 0, "Modbus unit-id (default 1)")
	timeout = fs.Duration("timeout", 0, "Request timeout (default 5s)")
	interval = fs.Duration("interval", 0, "Polling interval for watch (default 2s)")
	outputFmt = fs.String("o", "", "Output format: json|table")
	verbose = fs.Bool("v", false, "Verbose logging")
	configPath = fs.String("config", "", "Config file path (~/.config/sungrow-manager/config.yaml if unset)")
	return
}

func loggerFor(verbose bool) *slog.Logger {
	if verbose {
		return logging.Setup("debug")
	}
	return logging.Setup("info")
}

func resolveConfig(configPath string, host string, port int, unit int, timeout, interval time.Duration, outputFmt string) (config.Config, error) {
	flags := config.Config{}
	if host != "" {
		flags.Host = host
	}
	if port > 0 {
		flags.Port = port
	}
	if unit > 0 && unit <= 255 {
		flags.UnitID = uint8(unit)
	}
	if timeout > 0 {
		flags.Timeout = timeout
	}
	if interval > 0 {
		flags.Interval = interval
	}
	if outputFmt != "" {
		flags.Output = outputFmt
	}
	c, err := config.Resolve(configPath, flags)
	if err != nil {
		return c, err
	}
	return c, nil
}

func newClient(c config.Config) (*mdb.TCPClient, error) {
	cli := mdb.NewTCPClient(c.Host, c.Port, byte(c.UnitID), c.Timeout, c.Timeout)
	if err := cli.Connect(); err != nil {
		return nil, err
	}
	return cli, nil
}

func runPing(args []string) error {
	fs := flag.NewFlagSet("ping", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	host, port, unit, timeout, _, _, verbose, configPath := commonFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	log := loggerFor(*verbose)
	c, err := resolveConfig(*configPath, *host, *port, *unit, *timeout, 0, "")
	if err != nil {
		return err
	}
	if err := config.ValidateHost(c); err != nil {
		return err
	}
	cli, err := newClient(c)
	if err != nil {
		return err
	}
	defer cli.Close()
	reader := sg.Reader{C: cli, Logger: log}
	sn, err := reader.ReadSerial()
	if err != nil {
		return err
	}
	fmt.Println(sn)
	return nil
}

func runLimit(args []string) error {
	if len(args) == 0 {
		return errors.New("limit requires a subcommand: get")
	}
	sub := args[0]
	switch sub {
	case "get":
		fs := flag.NewFlagSet("limit get", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		host, port, unit, timeout, _, _, verbose, configPath := commonFlags(fs)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		log := loggerFor(*verbose)
		c, err := resolveConfig(*configPath, *host, *port, *unit, *timeout, 0, "")
		if err != nil {
			return err
		}
		if err := config.ValidateHost(c); err != nil {
			return err
		}
		cli, err := newClient(c)
		if err != nil {
			return err
		}
		defer cli.Close()
		reader := sg.Reader{C: cli, Logger: log}
		ls, err := reader.ReadLimitStatus()
		if err != nil {
			return err
		}
		status := "disabled"
		if ls.Enabled {
			status = "enabled"
		}
		fmt.Printf("export_limit: %s\nlimit_kw: %.2f\nraw_enable: %d\nraw_limit: %d\n", status, ls.LimitKW, ls.RawEnable, ls.RawLimit)
		return nil
	default:
		return errors.New("unsupported subcommand for limit: " + sub)
	}
}

func runMetrics(args []string) error {
	fs := flag.NewFlagSet("metrics", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	host, port, unit, timeout, _, outFmt, verbose, configPath := commonFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	log := loggerFor(*verbose)
	c, err := resolveConfig(*configPath, *host, *port, *unit, *timeout, 0, *outFmt)
	if err != nil {
		return err
	}
	if err := config.ValidateHost(c); err != nil {
		return err
	}
	cli, err := newClient(c)
	if err != nil {
		return err
	}
	defer cli.Close()
	reader := sg.Reader{C: cli, Logger: log}
	m, err := reader.ReadMetrics()
	if err != nil {
		return err
	}
	pretty := c.Output == "json" // pretty JSON by default for metrics
	return output.RenderJSON(os.Stdout, m, pretty)
}

func runWatch(args []string) error {
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	host, port, unit, timeout, interval, outFmt, verbose, configPath := commonFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	log := loggerFor(*verbose)
	c, err := resolveConfig(*configPath, *host, *port, *unit, *timeout, *interval, *outFmt)
	if err != nil {
		return err
	}
	if err := config.ValidateHost(c); err != nil {
		return err
	}
	cli, err := newClient(c)
	if err != nil {
		return err
	}
	reader := sg.Reader{C: cli, Logger: log}
	defer cli.Close()

	// Watch mode: default table output
	useTable := strings.ToLower(c.Output) != "json"
	if useTable {
		output.RenderMetricsTableHeader(os.Stdout)
	}
	stop := make(chan struct{})
	defer close(stop)

	readFn := func() (sg.Metrics, error) { return reader.ReadMetrics() }
	onRes := func(m sg.Metrics) {
		if useTable {
			output.RenderMetricsRow(os.Stdout, m)
			return
		}
		_ = output.RenderJSON(os.Stdout, m, false)
	}
	onErr := func(err error) { log.Warn("poll error", "err", err) }

	poller.Run(stop, c.Interval, readFn, onRes, onErr)
	return nil
}

func runDash(args []string) error {
	fs := flag.NewFlagSet("dash", flag.ContinueOnError)
	canControl := fs.Bool("control", false, "Allow charging and discharging the battery, which connects straight to the inverter")
	isDirect := fs.Bool("direct", false, "Connect straight to the inverter instead of the daemon")
	fs.SetOutput(os.Stderr)
	host, port, unit, timeout, interval, _, verbose, configPath := commonFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	_ = verbose // logging not wired into TUI yet
	c, err := resolveConfig(*configPath, *host, *port, *unit, *timeout, *interval, "")
	if err != nil {
		return err
	}
	if _, err := c.Dashboard.MorningTime(); err != nil {
		return err
	}
	if c.Daemon.Address != "" && !*isDirect && !*canControl && *host == "" {
		client := daemon.NewClient(c.Daemon.HostPort(), c.Daemon.Password, c.Timeout)
		name := "through the daemon at " + c.Daemon.Address
		return tui.RunDashboard(tui.Source{Name: name, Inverter: client, Forecast: client, History: client}, c, nil)
	}
	if err := config.ValidateHost(c); err != nil {
		return err
	}
	cli, err := newClient(c)
	if err != nil {
		return err
	}
	// No Close: it would wait for a read in progress, and exiting drops the connection anyway.
	source := tui.Source{Name: fmt.Sprintf("%s (unit %d)", c.Host, c.UnitID), Inverter: &sg.Reader{C: cli}}
	if c.Forecast.Location != "" {
		path, err := forecast.MemoryPath(c.Host, c.Port, c.UnitID)
		if err != nil {
			return err
		}
		source.Forecast = forecast.New(c.Forecast.Location, path)
	}
	if !*canControl {
		return tui.RunDashboard(source, c, nil)
	}
	path, err := control.SessionPath(c.Host, c.Port, c.UnitID)
	if err != nil {
		return err
	}
	controller, err := control.New(cli, path)
	if err != nil {
		return err
	}
	return tui.RunDashboard(source, c, controller)
}

func runProbe(args []string) error {
	fs := flag.NewFlagSet("probe", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	typ := fs.String("type", "", "Register type: holding|input (required)")
	start := fs.Uint("start", 0, "Start address (1-based)")
	count := fs.Uint("count", 1, "Register count (max 125)")
	host, port, unit, timeout, _, _, verbose, configPath := commonFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	// mark verbose used (no logger in probe)
	_ = verbose
	c, err := resolveConfig(*configPath, *host, *port, *unit, *timeout, 0, "")
	if err != nil {
		return err
	}
	if err := config.ValidateHost(c); err != nil {
		return err
	}
	if *typ != "holding" && *typ != "input" {
		return errors.New("--type must be holding or input")
	}
	if *count == 0 || *count > 125 {
		return errors.New("--count must be 1..125")
	}
	if *start == 0 {
		return errors.New("--start must be 1-based address >=1")
	}
	cli, err := newClient(c)
	if err != nil {
		return err
	}
	defer cli.Close()
	addr0 := mdb.To0Based(uint16(*start))
	qty := uint16(*count)
	var b []byte
	if *typ == "holding" {
		b, err = cli.ReadHolding(addr0, qty)
	} else {
		b, err = cli.ReadInput(addr0, qty)
	}
	if err != nil {
		return err
	}
	for i := 0; i < int(qty); i++ {
		v := sg.U16(b, i)
		fmt.Printf("%d\t%d\t0x%04X\n", int(*start)+i, v, v)
	}
	return nil
}
