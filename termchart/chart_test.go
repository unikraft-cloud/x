// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package termchart

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const step2s = 2 * time.Second

var t0 = time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)

// series returns points that are interval apart. NaN is a gap.
func series(interval time.Duration, values ...float64) []Point {
	points := make([]Point, len(values))
	for i, v := range values {
		points[i] = Point{T: t0.Add(time.Duration(i) * interval), V: v, OK: !math.IsNaN(v)}
	}
	return points
}

// small is a 30x7 frame with an axis from 0 to 8.
func small() Options {
	return Options{Title: "t", Width: minWidth, Height: 7, Interval: step2s, Loc: time.UTC, Ceiling: 8}
}

func TestChart(t *testing.T) {
	t.Parallel()
	want := `t  last 8
    8┤                      ⢸⢸
     │                      ⢸⢸
    4┤                      ⡜⡜
     │                      ⡇⡇
    0┤                      ⡇⡇
           11:59         12:00`
	assert.Equal(t, want, Chart(series(step2s, 0, 8, 0, 8), small()))
}

func TestChartGaps(t *testing.T) {
	t.Parallel()
	want := `t  last 8
    8┤                      ⢸⠈
     │                      ⢸
    4┤                      ⡜
     │                      ⡇
    0┤                      ⡇
           11:59         12:00`
	assert.Equal(t, want, Chart(series(step2s, 0, 8, math.NaN(), 8), small()), "a failed sample breaks the line")

	want = `t  last 8
    8┤                       ⠈
     │
    4┤
     │
    0┤                      ⡀
           11:59         12:00`
	late := series(step2s, 0, 8)
	late[1].T = late[1].T.Add(3 * time.Second)
	assert.Equal(t, want, Chart(late, small()), "points more than 1.5 intervals apart are not joined")
}

func TestChartPlacesPointsByTime(t *testing.T) {
	t.Parallel()
	o := small()
	o.Ceiling = 0
	// Ten samples 5 s apart on a 2 s scale span about 12 cells.
	lines := strings.Split(Chart(series(5*time.Second, 1, 2, 3, 4, 5, 6, 7, 8, 7, 6), o), "\n")
	first, last := math.MaxInt, 0
	for _, l := range lines[1 : len(lines)-1] {
		for i, r := range []rune(l)[gutter:] {
			if r != ' ' {
				first, last = min(first, i), max(last, i)
			}
		}
	}
	assert.InDelta(t, 12, last-first+1, 1)

	old := series(step2s, 9, 1, 2)
	old[0].T = old[0].T.Add(-10 * time.Minute)
	lines = strings.Split(Chart(old, o), "\n")
	assert.NotEmpty(t, strings.TrimSpace(string([]rune(lines[1])[gutter:])), "a point out of the window does not set the axis")
}

func TestChartHeadline(t *testing.T) {
	t.Parallel()
	o := small()
	o.Empty = "waiting"
	head := func(points []Point) string {
		h, _, _ := strings.Cut(Chart(points, o), "\n")
		return h
	}
	assert.Equal(t, "t  waiting", head(series(step2s, math.NaN())))
	assert.Equal(t, "t  last -", head(series(step2s, 1, math.NaN())))
	o.HadValue = true
	assert.Equal(t, "t  last -", head(series(step2s, math.NaN())), "a value before the points stops the wait")
}

func TestChartSize(t *testing.T) {
	t.Parallel()
	o := small()
	for height, rows := range map[int]int{0: PlotHeight + 2, 20: 20} {
		o.Height = height
		assert.Len(t, strings.Split(Chart(series(step2s, 1), o), "\n"), rows)
	}

	for _, o := range []Options{{Width: minWidth - 1, Height: 10}, {Width: 80, Height: minHeight - 1}} {
		got := Chart(series(step2s, 1, 2), o)
		assert.Contains(t, got, "too small")
		assert.LessOrEqual(t, len([]rune(got)), o.Width)
	}
}

func TestChartDayLabels(t *testing.T) {
	t.Parallel()
	o := small()
	o.Width, o.Interval = 80, 24*time.Hour
	lines := strings.Split(Chart(series(o.Interval, 1), o), "\n")
	assert.Equal(t, "            Aug 28        Sep 25        Oct 23        Nov 20        Dec 18", lines[len(lines)-1])
}

func TestAxisTop(t *testing.T) {
	t.Parallel()
	assert.InDelta(t, 1, axisTop(0, UnitCount, 0), 0, "a flat zero line has height")
	assert.InDelta(t, 40, axisTop(37, UnitCount, 0), 0)
	assert.InDelta(t, 100, axisTop(37, UnitPercent, 100), 0, "the ceiling is the top")
	assert.InDelta(t, 120, axisTop(101, UnitPercent, 100), 0, "a value above the ceiling")
	assert.InDelta(t, 1<<30, axisTop(900<<20, UnitBytes, 0), 0, "a top near 1000 MiB is 1 GiB")
	assert.InDelta(t, 2500<<40, axisTop(2<<50, UnitBytes, 0), 0, "a value above the largest prefix")
}

func TestLabels(t *testing.T) {
	t.Parallel()
	tests := []struct {
		v     float64
		unit  Unit
		axis  string
		value string
	}{
		{0.5, UnitCount, "0.5", "0.5"},
		{1250, UnitPerSecond, "1.25k", "1.25k/s"},
		{43.2, UnitPercent, "43.2", "43.2%"},
		{512, UnitBytes, "512", "512 B"},
		{300 << 20, UnitBytes, "300Mi", "300 MiB"},
		{1.25 * (1 << 20), UnitBytes, "1.25M", "1.25 MiB"},
		{3 << 30, UnitBytesPerSecond, "3Gi", "3 GiB/s"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.axis, axisLabels([]float64{tt.v}, tt.unit)[0])
		assert.Equal(t, tt.value, FormatReading(tt.v, tt.unit))
	}
	mib := float64(1 << 20)
	assert.Equal(t, []string{"2.5M", "1.25M", "0"}, axisLabels([]float64{2.5 * mib, 1.25 * mib, 0}, UnitBytes), "one axis uses one prefix form")
	assert.Equal(t, []string{"1e15"}, axisLabels([]float64{1e15}, UnitCount), "a label that is too wide")
}

func TestSparkline(t *testing.T) {
	t.Parallel()
	require.Empty(t, Sparkline(nil, 0, 1))
	assert.Equal(t, "   ▁▂▃ █", Sparkline(series(step2s, 0, 1, 2, math.NaN(), 8), 8, 8), "a gap is blank and a zero is the lowest block")
	assert.Equal(t, "▆█", Sparkline(series(step2s, 1, 2, 3, 4), 2, 4), "only the newest points are drawn")
	assert.Equal(t, "▁█", Sparkline(series(step2s, -3, 9), 2, 8), "values stay in the scale")
	assert.InDelta(t, 9, Ceiling(series(step2s, 1, 9), series(step2s, 3, math.NaN())), 0, "the shared scale")
}
