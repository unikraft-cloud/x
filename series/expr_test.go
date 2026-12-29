// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package series

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		in, want string
		paths    []string
		warmup   int
	}{
		{"metrics.rss", "metrics.rss", []string{"metrics.rss"}, 0},
		{"cpu-time-1", "cpu-time-1", []string{"cpu-time-1"}, 0},
		{"a -1", "a - 1", []string{"a"}, 0},
		{"interfaces.0.ip", "interfaces.0.ip", []string{"interfaces.0.ip"}, 0},
		{"(a+b)*c/(d - e)", "(a + b) * c / (d - e)", []string{"a", "b", "c", "d", "e"}, 0},
		{"a-(b - c)", "a - (b - c)", []string{"a", "b", "c"}, 0},
		{"-x*y", "-x * y", []string{"x", "y"}, 0},
		{"-(x+1.50)", "-(x + 1.5)", []string{"x"}, 0},
		{"rate(a)/or(b,a)", "rate(a) / or(b, a)", []string{"a", "b"}, 1},
		{"avg(derivative(rate(a)), 3)", "avg(derivative(rate(a)), 3)", []string{"a"}, 2},
		{"or(rate(a), b)", "or(rate(a), b)", []string{"a", "b"}, 0},
		{"rate", "rate", []string{"rate"}, 0},
		{"\n  rate(a)\r\n\t- b\n", "rate(a) - b", []string{"a", "b"}, 1},
	} {
		e, err := Parse(tt.in)
		require.NoError(t, err, tt.in)
		assert.Equal(t, tt.want, e.String(), tt.in)
		var paths []string
		for _, p := range e.Paths() {
			paths = append(paths, strings.Join(p, "."))
		}
		assert.Equal(t, tt.paths, paths, tt.in)
		assert.Equal(t, tt.warmup, e.Warmup(), tt.in)
	}
}

func TestParseErrors(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"a +":                "unexpected end at column 4",
		"1e3":                `unexpected "e3" at column 2`,
		".5":                 `unexpected "." at column 1`,
		"5.":                 `unexpected "." at column 2`,
		"(a":                 "unexpected end at column 3",
		"max(a)":             `unknown function "max"`,
		"rate(a, b)":         "rate takes 1 argument",
		"or(a)":              "or takes 2 or more arguments",
		"avg(a, 1.5)":        "avg needs a whole number above 0 as its second argument",
		"avg(a, b)":          "avg needs a whole number above 0 as its second argument",
		"rate(a / or(b, 1))": "rate of an or with a number uses the number as a sample: write or(rate(x), 0)",
	} {
		_, err := Parse(in)
		assert.EqualError(t, err, want, in)
	}
}

// sample is the values of the fields at one time. A missing field has no
// value.
type sample map[string]Value

// run evaluates an expression on samples one second apart, and returns the
// values, with nil for no value.
func run(t *testing.T, in string, samples ...sample) ([]*Value, error) {
	t.Helper()
	e, err := Parse(in)
	require.NoError(t, err, in)
	ev := e.Eval()
	var out []*Value
	for i, s := range samples {
		v, ok, err := ev.Next(time.Unix(int64(i), 0), func(path []string) (Value, bool, error) {
			v, ok := s[strings.Join(path, ".")]
			return v, ok, nil
		})
		if err != nil {
			return out, err
		}
		if ok {
			out = append(out, &v)
		} else {
			out = append(out, nil)
		}
	}
	return out, nil
}

var (
	bytes = Unit{Base: Bytes}
	secs  = Unit{Base: Seconds}
	ratio = Unit{Base: Ratio}
	count = Unit{}
)

func b(v float64) Value { return Value{V: v, Unit: bytes} }
func n(v float64) Value { return Value{V: v} }

