// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package termchart

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"unikraft.com/x/series"
)

var count = series.Unit{}

// onlyDots checks that the plot of with, the first defaultPlotRows rows, has
// every braille dot of the plot of base. The charts have no fixed height.
func onlyDots(t *testing.T, base, with string) {
	t.Helper()
	bl := strings.Split(base, "\n")[:defaultPlotRows]
	wl := strings.Split(with, "\n")[:defaultPlotRows]
	for i := range bl {
		b, w := []rune(bl[i]), []rune(wl[i])
		n := max(len(b), len(w))
		b = append(b, []rune(strings.Repeat(" ", n-len(b)))...)
		w = append(w, []rune(strings.Repeat(" ", n-len(w)))...)
		for j := range b {
			if b[j] < 0x2800 || b[j] > 0x28ff {
				continue
			}
			assert.Equal(t, b[j]-0x2800, (b[j]-0x2800)&(w[j]-0x2800), "row %d cell %d keeps its dots", i, j)
		}
	}
}

func TestRefLines(t *testing.T) {
	t.Parallel()
	one := []Series{{Name: "a", Points: points(ratio, 0.1, 0.2, 0.9, 0.4, 0.3)}}
	o := Options{Width: 30, Height: 8, Interval: step2s, RefLines: []RefLine{{Value: 0.25, Label: "25 % compact up to here"}}}
	want := `  100%┤                     ⢠
      │                     ⢸⡀
   50%┤                     ⡎⡇
   25%┤⠤⠤ ⠤⠤ ⠤⠤ ⠤⠤ ⠤⠤ ⠤⠤ ⠤⠤ ⡧⠵
    0%┤                    ⠐⠁
          11:59          12:00
■ a 30%
╌ 25 % compact up to here`
	assert.Equal(t, want, render(t, one, o), "the label is in the legend and the value in the gutter")

	o = Options{Width: 30, Interval: step2s}
	plain := render(t, one, o)
	o.RefLines = []RefLine{{Value: 0.25}, {Value: 0.75, Dash: DashSolid}, {Value: 0.6, Dash: DashDotted}}
	got := render(t, one, o)
	onlyDots(t, plain, got)
	assert.NotEqual(t, plain, got)
	assert.Contains(t, got, "╌ 25%  ─ 75%  ┈ 60%", "a line without a label shows its value")

	two := []Series{{Name: "rss", Points: points(bytes, 2<<20, 4<<20, 3<<20)}, {Name: "cpu", Points: points(ratio, 0.2, 0.5, 0.3)}}
	o = Options{Width: 30, Interval: step2s, YMin: 0, YMax: 8 << 20, Y2Min: 0, Y2Max: 0.6, RefLines: []RefLine{
		{Value: 0.5, Label: "half", Right: true},
		{Value: 1 << 20, Label: "1M"},
		{Value: 9 << 20, Label: "above the range"},
	}}
	want = `bytes                    ratio
  8MiB┤                ├60%
      │                │
      │⠉⠉ ⠉⠉ ⠉⠉ ⠉⠉ ⠉⠉ ⡏├50%
      │               ⡇│
      │               ⣿│
      │              ⢸⣸│
  4MiB┤              ⢸⣇├30%
      │              ⢸⠛│
      │              ⢸ │
      │                │
  1MiB┤⠒⠒ ⠒⠒ ⠒⠒ ⠒⠒ ⠒⠒ ⠒│
    0B┤                ├0%
                  12:00
■ rss 3 MiB  ■ cpu 30%  ╌ half
╌ 1M`
	assert.Equal(t, want, render(t, two, o), "a line goes on the right axis, and a line above a fixed range is not drawn")

	flat := []Series{{Name: "n", Points: points(count, 3, 4)}}
	got = render(t, flat, Options{Width: 30, Height: 8, Interval: step2s, RefLines: []RefLine{{Value: 100, Label: "limit"}}})
	assert.True(t, strings.HasPrefix(got, "   100┤⠉⠉ ⠉⠉ "), "an axis that follows the data reaches the line:\n%s", got)
	got = render(t, flat, Options{Width: 30, Height: 8, Interval: step2s, RefLines: []RefLine{{Value: -100, Label: "floor"}}})
	assert.Contains(t, got, " -100┤", "and so does a line below zero")
}

