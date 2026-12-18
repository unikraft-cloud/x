// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

// Package termchart draws series in a terminal as braille line charts,
// sparklines, bars or histograms. It does not read the clock or the terminal.
package termchart

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"unikraft.com/x/colors"
	"unikraft.com/x/series"
)

// Kind is the type of a chart.
type Kind string

const (
	// KindLine draws all series as lines over time, on one or two axes.
	KindLine Kind = "line"

	// KindSpark draws one sparkline row for each series.
	KindSpark Kind = "spark"

	// KindBar draws one bar for each series, at its newest value.
	KindBar Kind = "bar"

	// KindHistogram counts the newest values of the series.
	KindHistogram Kind = "histogram"
)

// Kinds lists every kind.
var Kinds = []Kind{KindLine, KindSpark, KindBar, KindHistogram}

// Series is one series of a chart.
type Series struct {
	// Name is the label of the series.
	Name string
	// Tail is the end of Name that a cut label keeps whole, such as a field
	// after the name of a resource.
	Tail string
	// Group is shared by the series that use one scale in spark and bar.
	Group string
	// Points are oldest first. The unit of the series is the unit of its
	// newest point that has a value.
	Points []series.Point
}

// Style holds the styles of a chart. The zero value draws plain text.
type Style struct {
	Title lipgloss.Style
	Axis  lipgloss.Style
	Note  lipgloss.Style
	// Lines are the styles of the series, used again from the first when
	// there are more series.
	Lines []lipgloss.Style
	// Ref is the style of the reference lines of a line chart.
	Ref lipgloss.Style
	// Marker is the style of the markers of a line chart.
	Marker lipgloss.Style
}

// DefaultStyle draws the axes and the notes in gray, and the series in the
// colors of unikraft.com/x/colors.
var DefaultStyle = Style{
	Title:  lipgloss.NewStyle().Bold(true),
	Axis:   lipgloss.NewStyle().Foreground(colors.Slate500),
	Note:   lipgloss.NewStyle().Foreground(colors.Slate500),
	Ref:    lipgloss.NewStyle().Foreground(colors.Slate500),
	Marker: lipgloss.NewStyle().Foreground(colors.Slate500),
	Lines: []lipgloss.Style{
		lipgloss.NewStyle().Foreground(colors.Primary),
		lipgloss.NewStyle().Foreground(colors.Success),
		lipgloss.NewStyle().Foreground(colors.Warning),
		lipgloss.NewStyle().Foreground(colors.Rose500),
		lipgloss.NewStyle().Foreground(colors.Blue300),
		lipgloss.NewStyle().Foreground(colors.Emerald300),
		lipgloss.NewStyle().Foreground(colors.Orange300),
		lipgloss.NewStyle().Foreground(colors.Rose300),
	},
}

// Options configure Render.
type Options struct {
	// Kind is the type of the chart. Empty means KindLine.
	Kind Kind
	// Title is the first row of the frame. Empty means no title.
	Title string
	// Width and Height are the size of the frame in cells. A zero Height
	// gives the default height of the kind.
	Width  int
	Height int
	// Interval is the time between two samples. It sets the time scale.
	Interval time.Duration
	// Loc is the time zone of the time labels. Nil means UTC.
	Loc *time.Location
	// Buckets is the number of buckets of a histogram of numbers. Zero
	// means 10.
	Buckets int

	// The fields below are for a line chart only; the other kinds ignore them.

	// YMin and YMax fix the range of the left value axis, instead of a range
	// that follows the data. The range is fixed when either is not zero, and
	// then YMax must be above YMin. A value outside it is drawn on the edge of
	// the plot. Y2Min and Y2Max do the same for the right axis of a chart of
	// two units, which has the units of the second series.
	YMin, YMax   float64
	Y2Min, Y2Max float64
	// RefLines are horizontal lines at a value of an axis.
	RefLines []RefLine
	// Markers are vertical lines at a time.
	Markers []Marker

	Style Style

	// titleRows is the part of Height that the title takes.
	titleRows int
}

const (
	minWidth      = 30
	minSparkWidth = 40
	// maxRows is the most rows of spark, bar and histogram for a zero Height.
	maxRows = 20
	// maxLabel is the widest label of a row.
	maxLabel = 24
	// rowGap is the space between the columns of a row.
	rowGap = 2
)

