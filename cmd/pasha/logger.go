package main

import (
	"io"
	"time"

	"github.com/rs/zerolog"
)

// newLogger writes colored text for a terminal and JSON lines for all other
// outputs. The NO_COLOR variable turns the color off.
func newLogger(out io.Writer, terminal bool) zerolog.Logger {
	if terminal {
		out = zerolog.ConsoleWriter{Out: out, TimeFormat: time.TimeOnly}
	}

	return zerolog.New(out).With().Timestamp().Logger()
}