func TestDash(t *testing.T) {
	t.Parallel()
	row := func(d Dash) string {
		o := Options{Width: 30, Height: 8, Interval: step2s, RefLines: []RefLine{{Value: 0.25, Dash: d}}}
		for line := range strings.SplitSeq(render(t, []Series{{Name: "a", Points: points(ratio, 0.1)}}, o), "\n") {
			if strings.HasPrefix(line, "   25%") {
				return line
			}
		}
		return ""
	}
	assert.Equal(t, "   25%┤⠒⠒ ⠒⠒ ⠒⠒ ⠒⠒ ⠒⠒ ⠒⠒ ⠒⠒ ⠒⠒", row(DashDashed))
	assert.Equal(t, "   25%┤⠂⠂⠂⠂⠂⠂⠂⠂⠂⠂⠂⠂⠂⠂⠂⠂⠂⠂⠂⠂⠂⠂⠂", row(DashDotted))
	assert.Equal(t, "   25%┤⠒⠒⠒⠒⠒⠒⠒⠒⠒⠒⠒⠒⠒⠒⠒⠒⠒⠒⠒⠒⠒⠒⠒", row(DashSolid))
}

func TestMarkers(t *testing.T) {
	t.Parallel()
	one := []Series{{Name: "a", Points: points(ratio, 0.1, 0.2, 0.9, 0.4, 0.3)}}
	o := Options{Width: 30, Interval: step2s}
	plain := render(t, one, o)

	o.Markers = []Marker{{T: t0.Add(2 * step2s), Label: "now", Dash: DashSolid}}
	want := `  100%┤                     ⢸
      │                     ⢸
      │                     ⢸
      │                     ⢸
      │                     ⢸⡆
      │                     ⣼⡇
   50%┤                     ⣿⡇
      │                     ⣿⢇
      │                     ⣿⠘
      │                     ⣿
      │                    ⠰⢹
    0%┤                     ⢸
          11:59          12:00
■ a 30%  │ now`
	got := render(t, one, o)
	assert.Equal(t, want, got, "the marker is a column of dots, in the column of the value at its time")
	onlyDots(t, plain, got)
	o.Markers[0].Dash = DashDashed
	got = render(t, one, o)
	onlyDots(t, plain, got)
	assert.Contains(t, got, "┆ now")

	o.Markers = []Marker{{T: t0.Add(2 * step2s), Dash: DashSolid}, {T: t0.Add(3 * step2s), Dash: DashDotted}}
	got = render(t, one, o)
	onlyDots(t, plain, got)
	assert.Contains(t, got, "■ a 30%  │ 12:00:04", "a marker without a label shows its time")
	assert.Contains(t, got, "┊ 12:00:06")

	o.Loc = time.FixedZone("x", 3600)
	assert.Contains(t, render(t, one, o), "│ 13:00:04", "the time is in the zone of the chart")
	o.Loc = nil

	for _, at := range []time.Time{t0.Add(-time.Hour), t0.Add(time.Hour)} {
		o.Markers = []Marker{{T: at, Label: "away"}}
		assert.Equal(t, plain, render(t, one, o), "a marker outside the time range is not drawn")
	}
	o.Markers = []Marker{{T: t0.Add(4 * step2s), Label: "edge"}}
	got = render(t, one, o)
	assert.Contains(t, got, "┆ edge", "a marker on the newest time is drawn")
	onlyDots(t, plain, got)
	assert.NotEqual(t, plain[:len(plain)/2], got[:len(got)/2])
	oldest := t0.Add(4*step2s - 45*step2s)
	o.Markers = []Marker{{T: t0.Add(4*step2s + 1), Label: "late"}, {T: oldest.Add(-1), Label: "early"}}
	assert.Equal(t, plain, render(t, one, o), "a marker past the newest time or before the oldest is not drawn")
	o.Markers = []Marker{{T: oldest, Label: "oldest"}}
	assert.Contains(t, render(t, one, o), "┆ oldest")

	o.Interval = 0
	o.Markers = []Marker{{T: t0.Add(2 * step2s), Label: "m"}}
	assert.Contains(t, render(t, one, o), "┆ m", "a chart without an interval fits the time range to the data")
}

func TestMarkersWithoutData(t *testing.T) {
	t.Parallel()
	o := Options{Width: 30, Height: 8, Interval: step2s, Markers: []Marker{{T: t0, Label: "x"}}, RefLines: []RefLine{{Value: 0.5, Label: "half"}}}
	got := render(t, nil, o)
	assert.NotContains(t, got, "x\n", "no marker without a time scale")
	assert.Contains(t, got, "╌ half")
}

