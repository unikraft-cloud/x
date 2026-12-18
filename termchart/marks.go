// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package termchart

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/NimbleMarkets/ntcharts/v2/canvas"
	"github.com/NimbleMarkets/ntcharts/v2/canvas/graph"
	"github.com/NimbleMarkets/ntcharts/v2/canvas/runes"
	"github.com/NimbleMarkets/ntcharts/v2/linechart/timeserieslinechart"
)

// Dash is the pattern of a reference line or a marker. The zero value is a
// dashed line.
type Dash int

const (
	DashDashed Dash = iota
	DashDotted
	DashSolid
)

// RefLine is a horizontal line of a line chart at a value of an axis. It is
// merged into the dots of the series, so it never hides one, and its label is
// in the legend. The gutter shows its value on a row that has no axis label.
//
// On an axis that follows the data, the value is part of the range, so the
// line is always in the plot. On a fixed range, a line outside the range is
// not drawn.
type RefLine struct {
	// Value is in the unit of the axis.
	Value float64
	// Label is the text of the legend entry. Empty means the value.
	Label string
	Dash  Dash
	// Right puts the line on the right axis of a chart of two units. It has
	// no effect on a chart of one unit.
	Right bool
}

// Marker is a vertical line of a line chart at a time, for example the
// playhead of a replay. Its label is in the legend. A marker outside the time
// range of the chart is not drawn.
type Marker struct {
	T time.Time
	// Label is the text of the legend entry. Empty means the time.
	Label string
	Dash  Dash
}

// glyph is the mark of the legend entry of a line.
func (d Dash) glyph(vertical bool) string {
	switch {
	case d == DashSolid && vertical:
		return "│"
	case d == DashSolid:
		return "─"
	case d == DashDotted && vertical:
		return "┊"
	case d == DashDotted:
		return "┈"
	case vertical:
		return "┆"
	}
	return "╌"
}

// on tells if the dot at position i along a line is set.
func (d Dash) on(i int, vertical bool) bool {
	switch {
	case d == DashSolid:
		return true
	case d == DashDotted && vertical:
		return i%4 == 0
	case d == DashDotted:
		return i%2 == 0
	case vertical:
		return i%8 < 4
	}
	return i%6 < 4
}

// yRange is the fixed range of an axis. It is not set when ok is false, and
// the range follows the data.
type yRange struct {
	lo, hi float64
	ok     bool
}

// fixedRanges returns the fixed ranges of the left and the right axis.
func fixedRanges(o Options) ([2]yRange, error) {
	var out [2]yRange
	for i, v := range [][2]float64{{o.YMin, o.YMax}, {o.Y2Min, o.Y2Max}} {
		lo, hi := v[0], v[1]
		if lo == 0 && hi == 0 {
			continue
		}
		if math.IsNaN(lo) || math.IsNaN(hi) || math.IsInf(lo, 0) || math.IsInf(hi, 0) || hi <= lo {
			return out, fmt.Errorf("the y range %g to %g is not valid, the maximum must be above the minimum", lo, hi)
		}
		out[i] = yRange{lo, hi, true}
	}
	return out, nil
}

// clip moves v onto the plot when it is outside the range of a fixed axis.
func (a axis) clip(v float64) float64 {
	if !a.fixed {
		return v
	}
	return min(max(v, a.bottom), a.top)
}

// onLeft moves a value of axis a to the same place on the left axis l.
func onLeft(a, l axis, v float64) float64 {
	return l.bottom + (v-a.bottom)*(l.top-l.bottom)/(a.top-a.bottom)
}

// refAxis returns the index of the axis of a reference line in a chart of n
// axes.
func refAxis(r RefLine, n int) int {
	if r.Right && n == 2 {
		return 1
	}
	return 0
}

// placedRef is a reference line on its axis.
type placedRef struct {
	RefLine
	axis int
}

// visibleMarks returns the reference lines and markers that are in the
// plot. Without data there is no time scale, so no marker is in the plot.
func (o Options) visibleMarks(axes []axis, left, right time.Time, noData bool) ([]placedRef, []Marker) {
	var refs []placedRef
	for _, r := range o.RefLines {
		j := refAxis(r, len(axes))
		if a := axes[j]; !a.fixed || (r.Value >= a.bottom && r.Value <= a.top) {
			refs = append(refs, placedRef{r, j})
		}
	}
	var markers []Marker
	for _, m := range o.Markers {
		if !noData && !m.T.Before(left) && !m.T.After(right) {
			markers = append(markers, m)
		}
	}
	return refs, markers
}

