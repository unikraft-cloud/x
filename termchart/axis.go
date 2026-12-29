// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package termchart

import (
	"math"
	"strconv"
	"strings"
	"time"

	"unikraft.com/x/series"
)

// ratioTop is the lowest top of the scale of a ratio: 100%.
const ratioTop = 1.0

// niceTops lists the round values from 1 to 10 that the top of an axis can
// have, times a power of ten. The labels then show round values.
var niceTops = []float64{1, 1.2, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10}

// niceCeil returns the smallest nice top that is at least x.
func niceCeil(x float64) float64 {
	if x <= 0 || math.IsNaN(x) || math.IsInf(x, 0) {
		return 1
	}
	base := math.Pow(10, math.Floor(math.Log10(x)))
	mantissa := x / base
	for _, top := range niceTops {
		if top >= mantissa-1e-9 {
			return top * base
		}
	}
	return 10 * base
}

// axisTop returns the top of an axis for a largest value of maxV. It is round
// in the unit of its label, such as 5 min.
func axisTop(maxV float64, unit series.Unit) float64 {
	scale := 1.0
	if unit.Binary() {
		for maxV/scale >= 1024 && scale < 1<<40 {
			scale *= 1024
		}
	}
	if unit.Base == series.Seconds {
		for _, step := range []time.Duration{time.Minute, time.Hour, day} {
			if maxV >= step.Seconds() {
				scale = step.Seconds()
			}
		}
	}
	nice := niceCeil(maxV / scale)
	if unit.Binary() && nice >= 1000 && maxV/scale <= 1024 {
		nice = 1024
	}
	if unit.Base == series.Seconds && scale == time.Hour.Seconds() {
		// 25 h is no round number of days.
		nice = min(nice, 24)
	}
	if unit.Binary() {
		// A scale of bytes ends at 1 KiB or more, as half a byte is no size.
		return max(nice*scale, 1024)
	}
	if unit.Base == series.Ratio {
		return max(nice*scale, ratioTop)
	}
	return nice * scale
}

// axisLabelWidth is the width of the value labels.
const axisLabelWidth = 6

// axisLabels formats the labels of one axis. If one label is too wide with
// "MiB" or "min", all labels use "MB" or "m".
func axisLabels(values []float64, unit series.Unit) []string {
	short := false
	for _, v := range values {
		if _, ok := axisLabelForm(v, unit, false); !ok {
			short = true
		}
	}
	labels := make([]string, len(values))
	for i, v := range values {
		labels[i], _ = axisLabelForm(v, unit, short)
	}
	return labels
}

// axisLabelForm formats v, with "MB" for "MiB" and "m" for "min" when short is
// set. It reports false for a label that is too wide and gives a power of ten.
func axisLabelForm(v float64, unit series.Unit, short bool) (string, bool) {
	n, symbol := unit.Scale(v)
	if short {
		symbol = strings.NewReplacer("iB", "B", "min", "m").Replace(symbol)
	}
	label := series.Sig(n) + symbol
	if len([]rune(label)) <= axisLabelWidth {
		return label, true
	}
	return strings.Replace(strconv.FormatFloat(v, 'e', 0, 64), "e+", "e", 1), false
}

// timeSteps are the spacings of the time labels.
var timeSteps = []time.Duration{
	10 * time.Second, 30 * time.Second, time.Minute, 5 * time.Minute,
	10 * time.Minute, 30 * time.Minute, time.Hour, 3 * time.Hour, 6 * time.Hour,
	12 * time.Hour, day, 2 * day, 7 * day, 14 * day, 28 * day,
}

const day = 24 * time.Hour

// timeLabels builds the row of time labels under a plot of plotW cells,
// whose right edge is at right.
func timeLabels(right time.Time, o Options, plotW int) string {
	row := []rune(strings.Repeat(" ", plotW))
	if o.Interval <= 0 {
		return string(row)
	}
	loc := o.Loc
	if loc == nil {
		loc = time.UTC
	}
	subW := 2 * plotW

	step, layout := labelStep(o.Interval)
	width := len(layout)
	left := right.Add(-time.Duration(subW-1) * o.Interval)
	_, offset := right.In(loc).Zone()
	stepSec := int64(step / time.Second)

	end := 0
	first := ((left.Unix()+int64(offset))/stepSec)*stepSec - int64(offset)
	for sec := first; ; sec += stepSec {
		tick := time.Unix(sec, 0)
		if tick.After(right) {
			break
		}
		if tick.Before(left) {
			continue
		}
		dot := subW - 1 - int(math.Round(float64(right.Sub(tick))/float64(o.Interval)))
		start := min(dot/2-width/2, plotW-width)
		if start < 0 || (end > 0 && start <= end) {
			continue
		}
		copy(row[start:], []rune(tick.In(loc).Format(layout)))
		end = start + width
	}
	return string(row)
}

// labelStep returns the smallest label spacing that leaves room between two
// labels, and the time layout of the labels.
func labelStep(interval time.Duration) (time.Duration, string) {
	var step time.Duration
	var layout string
	for _, step = range timeSteps {
		switch {
		case step < time.Minute:
			layout = "15:04:05"
		case step < day:
			layout = "15:04"
		default:
			layout = "Jan 02"
		}
		if float64(step)/float64(2*interval) >= float64(len(layout)+2) {
			break
		}
	}
	return step, layout
}
