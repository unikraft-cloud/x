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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"unikraft.com/x/series"
)

const step2s = 2 * time.Second

var (
	t0    = time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	bytes = series.Unit{Base: series.Bytes}
	ratio = series.Unit{Base: series.Ratio}
)

// points returns points 2s apart. NaN is a gap.
func points(unit series.Unit, values ...float64) []series.Point {
	out := make([]series.Point, len(values))
	for i, v := range values {
		out[i] = series.Point{T: t0.Add(time.Duration(i) * step2s), V: v, Unit: unit, OK: !math.IsNaN(v)}
	}
	return out
}

func text(s string) []series.Point {
	return []series.Point{{T: t0, Text: s, OK: true}}
}

func render(t *testing.T, ss []Series, o Options) string {
	t.Helper()
	out, err := Render(ss, o)
	require.NoError(t, err)
	return out
}

func TestLine(t *testing.T) {
	t.Parallel()
	o := Options{Width: 30, Height: 8, Interval: step2s}
	want := `  8MiB┤                     ⡇⡇
      │                     ⡇⢣
      │                     ⡇⢸
  4MiB┤                    ⢸
      │                    ⢸
    0B┤                    ⢸
          11:59          12:00
■ a 4 MiB`
	assert.Equal(t, want, render(t, []Series{{Name: "a", Points: points(bytes, 0, 8<<20, math.NaN(), 8<<20, 4<<20)}}, o), "a gap breaks the line")

	want = `bytes                    ratio
  4MiB┤               ⢸├100%
      │               ⡎│
  2MiB┤               ⢳├50%
      │               ⡎│
    0B┤                ├0%
                  12:00
■ rss 4 MiB  ■ cpu 50%`
	got := render(t, []Series{{Name: "rss", Points: points(bytes, 2<<20, 4<<20)}, {Name: "cpu", Points: points(ratio, 0.2, 0.5)}}, o)
	assert.Equal(t, want, got, "a second unit gets the right axis")
	got = render(t, []Series{{Name: "rss", Points: points(bytes, 2<<20, 4<<20)}, {Name: "cpu", Points: points(ratio, 0.2, 0.5)}, {Name: "mem", Points: points(ratio, 0.1, 0.2)}}, o)
	want = `bytes                    ratio
  4MiB┤               ⢸├100%
      │               ⡎│
  2MiB┤               ⢳├50%
      │               ⣎│
    0B┤               ⠊├0%
                  12:00
■ rss 4 MiB  +2 more`
	assert.Equal(t, want, got, "the legend gives up rows to the plot")
	got = render(t, []Series{{Name: "d", Points: points(series.Unit{}, -0.002, -0.004)}}, o)
	assert.True(t, strings.HasPrefix(got, "     0┤"), "an axis below zero ends at zero:\n%s", got)

	_, err := Render([]Series{
		{Name: "a", Points: points(bytes, 1)},
		{Name: "b", Points: points(ratio, 1)},
		{Name: "c", Points: points(series.Unit{}, 1)},
	}, o)
	require.EqualError(t, err, "a line chart shows at most 2 units, got bytes, ratio and count")
	_, err = Render([]Series{{Name: "state", Points: text("running")}}, o)
	require.ErrorIs(t, err, ErrNotNumber)
	require.EqualError(t, err, "state is not a number")

	late := points(bytes, 1, 2, 3)
	late[2].T = late[1].T.Add(5 * step2s)
	assert.Len(t, runs(Series{Points: late}, time.Time{}), 1, "a slow poll does not break the line")

	many := make([]Series, 12)
	for i := range many {
		many[i] = Series{Name: fmt.Sprintf("web-%d", i), Points: points(bytes, 1)}
	}
	assert.NotContains(t, render(t, many, Options{Width: 30, Interval: step2s}), "more", "a chart without a fixed height lists each series")
}

func TestLineSteps(t *testing.T) {
	t.Parallel()
	up := points(series.Unit{}, 0, 0, 1, 1)
	for i := range up {
		up[i].Bool = true
	}
	lines := strings.Split(render(t, []Series{{Name: "up", Points: up}}, Options{Width: 30, Height: 8, Interval: step2s}), "\n")
	assert.Equal(t, []string{"     1┤                      ⡏", "     0┤                     ⣀⡇"}, []string{lines[0], lines[5]}, "a bool changes as a step")
}

