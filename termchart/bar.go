// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package termchart

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/NimbleMarkets/ntcharts/v2/barchart"
	"github.com/charmbracelet/x/ansi"

	"unikraft.com/x/series"
)

// minBar is the fewest cells of a bar.
const minBar = 10

// barRow is one row of a bar chart.
type barRow struct {
	label, text string
	// tail is the end of the label that a cut label keeps whole.
	tail string
	v    float64
	// scale is the value of a full bar.
	scale float64
	style lipgloss.Style
}

// bars draws one bar for each series at its newest value. The series of one
// group and unit share a scale.
func bars(ss []Series, o Options) (string, error) {
	if err := numbers(ss); err != nil {
		return "", err
	}
	type scaleKey struct {
		group string
		unit  series.Unit
	}
	scale := map[scaleKey]float64{}
	keys := make([]scaleKey, len(ss))
	rows := make([]barRow, len(ss))
	for i, s := range ss {
		rows[i] = barRow{label: s.Name, tail: s.Tail, text: "-", style: o.Style.lineStyle(i)}
		if p, ok := newest(s); ok {
			keys[i] = scaleKey{s.Group, p.Unit}
			rows[i].v, rows[i].text = p.V, p.Unit.Format(p.V)
			scale[keys[i]] = max(scale[keys[i]], p.V)
		}
	}
	for i := range rows {
		rows[i].scale = scale[keys[i]]
		if keys[i].unit.Base == series.Ratio {
			rows[i].scale = max(rows[i].scale, ratioTop)
		}
	}
	return drawBars(rows, nil, o), nil
}

// drawBars draws the rows as bars between their labels and texts. The notes
// follow the rows.
func drawBars(rows []barRow, notes []string, o Options) string {
	minH := 1 + len(notes)
	if o.Width < minWidth || (o.Height != 0 && o.Height < minH) {
		return tooSmall(o, minWidth, minH)
	}
	hidden := 0
	if budget := rowBudget(o) - len(notes); len(rows) > budget {
		keep := max(budget-1, 1)
		if budget > 1 {
			hidden = len(rows) - keep
		}
		rows = rows[:keep]
	}
	labels := make([]string, len(rows))
	textW, minLabelW := 0, 0
	for i, r := range rows {
		labels[i] = r.label
		textW = max(textW, ansi.StringWidth(r.text))
		minLabelW = max(minLabelW, minLabelWidth(r.label, r.tail))
	}
	labelW := labelWidth(labels)
	barW := o.Width - labelW - 2*rowGap - textW
	if barW < minBar {
		labelW = max(labelW-(minBar-barW), min(labelW, minLabelW))
		barW = max(o.Width-labelW-2*rowGap-textW, 1)
	}

	gap := strings.Repeat(" ", rowGap)
	out := make([]string, 0, len(rows)+1+len(notes))
	for _, r := range rows {
		label := padRight(shortenLabel(r.label, r.tail, labelW), labelW)
		out = append(out, o.Style.Axis.Render(label)+gap+padRight(bar(r, barW), barW)+gap+o.Style.Note.Render(r.text))
	}
	if hidden > 0 {
		out = append(out, o.Style.Note.Render(fmt.Sprintf("+%d more", hidden)))
	}
	return strings.Join(append(out, notes...), "\n")
}

// bar draws the bar of a row, w cells wide. A negative value has no bar.
func bar(r barRow, w int) string {
	scale := r.scale
	if scale <= 0 {
		scale = 1
	}
	chart := barchart.New(w, 1,
		barchart.WithHorizontalBars(), barchart.WithNoAxis(), barchart.WithNoAutoBarWidth(),
		barchart.WithBarWidth(1), barchart.WithBarGap(0), barchart.WithMaxValue(scale))
	chart.Push(barchart.BarData{Values: []barchart.BarValue{{Value: min(max(r.v, 0), scale), Style: r.style}}})
	chart.Draw()
	return strings.TrimRight(chart.View(), " ")
}
