// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

//go:build linux

package log

import (
	"bytes"
	"fmt"
	"os"
	"syscall"
	"testing"

	"github.com/coreos/go-systemd/v22/journal"
	"github.com/rs/zerolog/journald"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type journalEntry struct {
	message  string
	priority journal.Priority
	vars     map[string]string
}

func captureJournal(t *testing.T) *[]journalEntry {
	t.Helper()

	var entries []journalEntry
	journald.SendFunc = func(message string, priority journal.Priority, vars map[string]string) error {
		entries = append(entries, journalEntry{message, priority, vars})
		return nil
	}
	t.Cleanup(func() { journald.SendFunc = nil })
	return &entries
}

func setJournalStream(t *testing.T) {
	t.Helper()

	fi, err := os.Stderr.Stat()
	require.NoError(t, err)
	st := fi.Sys().(*syscall.Stat_t)
	t.Setenv("JOURNAL_STREAM", fmt.Sprintf("%d:%d", uint64(st.Dev), uint64(st.Ino)))
}

func TestNewJournal(t *testing.T) {
	setJournalStream(t)
	entries := captureJournal(t)

	logger, err := New(t.Context(), Config{Type: TextType, Level: InfoLevel})
	require.NoError(t, err)
	logger.Debug().Msg("dropped")
	logger.Warn().Str("scope", "telemetry").Msg("hi")

	require.Len(t, *entries, 1)
	entry := (*entries)[0]
	assert.Equal(t, "hi", entry.message)
	assert.Equal(t, journal.PriWarning, entry.priority)
	assert.Equal(t, "telemetry", entry.vars["SCOPE"])
	assert.Contains(t, entry.vars["JSON"], `"message":"hi"`)
}

func TestNewJournalOtherSink(t *testing.T) {
	setJournalStream(t)
	entries := captureJournal(t)

	var buf bytes.Buffer
	logger, err := New(t.Context(), Config{Sink: &buf, Type: JSONType, Level: InfoLevel})
	require.NoError(t, err)
	logger.Warn().Msg("hi")

	assert.Empty(t, *entries)
	assert.Contains(t, buf.String(), `"message":"hi"`)
}

func TestNewJournalUnset(t *testing.T) {
	t.Setenv("JOURNAL_STREAM", "")
	entries := captureJournal(t)

	logger, err := New(t.Context(), Config{Type: JSONType, Level: InfoLevel})
	require.NoError(t, err)
	logger.Warn().Msg("hi")

	assert.Empty(t, *entries)
}
