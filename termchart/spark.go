// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package termchart

import (
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"unikraft.com/x/series"
)

var sparkBlocks = []rune("▁▂▃▄▅▆▇█")

const (
	// minSparkLine is the fewest cells of a sparkline.
	minSparkLine = 8
	// minRowLabel is the fewest cells of a label that is cut.
	minRowLabel = 8
	// minLabelHead is the fewest cells of the part of a label before its tail.
	minLabelHead = 4
)

// sparkline draws the newest points as one row of blocks, from floor to
// ceiling. A gap is a blank cell.
func sparkline(points []series.Point, width int, floor, ceiling float64) string {
	points = points[max(0, len(points)-width):]
	var sb strings.Builder
	sb.WriteString(strings.Repeat(" ", width-len(points)))
	for _, p := range points {
		if !p.OK {
			sb.WriteRune(' ')
			continue
		}
		level := 0
		if ceiling > floor {
			level = int(math.Round(min(max((p.V-floor)/(ceiling-floor), 0), 1) * float64(len(sparkBlocks)-1)))
		}
		sb.WriteRune(sparkBlocks[level])
	}
	return sb.String()
}

// statMode is how much text follows a sparkline.
type statMode int

const (
	// statFull is the newest and the largest value.
	statFull statMode = iota
	// statLast is the newest value.
	statLast
	statNone
)

// stat is the text after a sparkline, for the newest window points.
func stat(s Series, mode statMode, window int) string {
	if mode == statNone {
		return ""
	}
	points := s.Points[max(0, len(s.Points)-window):]
	unit, ok := unitOf(Series{Points: points})
	if !ok {
		return "no value"
	}
	last := "-"
	if p := points[len(points)-1]; p.OK {
		last = p.Unit.Format(p.V)
	}
	if mode == statLast {
		return "last " + last
	}
	_, hi := extent(points)
	return "last " + last + " / max " + unit.Format(hi)
}

// extent returns the lowest and the highest value of the points. The lowest
// is at most 0, so that positive values keep a zero baseline.
func extent(points []series.Point) (lo, hi float64) {
	hi = math.Inf(-1)
	for _, p := range points {
		if p.OK {
			lo, hi = min(lo, p.V), max(hi, p.V)
		}
	}
	return lo, max(hi, lo)
}

// sparkRows draws one sparkline row for each series. It picks the longest
// stat that leaves room for a label and a sparkline.
func sparkRows(ss []Series, o Options) (string, error) {
	if err := numbers(ss); err != nil {
		return "", err
	}
	if o.Width < minSparkWidth {
		return tooSmall(o, minSparkWidth, 1), nil
	}
	shown, hidden := ss, 0
	if budget := rowBudget(o); len(ss) > budget {
		keep := max(budget-1, 1)
		if budget > 1 {
			hidden = len(ss) - keep
		}
		shown = ss[:keep]
	}
	labels := make([]string, len(shown))
	minLabelW := 0
	for i, s := range shown {
		labels[i] = s.Name
		minLabelW = max(minLabelW, minLabelWidth(s.Name, s.Tail))
	}
	natLabelW := labelWidth(labels)
	minLabelW = min(minLabelW, natLabelW)

	widest := func(mode statMode, window int) int {
		w := 0
		for _, s := range shown {
			w = max(w, ansi.StringWidth(stat(s, mode, window)))
		}
		return w
	}
	var mode statMode
	var labelW, statW, sparkW int
	for mode = statFull; ; mode++ {
		statW = widest(mode, math.MaxInt)
		room := o.Width - rowGap - minSparkLine
		if statW > 0 {
			room -= rowGap + statW
		}
		if room < minLabelW && mode < statNone {
			continue
		}
		labelW = max(min(natLabelW, room), minLabelW)
		sparkW = o.Width - labelW - rowGap
		if statW > 0 {
			sparkW -= rowGap + statW
			// The stat of the drawn points can be wider than the stat of all.
			if w := widest(mode, sparkW); w > statW {
				if sparkW-(w-statW) < minSparkLine {
					continue
				}
				sparkW, statW = sparkW-(w-statW), w
			}
		}
		break
	}

	type scaleKey struct {
		group string
		unit  series.Unit
	}
	type span struct{ lo, hi float64 }
	scale := map[scaleKey]span{}
	keys := make([]scaleKey, len(shown))
	for i, s := range shown {
		unit, _ := unitOf(s)
		keys[i] = scaleKey{s.Group, unit}
		lo, hi := extent(s.Points[max(0, len(s.Points)-sparkW):])
		prev, ok := scale[keys[i]]
		if ok {
			lo, hi = min(lo, prev.lo), max(hi, prev.hi)
		}
		scale[keys[i]] = span{lo, hi}
	}

	gap := strings.Repeat(" ", rowGap)
	out := make([]string, 0, len(shown)+1)
	for i, s := range shown {
		label := padRight(shortenLabel(s.Name, s.Tail, labelW), labelW)
		sc := scale[keys[i]]
		row := o.Style.Axis.Render(label) + gap + o.Style.lineStyle(i).Render(sparkline(s.Points, sparkW, sc.lo, sc.hi))
		if statW > 0 {
			row += gap + o.Style.Note.Render(ansi.Truncate(stat(s, mode, sparkW), statW, ""))
		}
		out = append(out, row)
	}
	if hidden > 0 {
		out = append(out, o.Style.Note.Render(fmt.Sprintf("+%d more", hidden)))
	}
	return strings.Join(out, "\n"), nil
}
