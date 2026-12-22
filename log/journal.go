// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

//go:build linux

package log

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/coreos/go-systemd/v22/journal"
	"github.com/rs/zerolog"
)

var journalSend = journal.Send

// newJournalWriter returns a writer to journald when sink is a stderr that
// systemd connected to it.
func newJournalWriter(sink io.Writer) (io.Writer, bool) {
	if sink != os.Stderr {
		return nil, false
	}
	if ok, err := journal.StderrIsJournalStream(); err != nil || !ok {
		return nil, false
	}
	return journalWriter{fallback: sink, identifier: filepath.Base(os.Args[0])}, true
}

// journalWriter sends each event to journald over the native protocol, with
// its level as the PRIORITY and each of its fields as a journal field.
//
// It's based on zerolog's own journald writer, from
// https://github.com/rs/zerolog/blob/v1.35.1/journald/journald.go, which we
// don't use as-is because:
//   - It sets MESSAGE to only the message, so journalctl shows none of the
//     fields, and anything reading the journal today sees no JSON. We keep the
//     whole line in MESSAGE, as on stderr, and the fields alongside it.
//   - It logs panics at emerg, which journald walls to every terminal.
//   - It sets no SYSLOG_IDENTIFIER, which stderr got from journald, so
//     journalctl -t stops matching.
type journalWriter struct {
	fallback   io.Writer
	identifier string
}

func (w journalWriter) Write(p []byte) (int, error) {
	var event map[string]any
	d := json.NewDecoder(bytes.NewReader(p))
	d.UseNumber()
	if err := d.Decode(&event); err != nil {
		return 0, err
	}

	level := zerolog.NoLevel
	if l, ok := event[zerolog.LevelFieldName].(string); ok {
		level, _ = zerolog.ParseLevel(l)
	}

	vars := map[string]string{"SYSLOG_IDENTIFIER": w.identifier}
	for key, value := range event {
		switch key {
		case zerolog.LevelFieldName, zerolog.TimestampFieldName, zerolog.MessageFieldName:
			continue
		}
		key = journalField(key)
		switch key {
		case "MESSAGE", "PRIORITY", "SYSLOG_IDENTIFIER":
			continue
		}

		switch v := value.(type) {
		case string:
			vars[key] = v
		case json.Number:
			vars[key] = v.String()
		default:
			b, err := json.Marshal(v)
			if err != nil {
				return 0, err
			}
			vars[key] = string(b)
		}
	}

	message := string(bytes.TrimSuffix(p, []byte("\n")))
	if err := journalSend(message, journalPriority(level), vars); err != nil {
		return w.fallback.Write(p)
	}
	return len(p), nil
}

// journalField converts key into a valid journal field name: uppercase
// letters, digits and underscores, not starting with an underscore.
func journalField(key string) string {
	field := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
			return r
		default:
			return '_'
		}
	}, key)
	if field == "" || field[0] == '_' || field[0] >= '0' && field[0] <= '9' {
		field = "X" + field
	}
	return field
}

func journalPriority(level zerolog.Level) journal.Priority {
	switch level {
	case zerolog.TraceLevel, zerolog.DebugLevel:
		return journal.PriDebug
	case zerolog.WarnLevel:
		return journal.PriWarning
	case zerolog.ErrorLevel:
		return journal.PriErr
	case zerolog.FatalLevel, zerolog.PanicLevel:
		return journal.PriCrit
	default:
		return journal.PriInfo
	}
}
