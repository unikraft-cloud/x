// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

// Package live shows a chart in a terminal and polls its data on a fixed
// schedule.
package live

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"unikraft.com/x/colors"
	"unikraft.com/x/termchart"
)

const (
	// defaultWidth is the width of the chart until the terminal gives its size.
	defaultWidth = 80

	// minLineHeight is the least height of a line chart and its title.
	minLineHeight = 9
)

var errorStyle = lipgloss.NewStyle().Foreground(colors.Error)

// Chart is a chart that polls update.
type Chart struct {
	// Interval is the time from the start of one poll to the start of the next.
	Interval time.Duration
	// Samples is the number of polls before the chart stops. Zero means no limit.
	Samples int
	// Kind is the type of the chart. A line chart takes half of the terminal.
	Kind termchart.Kind
	// Poll takes one sample outside the loop of the program. The loop calls the
	// returned func, which adds the sample and gives the error to show.
	Poll func(ctx context.Context) func() (fatal bool, err error)
	// Frame draws the chart in width by height cells. A zero height has no limit.
	Frame func(width, height int) (string, error)
}

// Run shows the chart on out until a quit key, the last sample, a fatal
// sample or the end of ctx. A fatal sample clears the chart.
func (c Chart) Run(ctx context.Context, out io.Writer) error {
	if c.Interval <= 0 {
		return errors.New("the interval must be above 0")
	}
	program := tea.NewProgram(&model{ctx: ctx, chart: c}, tea.WithOutput(out), tea.WithContext(ctx))
	_, err := program.Run()
	if errors.Is(err, tea.ErrInterrupted) || errors.Is(err, tea.ErrProgramKilled) {
		return nil
	}
	return err
}

type (
	tickMsg   struct{}
	sampleMsg struct{ add func() (bool, error) }
)

// model is the program of a chart. The ticks come on a fixed schedule, and a
// tick during a poll starts the next poll when the sample comes.
type model struct {
	ctx   context.Context
	chart Chart

	width, height int
	polling       bool
	// missed is set when a tick came during a poll.
	missed bool
	taken  int
	fatal  bool
	// err is why the last sample gave no values.
	err error
}

func (m *model) Init() tea.Cmd {
	m.polling = true
	return tea.Batch(m.pollCmd(), m.tickCmd())
}

func (m *model) tickCmd() tea.Cmd {
	return tea.Tick(m.chart.Interval, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m *model) pollCmd() tea.Cmd {
	return func() tea.Msg { return sampleMsg{add: m.chart.Poll(m.ctx)} }
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case sampleMsg:
		m.polling = false
		m.fatal, m.err = msg.add()
		m.taken++
		if m.fatal || (m.chart.Samples > 0 && m.taken >= m.chart.Samples) {
			return m, tea.Quit
		}
		if m.missed {
			m.missed = false
			m.polling = true
			return m, m.pollCmd()
		}
		return m, nil
	case tickMsg:
		if m.polling {
			m.missed = true
			return m, m.tickCmd()
		}
		m.polling = true
		return m, tea.Batch(m.pollCmd(), m.tickCmd())
	case tea.KeyPressMsg:
		if k := msg.Keystroke(); k == "ctrl+c" || k == "q" {
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *model) View() tea.View {
	if m.fatal {
		return tea.NewView("")
	}
	width := cmp.Or(m.width, defaultWidth)
	height := 0
	if m.height > 0 {
		// One row is for the status line, and a line chart takes half the rest.
		height = max(m.height-1, 1)
		if m.chart.Kind == termchart.KindLine {
			height = max(height/2, min(height, minLineHeight))
		}
	}
	frame, err := m.chart.Frame(width, height)
	if err != nil {
		return tea.NewView(m.status(width, err))
	}
	if m.height == 1 {
		return tea.NewView(m.status(width, m.err))
	}
	return tea.NewView(frame + "\n" + m.status(width, m.err))
}

// status is the line below the chart.
func (m *model) status(width int, err error) string {
	if err != nil {
		line := strings.Join(strings.FieldsFunc(ansi.Strip(err.Error()), unicode.IsControl), " ")
		return errorStyle.Render(ansi.Truncate("error: "+line, width, "…"))
	}
	return termchart.DefaultStyle.Note.Render(ansi.Truncate(fmt.Sprintf("every %s  ctrl+c to quit", m.chart.Interval), width, "…"))
}
