// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

//go:build linux

package log

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"

	"github.com/coreos/go-systemd/v22/journal"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type journalEntry struct {
	message  string
	priority journal.Priority
	vars     map[string]string
}

func captureJournal(t *testing.T, err error) *[]journalEntry {
	t.Helper()

	var entries []journalEntry
	journalSend = func(message string, priority journal.Priority, vars map[string]string) error {
		entries = append(entries, journalEntry{message, priority, vars})
		return err
	}
	t.Cleanup(func() { journalSend = journal.Send })
	return &entries
}

func TestJournalWriter(t *testing.T) {
	entries := captureJournal(t, nil)
	logger := zerolog.New(journalWriter{identifier: "agent"}).With().Timestamp().Logger()

	logger.Warn().
		Str("scope", "telemetry").
		Str("dns_hostname", "fra").
		Float64("duration_seconds", 0.5).
		Bool("ok", false).
		Strs("hosts", []string{"a", "b"}).
		Str("collector.name", "ipvs").
		Str("_private", "x").
		Str("2xx", "y").
		Str("priority", "z").
		Msg("hi")

	require.Len(t, *entries, 1)
	entry := (*entries)[0]
	assert.Equal(t, journal.PriWarning, entry.priority)
	assert.Regexp(t, `^\{"level":"warn","scope":"telemetry",.*"message":"hi"\}$`, entry.message)
	assert.Equal(t, map[string]string{
		"SYSLOG_IDENTIFIER": "agent",
		"SCOPE":             "telemetry",
		"DNS_HOSTNAME":      "fra",
		"DURATION_SECONDS":  "0.5",
		"OK":                "false",
		"HOSTS":             `["a","b"]`,
		"COLLECTOR_NAME":    "ipvs",
		"X_PRIVATE":         "x",
		"X2XX":              "y",
	}, entry.vars)
}

func TestJournalWriterPriorities(t *testing.T) {
	for _, tc := range []struct {
		level zerolog.Level
		want  journal.Priority
	}{
		{zerolog.TraceLevel, journal.PriDebug},
		{zerolog.DebugLevel, journal.PriDebug},
		{zerolog.InfoLevel, journal.PriInfo},
		{zerolog.WarnLevel, journal.PriWarning},
		{zerolog.ErrorLevel, journal.PriErr},
		{zerolog.FatalLevel, journal.PriCrit},
		{zerolog.PanicLevel, journal.PriCrit},
		{zerolog.NoLevel, journal.PriInfo},
	} {
		t.Run(tc.level.String(), func(t *testing.T) {
			entries := captureJournal(t, nil)
			logger := zerolog.New(journalWriter{}).Level(zerolog.TraceLevel)

			logger.WithLevel(tc.level).Msg("hi")

			require.Len(t, *entries, 1)
			assert.Equal(t, tc.want, (*entries)[0].priority)
		})
	}
}

func TestJournalWriterFallback(t *testing.T) {
	captureJournal(t, errors.New("no journal"))
	var buf bytes.Buffer
	logger := zerolog.New(journalWriter{fallback: &buf})

	logger.Warn().Msg("hi")

	assert.Equal(t, `{"level":"warn","message":"hi"}`+"\n", buf.String())
}

func setJournalStream(t *testing.T) {
	t.Helper()

	fi, err := os.Stderr.Stat()
	require.NoError(t, err)
	st := fi.Sys().(*syscall.Stat_t)
	t.Setenv("JOURNAL_STREAM", fmt.Sprintf("%d:%d", st.Dev, st.Ino))
}

func TestNewJournal(t *testing.T) {
	for _, tc := range []struct {
		name    string
		stream  bool
		sink    bool
		journal bool
	}{
		{name: "stderr is journal", stream: true, journal: true},
		{name: "other sink", stream: true, sink: true},
		{name: "no journal", stream: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("JOURNAL_STREAM", "")
			if tc.stream {
				setJournalStream(t)
			}
			entries := captureJournal(t, nil)
			var buf bytes.Buffer
			cfg := Config{Type: TextType, Level: InfoLevel}
			if tc.sink {
				cfg.Sink = &buf
			}

			logger, err := New(t.Context(), cfg)
			require.NoError(t, err)
			logger.Warn().Msg("hi")

			if tc.journal {
				require.Len(t, *entries, 1)
				assert.Equal(t, journal.PriWarning, (*entries)[0].priority)
			} else {
				assert.Empty(t, *entries)
			}
		})
	}
}
