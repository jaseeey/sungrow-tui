package main

import (
	"context"
	"errors"
	"flag"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"sungrow-manager/internal/config"
	"sungrow-manager/internal/daemon"
	mdb "sungrow-manager/internal/modbus"
	sg "sungrow-manager/internal/sungrow"
)

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	host, port, unit, timeout, interval, _, verbose, configPath := commonFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	log := loggerFor(*verbose)
	c, err := resolveConfig(*configPath, *host, *port, *unit, *timeout, *interval, "")
	if err != nil {
		return err
	}
	if err := errors.Join(config.ValidateHost(c), c.Daemon.Validate()); err != nil {
		return err
	}
	if c.Interval > time.Minute {
		return errors.New("the daemon has to read at least once a minute, so use a shorter interval")
	}
	dir, err := c.Daemon.DataPath()
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", c.Daemon.Listen) // first, so a second daemon stops before it records anything
	if err != nil {
		return err
	}
	defer listener.Close()
	// It connects when it reads, so the inverter may be offline now.
	client := mdb.NewTCPClient(c.Host, c.Port, c.UnitID, c.Timeout, c.Timeout)
	d, err := daemon.New(&sg.Reader{C: client}, c.Forecast.Location, dir, c.Interval, log)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	server := &http.Server{Handler: d.Handler(c.Daemon.Password), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: time.Minute, IdleTimeout: 2 * time.Minute}
	failed := make(chan error, 1)
	go func() {
		failed <- server.Serve(listener)
		stop()
	}()
	log.Info("recording", "inverter", c.Host, "folder", dir, "listening", listener.Addr().String())
	err = d.Run(ctx)
	_ = server.Close()
	if serveErr := <-failed; !errors.Is(serveErr, http.ErrServerClosed) {
		err = errors.Join(err, serveErr)
	}
	return err
}