func TestRows(t *testing.T) {
	t.Parallel()
	spark := []Series{
		{Name: "web-1", Group: "rss", Points: points(bytes, 0, 1<<20, math.NaN(), 8<<20)},
		{Name: "web-2", Group: "rss", Points: points(bytes, 2<<20, 4<<20)},
	}
	assert.Equal(t, `web-1       ▁▂ █  last 8 MiB / max 8 MiB
web-2         ▃▅  last 4 MiB / max 4 MiB`, render(t, spark, Options{Kind: KindSpark, Width: 40}), "one group shares a scale")
	assert.Equal(t, "d          ▁█▅  last -2 MiB / max -1 MiB", render(t, []Series{{Name: "d", Points: points(bytes, -3<<20, -1<<20, -2<<20)}}, Options{Kind: KindSpark, Width: 40}), "a negative series has a shape")
	assert.Equal(t, "cpu                 ▅█  last 6% / max 6%", render(t, []Series{{Name: "cpu", Points: points(ratio, 0.03, 0.06)}}, Options{Kind: KindSpark, Width: 40}), "a sparkline scales to its values")
	slow := []float64{1 << 30}
	for range 30 {
		slow = append(slow, 1000<<20)
	}
	assert.Equal(t, "x  ██████████████████████  last 1000 MiB", render(t, []Series{{Name: "x", Points: points(bytes, slow...)}}, Options{Kind: KindSpark, Width: 40}), "a stat that does not fit drops its max")
	assert.Equal(t, "cpu  ▋                      3%\nmem  █                      5%", render(t, []Series{{Name: "cpu", Points: points(ratio, 0.03)}, {Name: "mem", Points: points(ratio, 0.05)}}, Options{Kind: KindBar, Width: 30}), "a ratio bar is a share of 100%")
	more := append(spark, Series{Name: "web-3", Group: "rss", Points: points(bytes, 1)})
	assert.Equal(t, "web-1            ▁▂ █  last 8 MiB / max 8 MiB\n+2 more", render(t, more, Options{Kind: KindSpark, Width: 45, Height: 2}))

	bar := []Series{
		{Name: "web-1", Points: points(bytes, 4<<20)},
		{Name: "web-2", Points: points(bytes, 1<<20)},
		{Name: "web-3", Points: points(bytes, 1, math.NaN())},
	}
	assert.Equal(t, `web-1  ████████████████  4 MiB
web-2  ████              1 MiB
web-3                    -`, render(t, bar, Options{Kind: KindBar, Width: 30}))
}

func TestTitle(t *testing.T) {
	t.Parallel()
	two := []Series{{Name: "rss", Points: points(bytes, 1<<20)}, {Name: "max", Points: points(bytes, 2<<20)}}
	assert.Equal(t, "web-1\nrss  █████████           1 MiB", render(t, two, Options{Kind: KindBar, Width: 30, Height: 2, Title: "web-1"}), "the title takes a row of the frame")
	got := render(t, []Series{{Name: "a\x1b[31mb", Points: points(bytes, 1)}}, Options{Kind: KindBar, Width: 30, Title: "t\nu"})
	assert.Equal(t, 2, strings.Count(got, "\n")+1, "a title stays on its row")
	assert.NotContains(t, got, "\x1b", "a series name has no escape")
}

func TestHistogram(t *testing.T) {
	t.Parallel()
	states := []Series{
		{Name: "a", Points: text("running")},
		{Name: "b", Points: text("stopped")},
		{Name: "c", Points: text("running")},
		{Name: "d", Points: points(bytes, math.NaN())},
	}
	assert.Equal(t, `running  ██████████████████  2
stopped  █████████           1
1 without a value`, render(t, states, Options{Kind: KindHistogram, Width: 30}))
	assert.Equal(t, "x y  ██████████████████████  1", render(t, []Series{{Points: text("x\ny")}}, Options{Kind: KindHistogram, Width: 30}), "a text value stays on its row")

	sizes := []Series{{Points: points(bytes, 1<<20)}, {Points: points(bytes, 2<<20)}, {Points: points(bytes, 4<<20)}}
	assert.Equal(t, `1 MiB–2 MiB  ████████████████████████  1
2 MiB–3 MiB  ████████████████████████  1
3 MiB–4 MiB  ████████████████████████  1`, render(t, sizes, Options{Kind: KindHistogram, Width: 40, Buckets: 3}))
	close := []Series{{Points: points(ratio, 0.5)}, {Points: points(ratio, 0.501)}}
	assert.Equal(t, `50%–50%    ██████████████████████████  1
50%–50.1%  ██████████████████████████  1`, render(t, close, Options{Kind: KindHistogram, Width: 40, Buckets: 8}), "buckets halve until their labels differ")

	assert.Equal(t, render(t, sizes, Options{Kind: KindHistogram, Width: 40, Buckets: 10}), render(t, sizes, Options{Kind: KindHistogram, Width: 40, Buckets: -1}), "a bucket count below 1 is the default")
	assert.Equal(t, "1 MiB–2.5 MiB  ██████████████████████  2\n2.5 MiB–4 MiB  ███████████             1", render(t, sizes, Options{Kind: KindHistogram, Width: 40, Height: 2, Buckets: 3}), "the buckets fit in the rows")

	_, err := Render(append(sizes, Series{Points: points(ratio, 1)}), Options{Kind: KindHistogram, Width: 40})
	require.EqualError(t, err, "a histogram needs one unit, got bytes and ratio")
	_, err = Render(append(sizes, states[0]), Options{Kind: KindHistogram, Width: 40})
	require.EqualError(t, err, "a histogram needs only numbers or only text")
}

