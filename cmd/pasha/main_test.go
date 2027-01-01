package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewLogger(t *testing.T) {
	t.Run("writes JSON lines when the output is not a terminal", func(t *testing.T) {
		var out bytes.Buffer

		log := newLogger(&out, false)
		log.Info().Str("socket", "/run/a").Msg("listening")

		var line map[string]any
		require.NoError(t, json.Unmarshal(out.Bytes(), &line))
		assert.Equal(t, "listening", line["message"])
		assert.Equal(t, "/run/a", line["socket"])
	})

	t.Run("writes text when the output is a terminal", func(t *testing.T) {
		var out bytes.Buffer

		log := newLogger(&out, true)
		log.Info().Msg("listening")

		assert.Contains(t, out.String(), "listening")
		assert.False(t, json.Valid(out.Bytes()))
	})
}

func TestCommand(t *testing.T) {
	t.Run("fails for an unknown command", func(t *testing.T) {
		require.ErrorContains(t, newCommand().Run(t.Context(), []string{"pasha", "nope"}), "nope")
	})

	t.Run("prefers the log level of the flag when the variable is also set", func(t *testing.T) {
		t.Setenv("PASHA_LOG_LEVEL", "info")
		require.ErrorContains(t, newCommand().Run(t.Context(), []string{"pasha", "--log-level", "loud", "ssh-agent"}), "loud")
	})

	t.Run("fails for a log level that is not valid", func(t *testing.T) {
		t.Setenv("PASHA_LOG_LEVEL", "loud")
		require.ErrorContains(t, newCommand().Run(t.Context(), []string{"pasha", "ssh-agent"}), "loud")
	})
}
