// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package live

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"unikraft.com/x/series"
	"unikraft.com/x/termchart"
)

func TestPollsOnAFixedSchedule(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		polls := 0
		count := func() int {
			mu.Lock()
			defer mu.Unlock()
			return polls
		}
		m := &model{ctx: t.Context(), chart: Chart{Interval: time.Second, Samples: 3, Poll: func(context.Context) func() (bool, error) {
			mu.Lock()
			defer mu.Unlock()
			polls++
			return func() (bool, error) { return false, nil }
		}}}
		start := time.Now()

		msgs := runCmds(m.Init())
		require.Len(t, msgs, 2, "the first poll and the first tick")

		// A tick during a poll only arms the next tick.
		_, cmd := m.Update(tickMsg{})
		assert.Equal(t, []tea.Msg{tickMsg{}}, runCmds(cmd))
		assert.Equal(t, 1, count(), "one poll at a time")

		// The sample after a missed tick starts the next poll at once.
		_, cmd = m.Update(msgs[0])
		msgs = runCmds(cmd)
		assert.IsType(t, sampleMsg{}, msgs[0])
		assert.Equal(t, 2, count())

		// Without a missed tick, the sample starts nothing and the tick does.
		_, cmd = m.Update(msgs[0])
		assert.Nil(t, cmd)
		_, cmd = m.Update(tickMsg{})
		msgs = runCmds(cmd)
		assert.Len(t, msgs, 2)
		assert.Equal(t, 3, count())
		assert.Equal(t, 3*time.Second, time.Since(start), "the ticks are one interval apart")

		_, cmd = m.Update(msgs[0])
		assert.Equal(t, tea.QuitMsg{}, cmd(), "the chart stops after the samples")
	})
}

func TestLineTakesHalfTheTerminal(t *testing.T) {
	t.Parallel()
	frame := func(_, height int) (string, error) { return strings.Repeat("\n", height-1), nil }
	m := &model{chart: Chart{Kind: termchart.KindLine, Interval: time.Second, Frame: frame}, width: 80}
	for _, tt := range []struct{ height, want int }{{41, 21}, {13, 10}} {
		m.height = tt.height
		assert.Equal(t, tt.want, strings.Count(m.View().Content, "\n")+1, "a terminal of %d rows", tt.height)
	}
	ss := []termchart.Series{{Name: "a", Points: []series.Point{{T: time.Unix(0, 0), V: 1, OK: true}}}}
	m.height = 13
	m.chart.Frame = func(width, height int) (string, error) {
		return termchart.Render(ss, termchart.Options{Title: "t", Width: width, Height: height, Interval: time.Second})
	}
	assert.NotContains(t, m.View().Content, "too small", "a titled line chart fits in the least height")
}

func TestStopsOnAFatalSample(t *testing.T) {
	t.Parallel()
	m := &model{chart: Chart{Interval: time.Second}, width: 80, height: 20}
	_, cmd := m.Update(sampleMsg{add: func() (bool, error) { return true, errors.New("state is not a number") }})
	require.NotNil(t, cmd)
	assert.Equal(t, tea.QuitMsg{}, cmd(), "a fatal sample stops the chart")
	assert.Empty(t, m.View().Content, "the caller shows the error after Run")
}

// runCmds runs a command and the commands of a batch, and returns their
// messages.
func runCmds(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		return []tea.Msg{msg}
	}
	msgs := make([]tea.Msg, len(batch))
	var wg sync.WaitGroup
	for i, c := range batch {
		wg.Go(func() { msgs[i] = c() })
	}
	wg.Wait()
	return msgs
}
