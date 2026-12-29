// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package termchart

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"unikraft.com/x/series"
)

// defaultBuckets is the number of buckets of a histogram of numbers.
const defaultBuckets = 10

// histogram counts the newest values of the series: one bar for each text
// value, or for each bucket of numbers.
func histogram(ss []Series, o Options) (string, error) {
	var texts []string
	var nums []float64
	var unit *series.Unit
	missing := 0
	for _, s := range ss {
		p, ok := newest(s)
		switch {
		case !ok:
			missing++
		case p.Text != "":
			texts = append(texts, clean(p.Text))
		case p.Bool:
			texts = append(texts, strconv.FormatBool(p.V != 0))
		default:
			if unit != nil && *unit != p.Unit {
				return "", fmt.Errorf("a histogram needs one unit, got %s and %s", *unit, p.Unit)
			}
			unit = &p.Unit
			nums = append(nums, p.V)
		}
	}
	if len(texts) > 0 && len(nums) > 0 {
		return "", fmt.Errorf("a histogram needs only numbers or only text")
	}

	var rows []barRow
	if len(texts) > 0 {
		counts := map[string]int{}
		for _, t := range texts {
			counts[t]++
		}
		for _, t := range slices.SortedFunc(maps.Keys(counts), func(a, b string) int {
			return cmp.Or(cmp.Compare(counts[b], counts[a]), cmp.Compare(a, b))
		}) {
			rows = append(rows, barRow{label: t, v: float64(counts[t])})
		}
	} else if len(nums) > 0 {
		n := o.Buckets
		if n < 1 {
			n = defaultBuckets
		}
		if missing > 0 {
			n = min(n, rowBudget(o)-1)
		}
		rows = buckets(nums, *unit, max(min(n, rowBudget(o)), 1))
	}
	top := 0.0
	for _, r := range rows {
		top = max(top, r.v)
	}
	for i := range rows {
		rows[i].text, rows[i].scale, rows[i].style = strconv.Itoa(int(rows[i].v)), top, o.Style.lineStyle(0)
	}
	var notes []string
	if missing > 0 {
		notes = append(notes, o.Style.Note.Render(fmt.Sprintf("%d without a value", missing)))
	}
	return drawBars(rows, notes, o), nil
}

// buckets counts nums in n buckets of equal width from the smallest to the
// largest. It halves n until the labels of the buckets differ.
func buckets(nums []float64, unit series.Unit, n int) []barRow {
	lo, hi := slices.Min(nums), slices.Max(nums)
	if lo == hi {
		return []barRow{{label: unit.Format(lo), v: float64(len(nums))}}
	}
	for ; ; n /= 2 {
		width := (hi - lo) / float64(n)
		rows := make([]barRow, n)
		seen := map[string]bool{}
		for i := range rows {
			rows[i].label = unit.Format(lo+float64(i)*width) + "–" + unit.Format(lo+float64(i+1)*width)
			seen[rows[i].label] = true
		}
		if len(seen) < n && n > 1 {
			continue
		}
		for _, v := range nums {
			rows[min(max(int((v-lo)/width), 0), n-1)].v++
		}
		return rows
	}
}
