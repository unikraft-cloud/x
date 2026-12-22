// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

//go:build !unix

package log

import "io"

// isJournalStream reports whether w is the stream systemd connected to
// journald, which is never the case off unix.
func isJournalStream(io.Writer) bool {
	return false
}
