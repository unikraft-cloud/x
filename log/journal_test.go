// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package log

import (
	"bytes"
	"io"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identity(w io.Writer) io.Writer { return w }

func TestJournalWriterPriorities(t *testing.T) {
	for _, tc := range []struct {
		level zerolog.Level
		want  string
	}{
		{zerolog.TraceLevel, "<7>"},
		{zerolog.DebugLevel, "<7>"},
		{zerolog.InfoLevel, "<6>"},
		{zerolog.WarnLevel, "<4>"},
		{zerolog.ErrorLevel, "<3>"},
		{zerolog.FatalLevel, "<2>"},
		{zerolog.PanicLevel, "<2>"},
		{zerolog.NoLevel, "<6>"},
	} {
		t.Run(tc.level.String(), func(t *testing.T) {
			var buf bytes.Buffer
			line := []byte(`{"level":"x","message":"hi"}` + "\n")

			n, err := newJournalWriter(&buf, identity).WriteLevel(tc.level, line)
			require.NoError(t, err)
			assert.Equal(t, len(line), n)
			assert.Equal(t, tc.want+string(line), buf.String())
		})
	}
}

func TestJournalWriterText(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(newJournalWriter(&buf, func(w io.Writer) io.Writer {
		return zerolog.ConsoleWriter{Out: w}
	}))

	logger.Warn().Msg("hi")

	assert.Regexp(t, `^<4>[^\n]*WRN[^\n]*hi[^\n]*\n$`, buf.String())
}