func TestEval(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		in      string
		samples []sample
		want    []*Value
	}{
		{
			"percent(rss / mem)",
			[]sample{{"rss": b(1), "mem": b(4)}, {"rss": b(2)}, {"rss": b(1), "mem": b(0)}},
			[]*Value{{V: 0.25, Unit: ratio}, nil, nil},
		},
		{
			"rss * 2 - 1",
			[]sample{{"rss": b(3)}},
			[]*Value{{V: 5, Unit: bytes}},
		},
		{
			// A counter: first sample, increase, reset, increase again.
			"rate(rx)",
			[]sample{{"rx": b(100)}, {"rx": b(300)}, {"rx": b(50)}, {"rx": b(80)}},
			[]*Value{nil, {V: 200, Unit: Unit{Base: Bytes, PerSecond: true}}, nil, {V: 30, Unit: Unit{Base: Bytes, PerSecond: true}}},
		},
		{
			// A gap keeps the last reading, so the rate spans it.
			"rate(rx)",
			[]sample{{"rx": b(0)}, {}, {"rx": b(100)}},
			[]*Value{nil, nil, {V: 50, Unit: Unit{Base: Bytes, PerSecond: true}}},
		},
		{
			"derivative(rss)",
			[]sample{{"rss": b(300)}, {"rss": b(100)}},
			[]*Value{nil, {V: -200, Unit: Unit{Base: Bytes, PerSecond: true}}},
		},
		{
			"rate(cpu) / vcpus",
			[]sample{{"cpu": {V: 0, Unit: secs}, "vcpus": n(2)}, {"cpu": {V: 1, Unit: secs}, "vcpus": n(2)}},
			[]*Value{nil, {V: 0.5}},
		},
		{
			// The number stands in for the field and takes its unit.
			"or(rss, 0)",
			[]sample{{"rss": b(5)}, {}, {"rss": b(7)}},
			[]*Value{{V: 5, Unit: bytes}, {V: 0, Unit: bytes}, {V: 7, Unit: bytes}},
		},
		{
			// Before the field has a value, the number takes the other unit.
			"rss - or(min, 0)",
			[]sample{{"rss": b(5)}},
			[]*Value{{V: 5, Unit: bytes}},
		},
		{
			// A product or a quotient has no unit until the field has a value.
			"percent(or(rss, 0) / mem)",
			[]sample{{"mem": b(4)}, {"rss": b(1), "mem": b(4)}},
			[]*Value{nil, {V: 0.25, Unit: ratio}},
		},
		{
			// The first operand with a value wins.
			"or(a, b, 0)",
			[]sample{{"a": b(1), "b": b(2)}, {"b": b(2)}, {}},
			[]*Value{{V: 1, Unit: bytes}, {V: 2, Unit: bytes}, {V: 0, Unit: bytes}},
		},
		{
			"avg(x, 2)",
			[]sample{{"x": n(2)}, {}, {"x": n(6)}, {}, {}},
			[]*Value{{V: 2}, {V: 2}, {V: 6}, {V: 6}, nil},
		},
		{
			// rate inside or still reads every sample.
			"or(max, rate(x))",
			[]sample{{"max": n(9), "x": n(1)}, {"x": n(3)}},
			[]*Value{{V: 9}, {V: 2, Unit: Unit{PerSecond: true}}},
		},
		{
			"state",
			[]sample{{"state": {Text: "running"}}},
			[]*Value{{Text: "running"}},
		},
	} {
		got, err := run(t, tt.in, tt.samples...)
		require.NoError(t, err, tt.in)
		assert.Equal(t, tt.want, got, tt.in)
	}
}

func TestEvalRateOrder(t *testing.T) {
	t.Parallel()
	e, err := Parse("rate(x)")
	require.NoError(t, err)
	ev := e.Eval()
	next := func(sec int64, v float64) (float64, bool) {
		got, ok, err := ev.Next(time.Unix(sec, 0), func([]string) (Value, bool, error) { return n(v), true, nil })
		require.NoError(t, err)
		return got.V, ok
	}
	next(2, 100)
	_, ok := next(1, 500)
	assert.False(t, ok, "an older sample has no value")
	v, ok := next(4, 110)
	assert.True(t, ok)
	assert.InDelta(t, 5.0, v, 1e-9, "an older sample does not move the last reading")
}

func TestEvalUnits(t *testing.T) {
	t.Parallel()
	per := func(u Unit) Unit { u.PerSecond = true; return u }
	for _, tt := range []struct {
		in   string
		a, b Unit
		want Unit
		err  string
	}{
		{in: "a + b", a: bytes, b: bytes, want: bytes},
		{in: "a + b", a: bytes, b: count, err: "units differ: bytes and count"},
		{in: "a * b", a: ratio, b: bytes, want: bytes},
		{in: "a * b", a: count, b: ratio, want: count},
		{in: "a * b", a: per(count), b: count, want: per(count)},
		{in: "a * b", a: bytes, b: bytes, err: "cannot multiply bytes by bytes"},
		{in: "a / b", a: bytes, b: bytes, want: count},
		{in: "a / b", a: bytes, b: secs, want: per(bytes)},
		{in: "a / b", a: bytes, b: per(bytes), err: "cannot divide bytes by bytes/s"},
		{in: "a / 2", a: bytes, want: bytes},
		{in: "1 / a", a: bytes, err: "cannot divide count by bytes"},
		{in: "1 / a", a: secs, want: per(count)},
		{in: "rate(a) + b", a: per(bytes), b: count, err: "rate of a rate"},
		{in: "percent(a) + b", a: bytes, b: count, err: "percent of bytes"},
		{in: "or(a, b)", a: bytes, b: secs, err: "units differ: bytes and seconds"},
	} {
		got, err := run(t, tt.in, sample{"a": {V: 1, Unit: tt.a}, "b": {V: 1, Unit: tt.b}}, sample{"a": {V: 2, Unit: tt.a}, "b": {V: 1, Unit: tt.b}})
		if tt.err != "" {
			require.EqualError(t, err, tt.err, tt.in)
			continue
		}
		require.NoError(t, err, tt.in)
		assert.Equal(t, tt.want, got[0].Unit, tt.in)
	}

	_, err := run(t, "state * 2", sample{"state": {Text: "running"}})
	assert.EqualError(t, err, "state is not a number")
}
