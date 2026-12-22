// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package log

import (
	"io"
	"slices"
	"strconv"

	"github.com/rs/zerolog"
)

// journalWriter prefixes each event with its sd-daemon priority, which
// journald strips from the line and stores as the entry's PRIORITY.
type journalWriter [8]io.Writer

// newJournalWriter returns a journalWriter with an encoder per priority, so
// that each event is still a single write to out.
func newJournalWriter(out io.Writer, encode func(io.Writer) io.Writer) journalWriter {
	var w journalWriter
	for priority := range w {
		w[priority] = encode(prefixWriter{
			prefix: []byte("<" + strconv.Itoa(priority) + ">"),
			out:    out,
		})
	}
	return w
}

func (w journalWriter) Write(p []byte) (int, error) {
	return w.WriteLevel(zerolog.NoLevel, p)
}

func (w journalWriter) WriteLevel(level zerolog.Level, p []byte) (int, error) {
	return w[journalPriority(level)].Write(p)
}

func journalPriority(level zerolog.Level) int {
	switch level {
	case zerolog.TraceLevel, zerolog.DebugLevel:
		return 7
	case zerolog.WarnLevel:
		return 4
	case zerolog.ErrorLevel:
		return 3
	// Not emerg for panics: journald walls emerg entries to every terminal.
	case zerolog.FatalLevel, zerolog.PanicLevel:
		return 2
	default:
		return 6
	}
}

type prefixWriter struct {
	prefix []byte
	out    io.Writer
}

func (w prefixWriter) Write(p []byte) (int, error) {
	if _, err := w.out.Write(append(slices.Clip(w.prefix), p...)); err != nil {
		return 0, err
	}
	return len(p), nil
}
