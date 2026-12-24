// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package examples_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"unikraft.com/x/tools/openapi-gen/examples/server"
)

func TestNullableRequiredField(t *testing.T) {
	t.Parallel()

	state := server.WidgetState("broken")
	reason := server.WidgetStatusReason("worn")
	at := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name   string
		status server.WidgetStatus
		want   string
	}{
		{
			name:   "nil is null",
			status: server.WidgetStatus{Note: "ok"},
			want:   `{"state":null,"reason":null,"broken_at":null,"note":"ok"}`,
		},
		{
			name:   "set is a value",
			status: server.WidgetStatus{State: &state, Reason: &reason, BrokenAt: &at, Note: "", FixedAt: &at},
			want:   `{"state":"broken","reason":"worn","broken_at":"2026-12-16T10:00:00Z","note":"","fixed_at":"2026-12-16T10:00:00Z"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			out, err := json.Marshal(tt.status)
			require.NoError(t, err)
			assert.JSONEq(t, tt.want, string(out))

			var back server.WidgetStatus
			require.NoError(t, json.Unmarshal(out, &back))
			assert.Equal(t, tt.status.State, back.State)
			assert.Equal(t, tt.status.Reason, back.Reason)
			assert.Equal(t, tt.status.BrokenAt, back.BrokenAt)
		})
	}
}