// Render draws the series as a chart of the kind, under the title.
func Render(ss []Series, o Options) (string, error) {
	ss = slices.Clone(ss)
	for i := range ss {
		ss[i].Name, ss[i].Tail = clean(ss[i].Name), clean(ss[i].Tail)
	}
	title := clean(o.Title)
	if title != "" && o.Height != 0 {
		if o.Height == 1 {
			title = ""
		} else {
			o.Height--
			o.titleRows = 1
		}
	}
	var out string
	var err error
	switch o.Kind {
	case KindLine, "":
		out, err = line(ss, o)
	case KindSpark:
		out, err = sparkRows(ss, o)
	case KindBar:
		out, err = bars(ss, o)
	case KindHistogram:
		out, err = histogram(ss, o)
	default:
		return "", fmt.Errorf("unknown chart kind %q", o.Kind)
	}
	if err != nil || title == "" {
		return out, err
	}
	return o.Style.Title.Render(ansi.Truncate(title, max(o.Width, 1), "…")) + "\n" + out, nil
}

// clean replaces the control characters of s with spaces, so that a label
// stays on its row.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

// tooSmall is the note of a frame that has no room for the chart.
func tooSmall(o Options, w, h int) string {
	note := fmt.Sprintf("too small, need %dx%d", w, h+o.titleRows)
	return o.Style.Note.Render(ansi.Truncate(note, max(o.Width, 1), ""))
}

// ErrNotNumber tells that a series has text where the chart needs numbers.
var ErrNotNumber = errors.New("not a number")

// numbers refuses a series with a text value.
func numbers(ss []Series) error {
	for _, s := range ss {
		for _, p := range s.Points {
			if p.OK && p.Text != "" {
				return fmt.Errorf("%s is %w", cmp.Or(s.Group, s.Name), ErrNotNumber)
			}
		}
	}
	return nil
}

// newest returns the newest point of a series. False means that it has no
// value.
func newest(s Series) (series.Point, bool) {
	if len(s.Points) == 0 {
		return series.Point{}, false
	}
	p := s.Points[len(s.Points)-1]
	return p, p.OK
}

// unitOf returns the unit of the newest point that has a value. False means
// that no point has a value.
func unitOf(s Series) (series.Unit, bool) {
	for _, p := range slices.Backward(s.Points) {
		if p.OK {
			return p.Unit, true
		}
	}
	return series.Unit{}, false
}

// lineStyle returns the style of the series at index i.
func (s Style) lineStyle(i int) lipgloss.Style {
	if len(s.Lines) == 0 {
		return lipgloss.NewStyle()
	}
	return s.Lines[i%len(s.Lines)]
}

// rowBudget returns the most rows of spark, bar and histogram.
func rowBudget(o Options) int {
	if o.Height == 0 {
		return maxRows
	}
	return o.Height
}

// shortenMiddle cuts the middle of s to fit in w cells.
func shortenMiddle(s string, w int) string {
	if ansi.StringWidth(s) <= w {
		return s
	}
	if w < 1 {
		return ""
	}
	tail := (w - 1) / 2
	head := w - 1 - tail
	cut := ansi.StringWidth(s) - tail
	end := ansi.TruncateLeft(s, cut, "")
	if ansi.StringWidth(end) > tail {
		// The cut splits a wide character, which then goes too.
		end = ansi.TruncateLeft(s, cut+1, "")
	}
	return ansi.Truncate(s, head, "") + "…" + end
}

// shortenLabel cuts a label to fit in w cells. It cuts the part before tail,
// and keeps tail whole when there is room.
func shortenLabel(s, tail string, w int) string {
	if ansi.StringWidth(s) <= w {
		return s
	}
	head, ok := strings.CutSuffix(s, " "+tail)
	headW := w - 1 - ansi.StringWidth(tail)
	if tail == "" || !ok || headW < 1 {
		return shortenMiddle(s, w)
	}
	return shortenMiddle(head, headW) + " " + tail
}

// minLabelWidth is the fewest cells of a cut label: its tail and a few cells
// of the rest, or minRowLabel.
func minLabelWidth(s, tail string) int {
	if tail == "" {
		return min(ansi.StringWidth(s), minRowLabel)
	}
	return min(ansi.StringWidth(s), ansi.StringWidth(tail)+1+minLabelHead)
}

// padRight pads s with spaces to w cells.
func padRight(s string, w int) string {
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}

// labelWidth returns the width of the label column: the widest label, at
// most maxLabel.
func labelWidth(labels []string) int {
	w := 0
	for _, l := range labels {
		w = max(w, ansi.StringWidth(l))
	}
	return min(w, maxLabel)
}
