// Package logging provides the gateway's structured logger factory.
package logging

import (
	"log/slog"
	"os"
)

// New returns a JSON slog.Logger writing to os.Stdout at LevelInfo.
func New() *slog.Logger {
	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})
	return slog.New(handler)
}
