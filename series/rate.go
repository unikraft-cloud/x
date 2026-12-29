// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package series

import "time"

// Rate turns the readings of a counter, such as the CPU time, into a rate per
// second.
type Rate struct {
	last    float64
	at      time.Time
	hasLast bool
}

// Add returns the increase per second since the last reading. It has no value
// at the first reading, when the counter went back, or for an older reading.
func (r *Rate) Add(t time.Time, v float64) (float64, bool) {
	return r.add(t, v, false)
}

// add also allows a decrease when signed is set.
func (r *Rate) add(t time.Time, v float64, signed bool) (float64, bool) {
	if r.hasLast && !t.After(r.at) {
		return 0, false
	}
	last, at, hasLast := r.last, r.at, r.hasLast
	r.last, r.at, r.hasLast = v, t, true
	if !hasLast || (!signed && v < last) {
		return 0, false
	}
	return (v - last) / t.Sub(at).Seconds(), true
}
