// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

//go:build unix

package log

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func journalStream(t *testing.T, f *os.File) string {
	t.Helper()

	fi, err := f.Stat()
	require.NoError(t, err)
	st := fi.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%d:%d", uint64(st.Dev), uint64(st.Ino))
}

func create(t *testing.T, name string) *os.File {
	t.Helper()

	f, err := os.Create(name)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, f.Close()) })
	return f
}

func TestNewJournalStream(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stream func(t *testing.T, sink, other *os.File) string
		prefix string
	}{
		{
			name:   "matching",
			stream: func(t *testing.T, sink, _ *os.File) string { return journalStream(t, sink) },
			prefix: `<4>{"level":"warn"`,
		},
		{
			name:   "other file",
			stream: func(t *testing.T, _, other *os.File) string { return journalStream(t, other) },
			prefix: `{"level":"warn"`,
		},
		{
			name:   "unset",
			stream: func(*testing.T, *os.File, *os.File) string { return "" },
			prefix: `{"level":"warn"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			sink := create(t, filepath.Join(dir, "sink"))
			other := create(t, filepath.Join(dir, "other"))

			t.Setenv("JOURNAL_STREAM", tc.stream(t, sink, other))

			logger, err := New(t.Context(), Config{Sink: sink, Type: JSONType, Level: InfoLevel})
			require.NoError(t, err)
			logger.Warn().Msg("hi")

			got, err := os.ReadFile(sink.Name())
			require.NoError(t, err)
			assert.True(t, strings.HasPrefix(string(got), tc.prefix), "got %q", got)
		})
	}
}