func TestFixedRange(t *testing.T) {
	t.Parallel()
	o := Options{Width: 30, Height: 8, Interval: step2s, YMin: 0, YMax: 65535}
	want := ` 65.5k┤                     ⡇⢸
      │                     ⣇⢸
      │                     ⣿⢸
 32.8k┤                    ⢸⢸⡇
      │                    ⢸⠘⡇
     0┤                    ⢸ ⡇
          11:59          12:00
■ n 65.5k`
	over := []Series{{Name: "n", Points: points(count, 0, 70000, 30000, -5, 65535)}}
	edge := []Series{{Name: "n", Points: points(count, 0, 65535, 30000, 0, 65535)}}
	assert.Equal(t, want, render(t, over, o), "a value outside the range is drawn on the edge")
	assert.Equal(t, render(t, edge, o), render(t, over, o), "and does not wrap to the other side")
	huge := []Series{{Name: "n", Points: points(count, 0, math.Inf(1), 30000, math.Inf(-1), 65535)}}
	assert.Equal(t, render(t, edge, o), render(t, huge, o), "also for infinity")

	small := Options{Width: 30, Height: 8, Interval: step2s, YMin: -1, YMax: 1}
	got := render(t, []Series{{Name: "d", Points: points(count, 0.2, 0.3)}}, small)
	assert.True(t, strings.HasPrefix(got, "     1┤"), "the top is the maximum, not a nice value:\n%s", got)
	assert.Contains(t, got, "    -1┤")

	auto := render(t, over, Options{Width: 30, Height: 8, Interval: step2s})
	assert.NotEqual(t, auto, render(t, over, o))

	two := []Series{{Name: "rss", Points: points(bytes, 2<<20, 4<<20, 3<<20)}, {Name: "cpu", Points: points(ratio, 0.2, 0.5, 0.3)}}
	got = render(t, two, Options{Width: 30, Height: 12, Interval: step2s, YMin: 0, YMax: 16 << 20, Y2Min: 0, Y2Max: 2})
	assert.Contains(t, got, "16MiB┤")
	assert.Contains(t, got, "├200%")
	assert.Contains(t, got, "├100%")
	got = render(t, two, Options{Width: 30, Height: 12, Interval: step2s, Y2Min: 0, Y2Max: 2})
	assert.Contains(t, got, "├200%", "a fixed right axis with a left axis that follows the data")
	assert.Contains(t, got, "4MiB┤")

	for _, tt := range []struct{ lo, hi float64 }{{1, 1}, {2, 1}, {math.NaN(), 1}, {0, math.Inf(1)}, {math.Inf(-1), 1}} {
		_, err := Render(over, Options{Width: 30, Height: 8, YMin: tt.lo, YMax: tt.hi})
		require.Error(t, err, "%v", tt)
		assert.Contains(t, err.Error(), "the maximum must be above the minimum")
		_, err = Render(two, Options{Width: 30, Height: 12, Y2Min: tt.lo, Y2Max: tt.hi})
		require.Error(t, err, "%v", tt)
	}
	_, err := Render(over, Options{Width: 30, Height: 8, YMin: -5, YMax: 0})
	require.NoError(t, err, "a range that ends at 0 is fixed")
	_, err = Render(over, Options{Width: 30, Height: 8, YMin: 5})
	require.Error(t, err, "a minimum above a maximum of 0")
}

func TestMarkErrors(t *testing.T) {
	t.Parallel()
	ss := []Series{{Name: "n", Points: points(count, 1, 2)}}
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		_, err := Render(ss, Options{Width: 30, RefLines: []RefLine{{Value: v}}})
		require.EqualError(t, err, "a reference line needs a finite value")
	}
	_, err := Render(ss, Options{Width: 30, Markers: []Marker{{}}})
	require.EqualError(t, err, "a marker needs a time")
	_, err = Render(ss, Options{Kind: KindBar, Width: 30, Markers: []Marker{{}}, RefLines: []RefLine{{Value: math.NaN()}}, YMin: 3, YMax: 1})
	require.NoError(t, err, "the other kinds ignore the line options")
}

