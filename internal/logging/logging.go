// Package logging sets up the log, which goes to standard error.
package logging

import (
	"log/slog"
	"os"
)

// New returns a logger for messages from the given level up.
func New(level slog.Level) *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}
