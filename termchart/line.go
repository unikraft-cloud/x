// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package termchart

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/NimbleMarkets/ntcharts/v2/linechart/timeserieslinechart"
	"github.com/charmbracelet/x/ansi"

	"unikraft.com/x/series"
)

const (
	// defaultPlotRows is the number of plot rows for a zero Height.
	defaultPlotRows = 12
	minPlotRows     = 5
	minLineHeight   = 8
	maxLegendRows   = 2
)

// axis is one value axis of a line chart.
type axis struct {
	unit        series.Unit
	bottom, top float64
	// fixed tells that the range is set by the options, not by the data.
	fixed bool
	// labels maps plot rows to their labels.
	labels map[int]string
}

// line draws the series as braille lines over time. The series of the first
// unit use the left axis, and the series of a second unit the right axis.
func line(ss []Series, o Options) (string, error) {
	if err := numbers(ss); err != nil {
		return "", err
	}
	if err := checkMarks(o); err != nil {
		return "", err
	}
	fixed, err := fixedRanges(o)
	if err != nil {
		return "", err
	}
	if o.Width < minWidth || (o.Height != 0 && o.Height < minLineHeight) {
		return tooSmall(o, minWidth, minLineHeight), nil
	}

	var units []series.Unit
	axisOf := make([]int, len(ss))
	for i, s := range ss {
		axisOf[i] = -1
		if u, ok := unitOf(s); ok {
			if axisOf[i] = slices.Index(units, u); axisOf[i] < 0 {
				units = append(units, u)
				axisOf[i] = len(units) - 1
			}
		}
	}
	if len(units) > 2 {
		names := make([]string, len(units))
		for i, u := range units {
			names[i] = u.String()
		}
		return "", fmt.Errorf("a line chart shows at most 2 units, got %s and %s",
			strings.Join(names[:len(names)-1], ", "), names[len(names)-1])
	}

	gutterR := 0
	if len(units) == 2 {
		gutterR = 1 + axisLabelWidth
	}
	plotW := o.Width - (axisLabelWidth + 1) - gutterR
	// A chart of two units names the unit of each axis above it.
	var header []string
	if len(units) == 2 {
		l, r := units[0].String(), units[1].String()
		header = []string{o.Style.Axis.Render(l + strings.Repeat(" ", max(o.Width-len(l)-len(r), 1)) + r)}
	}
	var right, oldest time.Time
	for _, s := range ss {
		if len(s.Points) == 0 {
			continue
		}
		if t := s.Points[len(s.Points)-1].T; t.After(right) {
			right = t
		}
		if t := s.Points[0].T; oldest.IsZero() || t.Before(oldest) {
			oldest = t
		}
	}
	left := oldest
	if o.Interval > 0 {
		left = right.Add(-time.Duration(2*plotW-1) * o.Interval)
	}
	if !right.After(left) {
		left = right.Add(-time.Second)
	}

	axes := make([]axis, max(len(units), 1))
	for j := range axes {
		lo, hi := 0.0, 0.0
		for i, s := range ss {
			for _, p := range s.Points {
				if axisOf[i] == j && p.OK && !p.T.Before(left) {
					lo, hi = min(lo, p.V), max(hi, p.V)
				}
			}
		}
		if j < len(units) {
			axes[j].unit = units[j]
		}
		if j < len(fixed) && fixed[j].ok {
			axes[j].bottom, axes[j].top, axes[j].fixed = fixed[j].lo, fixed[j].hi, true
			continue
		}
		for _, r := range o.RefLines {
			if refAxis(r, len(axes)) == j {
				lo, hi = min(lo, r.Value), max(hi, r.Value)
			}
		}
		a := &axes[j]
		a.top = axisTop(hi, a.unit)
		if lo < 0 {
			a.bottom = -axisTop(-lo, a.unit)
			if hi == 0 {
				a.top = 0
			}
		}
	}
	refs, markers := o.visibleMarks(axes, left, right, right.IsZero())

	plotH, legendMax := defaultPlotRows, 0
	if o.Height != 0 {
		// The legend gives up rows before the plot gets fewer than minPlotRows.
		legendMax = min(maxLegendRows, o.Height-1-len(header)-minPlotRows)
	}
	legend := legendRows(ss, markEntries(refs, markers, axes, o), o, legendMax)
	if o.Height != 0 {
		plotH = o.Height - 1 - len(legend) - len(header)
	}
	for j := range axes {
		a := &axes[j]
		labels := axisLabels([]float64{a.top, (a.top + a.bottom) / 2, a.bottom}, a.unit)
		a.labels = map[int]string{0: labels[0], plotH / 2: labels[1], plotH - 1: labels[2]}
	}

	chart := timeserieslinechart.New(plotW, plotH, timeserieslinechart.WithXYSteps(0, 0))
	chart.SetTimeRange(left, right)
	chart.SetViewTimeRange(left, right)
	chart.SetYRange(axes[0].bottom, axes[0].top)
	chart.SetViewYRange(axes[0].bottom, axes[0].top)
	var names []string
	for i, s := range ss {
		if axisOf[i] < 0 {
			continue
		}
		// A value of the right axis is moved to the same place on the left one.
		a, l := axes[axisOf[i]], axes[0]
		for r, run := range runs(s, left) {
			name := fmt.Sprintf("%d:%d", i, r)
			chart.SetDataSetStyle(name, o.Style.lineStyle(i))
			for _, p := range run {
				chart.PushDataSet(name, timeserieslinechart.TimePoint{Time: p.T, Value: onLeft(a, l, a.clip(p.V))})
			}
			names = append(names, name)
		}
	}
	if len(names) > 0 {
		chart.DrawBrailleDataSets(names)
	}
	drawMarks(&chart, plotW, plotH, axes, refs, markers, o.Style)
	canvas := strings.Split(chart.View(), "\n")

	lines := append(make([]string, 0, len(header)+plotH+1+len(legend)), header...)
	for r := range plotH {
		label, tick := "", "│"
		if l, ok := axes[0].labels[r]; ok {
			label, tick = l, "┤"
		}
		row := o.Style.Axis.Render(fmt.Sprintf("%*s%s", axisLabelWidth, label, tick))
		cells := ""
		if r < len(canvas) {
			cells = canvas[r]
		}
		if len(axes) == 1 {
			lines = append(lines, strings.TrimRight(row+cells, " "))
			continue
		}
		label, tick = "", "│"
		if l, ok := axes[1].labels[r]; ok {
			label, tick = l, "├"
		}
		lines = append(lines, row+padRight(cells, plotW)+o.Style.Axis.Render(strings.TrimRight(tick+label, " ")))
	}
	times := ""
	if !right.IsZero() {
		times = timeLabels(right, o, plotW)
	}
	lines = append(lines, o.Style.Axis.Render(strings.TrimRight(strings.Repeat(" ", axisLabelWidth+1)+times, " ")))
	lines = append(lines, legend...)
	return strings.Join(lines, "\n"), nil
}

