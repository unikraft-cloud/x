// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package series

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mebibytes int

func (m mebibytes) Quantity() (float64, Unit, bool) { return float64(m) * (1 << 20), bytes, m >= 0 }

type state string

type errno int

func (e errno) String() string { return "ENOMEM" }

func TestValueOf(t *testing.T) {
	t.Parallel()
	mib := mebibytes(2)
	for _, tt := range []struct {
		in   any
		want Value
		ok   bool
	}{
		{nil, Value{}, false},
		{(*int)(nil), Value{}, false},
		{&mib, Value{V: 2 << 20, Unit: bytes}, true},
		{mebibytes(-1), Value{}, false},
		{1500 * time.Millisecond, Value{V: 1.5, Unit: secs}, true},
		{true, Value{V: 1, Bool: true}, true},
		{state("running"), Value{Text: "running"}, true},
		{"", Value{}, false},
		{errno(12), Value{Text: "ENOMEM"}, true},
		{uint32(7), Value{V: 7}, true},
		{math.NaN(), Value{}, false},
	} {
		got, ok, err := ValueOf(tt.in)
		require.NoError(t, err, "%T", tt.in)
		assert.Equal(t, tt.ok, ok, "%T %v", tt.in, tt.in)
		if ok {
			assert.Equal(t, tt.want, got, "%T %v", tt.in, tt.in)
		}
	}

	_, _, err := ValueOf([]int{1})
	assert.EqualError(t, err, "[]int is not a number or text")
}

func TestFormat(t *testing.T) {
	t.Parallel()
	per := func(u Unit) Unit { u.PerSecond = true; return u }
	for _, tt := range []struct {
		v    float64
		unit Unit
		want string
	}{
		{1500, per(bytes), "1.46 KiB/s"},
		{1250, per(count), "1.25k/s"},
		{0.432, ratio, "43.2%"},
		{0.35, secs, "350 ms"},
		{2e-7, secs, "200 ns"},
		{31939, secs, "8.87 h"},
	} {
		assert.Equal(t, tt.want, tt.unit.Format(tt.v))
	}
}
