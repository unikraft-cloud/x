// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

//go:build !linux

package log

import "io"

// newJournalWriter returns a writer to journald when sink is a stderr that
// systemd connected to it, which is never the case off linux.
func newJournalWriter(io.Writer) (io.Writer, bool) {
	return nil, false
}
