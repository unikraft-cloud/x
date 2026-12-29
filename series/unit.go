// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

// Package series holds values over time with their units, and evaluates
// expressions on them, such as rate(metrics.cpu-time) / resources.vcpus.
package series

import (
	"math"
	"strconv"
	"strings"
)

// Base is the quantity that a unit measures.
type Base int

const (
	// Count is a plain number, such as open connections.
	Count Base = iota
	// Bytes is a size in bytes.
	Bytes
	// Seconds is a duration.
	Seconds
	// Ratio is a part of a whole. Text shows it as a percentage.
	Ratio
)

// Unit is the unit of a value. The zero value is a count.
type Unit struct {
	Base Base
	// PerSecond marks a rate, such as bytes per second.
	PerSecond bool
}

var baseNames = [...]string{Count: "count", Bytes: "bytes", Seconds: "seconds", Ratio: "ratio"}

func (u Unit) String() string {
	if u.PerSecond {
		return baseNames[u.Base] + "/s"
	}
	return baseNames[u.Base]
}

// Binary tells that the unit uses IEC prefixes, such as Mi.
func (u Unit) Binary() bool {
	return u.Base == Bytes
}

var (
	binarySymbols  = []string{"B", "KiB", "MiB", "GiB", "TiB"}
	decimalSymbols = []string{"", "k", "M", "G", "T"}
)

// Scale divides v by the largest step that keeps it at 1 or more, and returns
// the symbol of the result, such as "MiB", "ms", "h", "k" or "%".
func (u Unit) Scale(v float64) (float64, string) {
	switch u.Base {
	case Ratio:
		return v * 100, "%"
	case Seconds:
		if v == 0 {
			return 0, "s"
		}
		for _, p := range []struct {
			factor float64
			symbol string
		}{{86400, "d"}, {3600, "h"}, {60, "min"}, {1, "s"}, {1e-3, "ms"}, {1e-6, "µs"}} {
			if math.Abs(v) >= p.factor {
				return v / p.factor, p.symbol
			}
		}
		return v / 1e-9, "ns"
	}
	symbols, step := decimalSymbols, 1000.0
	if u.Binary() {
		symbols, step = binarySymbols, 1024
	}
	i := 0
	for math.Abs(v) >= step && i < len(symbols)-1 {
		v /= step
		i++
	}
	return v, symbols[i]
}

// Format formats v for text, such as "12.5 MiB", "1.25k/s", "43%" or "350 ms".
func (u Unit) Format(v float64) string {
	n, symbol := u.Scale(v)
	out := Sig(n) + symbol
	if u.Base == Bytes || u.Base == Seconds {
		out = Sig(n) + " " + symbol
	}
	if u.PerSecond {
		out += "/s"
	}
	return out
}

// Sig formats v with at most three significant figures and no trailing zeros.
func Sig(v float64) string {
	if v == 0 {
		return "0"
	}
	digits := int(math.Floor(math.Log10(math.Abs(v)))) + 1
	s := strconv.FormatFloat(v, 'f', max(0, 3-digits), 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}
