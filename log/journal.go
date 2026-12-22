// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

//go:build linux

package log

import (
	"io"
	"os"

	"github.com/coreos/go-systemd/v22/journal"
	"github.com/rs/zerolog/journald"
)

// journalWriter returns a writer to journald when sink is a stderr that
// systemd connected to it.
func journalWriter(sink io.Writer) (io.Writer, bool) {
	if sink != os.Stderr {
		return nil, false
	}
	if ok, err := journal.StderrIsJournalStream(); err != nil || !ok {
		return nil, false
	}
	return journald.NewJournalDWriter(), true
}