func TestTooSmall(t *testing.T) {
	t.Parallel()
	ss := []Series{{Name: "a", Points: points(bytes, 1, 2)}}
	for _, o := range []Options{{Width: minWidth - 1}, {Width: 80, Height: minLineHeight - 1}, {Kind: KindSpark, Width: minSparkWidth - 1}} {
		got := render(t, ss, o)
		assert.Contains(t, got, "too small")
		assert.LessOrEqual(t, len([]rune(got)), o.Width)
	}
	assert.Equal(t, "t\ntoo small, need 30x9", render(t, ss, Options{Width: 80, Height: minLineHeight, Title: "t"}), "the title row counts")
}

func TestShortenMiddle(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "abcdefghijkl…tuvwxyz0123", shortenMiddle("abcdefghijklmnopqrstuvwxyz0123", 24))
	assert.Equal(t, "日本語のイン…テスト長い", shortenMiddle("日本語のインスタンス名前テスト長い", 24), "a split wide character goes")
	assert.Equal(t, "a-ra…ame handled", shortenLabel("a-rather-long-instance-name handled", "handled", 16), "the tail stays whole")
	long := []Series{{Name: "a-rather-long-instance-name handled", Tail: "handled", Points: points(bytes, 1000<<20)}}
	assert.Equal(t, "a-…e handled  ██████  1000 MiB", render(t, long, Options{Kind: KindBar, Width: 30}), "a bar label keeps its tail")
}

func TestDayLabels(t *testing.T) {
	t.Parallel()
	o := Options{Interval: 24 * time.Hour}
	assert.Equal(t, "      Aug 28        Sep 25        Oct 23        Nov 20        Dec 18", strings.TrimRight(timeLabels(t0, o, 74), " "))
}

func TestAxisTop(t *testing.T) {
	t.Parallel()
	assert.InDelta(t, 1, axisTop(0, series.Unit{}), 0, "a flat zero line has height")
	assert.InDelta(t, 1024, axisTop(0, bytes), 0, "a scale of bytes ends at 1 KiB or more")
	assert.InDelta(t, 0.05, axisTop(0.045, series.Unit{Base: series.Seconds}), 1e-12, "45 ms has no floor")
	assert.InDelta(t, 40, axisTop(37, series.Unit{}), 0)
	assert.InDelta(t, 1<<30, axisTop(900<<20, bytes), 0, "a top near 1000 MiB is 1 GiB")
	assert.InDelta(t, 2500<<40, axisTop(2<<50, bytes), 0, "a value above the largest prefix")
}

func TestAxisLabels(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		v    float64
		unit series.Unit
		want string
	}{
		{0.5, series.Unit{}, "0.5"},
		{1250, series.Unit{PerSecond: true}, "1.25k"},
		{0.35, series.Unit{Base: series.Seconds}, "350ms"},
	} {
		assert.Equal(t, tt.want, axisLabels([]float64{tt.v}, tt.unit)[0])
	}
	for maxV, want := range map[float64][]string{
		130:       {"2.5m", "1.25m", "0s"},
		55 * 60:   {"1h", "30min", "0s"},
		22 * 3600: {"1d", "12h", "0s"},
		30 * 3600: {"1.5d", "18h", "0s"},
	} {
		top := axisTop(maxV, series.Unit{Base: series.Seconds})
		assert.Equal(t, want, axisLabels([]float64{top, top / 2, 0}, series.Unit{Base: series.Seconds}), "%v seconds", maxV)
	}
	mib := float64(1 << 20)
	assert.Equal(t, []string{"2.5MB", "1.25MB", "0B"}, axisLabels([]float64{2.5 * mib, 1.25 * mib, 0}, bytes), "one axis uses one prefix form")
	assert.Equal(t, []string{"1e18"}, axisLabels([]float64{1e18}, series.Unit{}), "a label that is too wide")
}