func TestMarkLabels(t *testing.T) {
	t.Parallel()
	ss := []Series{{Name: "n", Points: points(count, 1, 2)}}
	o := Options{
		Width: 30, Interval: step2s,
		RefLines: []RefLine{{Value: 1, Label: "a\x1b[31m\nb"}},
		Markers:  []Marker{{T: t0, Label: "c\x1b[2Jd\r"}},
	}
	got := render(t, ss, o)
	assert.NotContains(t, got, "\x1b")
	assert.Contains(t, got, "╌ a [31m b")
	assert.Contains(t, got, "┆ c [2Jd")
	long := strings.Repeat("w", 80)
	o.RefLines, o.Markers = []RefLine{{Value: 1, Label: long}}, []Marker{{T: t0, Label: long}}
	for line := range strings.SplitSeq(render(t, ss, o), "\n") {
		assert.LessOrEqual(t, ansi.StringWidth(line), o.Width, line)
	}
}

func TestMarksMinimumSize(t *testing.T) {
	t.Parallel()
	many := make([]Series, 6)
	for i := range many {
		many[i] = Series{Name: fmt.Sprintf("web-%d", i), Points: points(ratio, 0.1, 0.5, 0.9)}
	}
	many = append(many, Series{Name: "rss", Points: points(bytes, 1<<20, 2<<20, 3<<20)})
	marks := func(o Options) Options {
		o.RefLines = []RefLine{{Value: 0.25, Label: "25 % compact up to here"}, {Value: 0.75, Right: true, Label: "75 %"}, {Value: 0.5, Dash: DashSolid}}
		o.Markers = []Marker{{T: t0.Add(2 * step2s), Label: "a playhead with a long label"}, {T: t0, Dash: DashDotted}}
		return o
	}
	for _, ss := range [][]Series{many[:1], many[:2], many} {
		for _, h := range []int{minLineHeight, minLineHeight + 1, 12} {
			for _, w := range []int{minWidth, minWidth + 1, 80} {
				for _, o := range []Options{
					marks(Options{Width: w, Height: h, Interval: step2s}),
					marks(Options{Width: w, Height: h, Interval: step2s, YMin: 0, YMax: 1}),
					marks(Options{Width: w, Height: h, Interval: step2s, YMin: 0, YMax: 1, Y2Min: 0, Y2Max: 8 << 20}),
				} {
					got := render(t, ss, o)
					lines := strings.Split(got, "\n")
					assert.Len(t, lines, h, "the frame has its height:\n%s", got)
					for _, line := range lines {
						assert.LessOrEqual(t, ansi.StringWidth(line), w, "%q in\n%s", line, got)
					}
					plot := 0
					for _, line := range lines {
						if strings.Contains(line, "┤") || strings.HasPrefix(line, "      │") {
							plot++
						}
					}
					assert.GreaterOrEqual(t, plot, minPlotRows, "the plot keeps its rows:\n%s", got)
				}
			}
		}
	}
	got := render(t, many, marks(Options{Width: minWidth, Height: minLineHeight, Interval: step2s}))
	assert.Contains(t, got, "more", "the legend counts the entries it hides:\n%s", got)
}

func TestMarkLegendCount(t *testing.T) {
	t.Parallel()
	ss := []Series{{Name: "a", Points: points(count, 1, 2)}}
	o := Options{
		Width: 30, Height: 8, Interval: step2s,
		RefLines: []RefLine{{Value: 1, Label: "one of the lines"}, {Value: 2, Label: "two of the lines"}, {Value: 3, Label: "three of the lines"}},
		Markers:  []Marker{{T: t0, Label: "a marker"}},
	}
	assert.Contains(t, render(t, ss, o), "+2 more")
	o.Height = 0
	assert.NotContains(t, render(t, ss, o), "more", "a chart without a fixed height lists every entry")
}

func TestDashOn(t *testing.T) {
	t.Parallel()
	pattern := func(d Dash, vertical bool) string {
		var b strings.Builder
		for i := range 16 {
			if d.on(i, vertical) {
				b.WriteByte('#')
			} else {
				b.WriteByte('.')
			}
		}
		return b.String()
	}
	assert.Equal(t, "####..####..####", pattern(DashDashed, false))
	assert.Equal(t, "#.#.#.#.#.#.#.#.", pattern(DashDotted, false))
	assert.Equal(t, "################", pattern(DashSolid, false))
	assert.Equal(t, "####....####....", pattern(DashDashed, true))
	assert.Equal(t, "#...#...#...#...", pattern(DashDotted, true))
	assert.Equal(t, "################", pattern(DashSolid, true))
}