// runs splits the points of a series from left on into runs of points that
// have a value. A bool series gets steps.
func runs(s Series, left time.Time) [][]series.Point {
	var out [][]series.Point
	var run []series.Point
	for _, p := range s.Points {
		if p.T.Before(left) {
			continue
		}
		if len(run) > 0 && !p.OK {
			out, run = append(out, run), nil
		}
		if !p.OK {
			continue
		}
		if len(run) > 0 && p.Bool && run[len(run)-1].V != p.V {
			step := run[len(run)-1]
			step.T = p.T
			run = append(run, step)
		}
		run = append(run, p)
	}
	if len(run) > 0 {
		out = append(out, run)
	}
	return out
}

// legendEntry is one entry of the legend: a styled glyph and a text.
type legendEntry struct {
	glyph, text string
}

// legendRows lists each series with its newest value, in its line style, and
// then the extra entries. The entries that do not fit in maxRows rows are
// counted. Zero means no limit.
func legendRows(ss []Series, extra []legendEntry, o Options, maxRows int) []string {
	type entry struct {
		text string
		w    int
	}
	entries := make([]legendEntry, 0, len(ss)+len(extra))
	for i, s := range ss {
		last := "-"
		if p, ok := newest(s); ok {
			last = p.Unit.Format(p.V)
		}
		entries = append(entries, legendEntry{o.Style.lineStyle(i).Render("■"), strings.TrimLeft(s.Name+" "+last, " ")})
	}
	entries = append(entries, extra...)

	var rows [][]entry
	rowW := 0
	for _, le := range entries {
		text := ansi.Truncate(le.text, o.Width-2, "…")
		e := entry{le.glyph + " " + o.Style.Note.Render(text), 2 + ansi.StringWidth(text)}
		if len(rows) == 0 || rowW+rowGap+e.w > o.Width {
			rows, rowW = append(rows, nil), -rowGap
		}
		rows[len(rows)-1] = append(rows[len(rows)-1], e)
		rowW += rowGap + e.w
	}

	hidden := ""
	if maxRows > 0 && len(rows) > maxRows {
		rows = rows[:maxRows]
		shown := 0
		for _, row := range rows {
			shown += len(row)
		}
		last := rows[len(rows)-1]
		for {
			hidden = fmt.Sprintf("+%d more", len(entries)-shown)
			w := len(hidden)
			for _, e := range last {
				w += e.w + rowGap
			}
			if w <= o.Width || len(last) == 0 {
				break
			}
			last, shown = last[:len(last)-1], shown-1
		}
		rows[len(rows)-1] = last
	}

	out := make([]string, len(rows))
	for i, row := range rows {
		parts := make([]string, len(row))
		for j, e := range row {
			parts[j] = e.text
		}
		out[i] = strings.Join(parts, strings.Repeat(" ", rowGap))
	}
	if hidden != "" {
		out[len(out)-1] = strings.TrimLeft(out[len(out)-1]+strings.Repeat(" ", rowGap)+o.Style.Note.Render(hidden), " ")
	}
	return out
}
