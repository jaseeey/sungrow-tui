package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/jaseeey/sungrow-tui/internal/build"
	"github.com/jaseeey/sungrow-tui/internal/update"
)

func runUpdate(args []string) error {
	fs := newFlags("update")
	isCheck := fs.Bool("check", false, "Only tell whether there is a newer release")
	if err := fs.Parse(args); err != nil {
		return err
	}
	current := build.Version()
	isRelease := build.IsRelease(current)
	if !isRelease && !*isCheck {
		return errors.New("this program was built from source, so update it with 'git pull' and 'go build', " +
			"or download a release to replace it")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	client := update.NewClient()
	latest, err := client.Latest(ctx)
	if err != nil {
		return err
	}
	switch {
	case !isRelease:
		fmt.Printf("The latest release is %s. This program was built from source (%s).\n", latest, current)
		return nil
	case !update.IsNewer(latest, current):
		fmt.Printf("%s is the latest release.\n", current)
		return nil
	case *isCheck:
		fmt.Printf("%s is available. This is %s.\n", latest, current)
		return nil
	}
	path, err := os.Executable()
	if err != nil {
		return err
	}
	if path, err = filepath.EvalSymlinks(path); err != nil {
		return err
	}
	fmt.Printf("Downloading %s...\n", latest)
	if err := client.Install(ctx, latest, path); err != nil {
		if ctx.Err() != nil {
			return errors.New("stopped, so nothing has changed")
		}
		return err
	}
	fmt.Printf("Updated %s from %s to %s. Restart the dashboard and any daemon to use it.\n", path, current, latest)
	return nil
}