// markEntries returns the legend entries of the reference lines and markers.
func markEntries(refs []placedRef, markers []Marker, axes []axis, o Options) []legendEntry {
	loc := cmp.Or(o.Loc, time.UTC)
	var out []legendEntry
	for _, r := range refs {
		label := cmp.Or(clean(r.Label), axes[r.axis].unit.Format(r.Value))
		out = append(out, legendEntry{o.Style.Ref.Render(r.Dash.glyph(false)), label})
	}
	for _, m := range markers {
		label := cmp.Or(clean(m.Label), m.T.In(loc).Format("15:04:05"))
		out = append(out, legendEntry{o.Style.Marker.Render(m.Dash.glyph(true)), label})
	}
	return out
}

// labelRef gives the gutter row of a reference line the value of the line. A
// row that has a label keeps it, and so does a row next to the same text, as
// the labels of an axis are not always on the row of their value.
func labelRef(a axis, row int, v float64) {
	label := axisLabels([]float64{v}, a.unit)[0]
	for r := row - 1; r <= row+1; r++ {
		if l, ok := a.labels[r]; ok && (r == row || l == label) {
			return
		}
	}
	a.labels[row] = label
}

// drawMarks draws the reference lines and the markers on the plot, and adds
// the value of each reference line to the gutter rows that have no label.
func drawMarks(chart *timeserieslinechart.Model, plotW, plotH int, axes []axis, refs []placedRef, markers []Marker, style Style) {
	for _, r := range refs {
		var row int
		overlay(chart, plotW, plotH, style.Ref, func(g *graph.BrailleGrid) {
			row = min(max(gridRow(chart, g, onLeft(axes[r.axis], axes[0], r.Value)), 0), 4*plotH-1)
			for x := range 2 * plotW {
				if r.Dash.on(x, false) {
					g.Set(canvas.Point{X: x, Y: row})
				}
			}
		})
		labelRef(axes[r.axis], row/4, r.Value)
	}
	for _, m := range markers {
		overlay(chart, plotW, plotH, style.Marker, func(g *graph.BrailleGrid) {
			x := min(max(gridColumn(chart, g, m.T), 0), 2*plotW-1)
			for y := range 4 * plotH {
				if m.Dash.on(y, true) {
					g.Set(canvas.Point{X: x, Y: y})
				}
			}
		})
	}
}

// checkMarks refuses a reference line or a marker that has no place.
func checkMarks(o Options) error {
	for _, r := range o.RefLines {
		if math.IsNaN(r.Value) || math.IsInf(r.Value, 0) {
			return errors.New("a reference line needs a finite value")
		}
	}
	for _, m := range o.Markers {
		if m.T.IsZero() {
			return errors.New("a marker needs a time")
		}
	}
	return nil
}

// overlay draws the dots that set puts on a braille grid over the plot onto
// the canvas of chart. A cell that already has braille dots keeps its style,
// so a mark never recolors or erases a series.
func overlay(chart *timeserieslinechart.Model, plotW, plotH int, style lipgloss.Style, set func(g *graph.BrailleGrid)) {
	grid := graph.NewBrailleGrid(plotW, plotH, 0, float64(plotW), 0, float64(plotH))
	set(grid)
	for y, row := range grid.BraillePatterns() {
		for x, r := range row {
			if r == runes.BrailleBlockOffset {
				continue
			}
			p := canvas.Point{X: x, Y: y}
			if cell := chart.Canvas.Cell(p); runes.IsBraillePattern(cell.Rune) {
				chart.Canvas.SetCell(p, canvas.NewCellWithStyle(runes.CombineBraillePatterns(cell.Rune, r), cell.Style))
				continue
			}
			chart.Canvas.SetCell(p, canvas.NewCellWithStyle(r, style))
		}
	}
}

// gridRow returns the row of a braille grid for a value of the left axis. The
// cell row of the plot is the row divided by 4.
func gridRow(chart *timeserieslinechart.Model, grid *graph.BrailleGrid, v float64) int {
	return grid.GridPoint(chart.ScaleFloat64PointForLine(canvas.Float64Point{Y: v})).Y
}

// gridColumn returns the column of a braille grid for a time. The cell column
// of the plot is the column divided by 2.
func gridColumn(chart *timeserieslinechart.Model, grid *graph.BrailleGrid, t time.Time) int {
	return grid.GridPoint(chart.ScaleFloat64PointForLine(canvas.Float64Point{X: float64(t.UnixMilli()) / 1e3})).X
}
