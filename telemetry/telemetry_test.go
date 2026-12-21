// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package telemetry

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
)

func TestNewResourceServiceInstanceID(t *testing.T) {
	hostname, err := os.Hostname()
	require.NoError(t, err)

	tests := []struct {
		name  string
		attrs string
		want  string
	}{
		{name: "defaults to the hostname", want: hostname},
		{name: "env overrides the hostname", attrs: "service.instance.id=pod-a", want: "pod-a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("OTEL_RESOURCE_ATTRIBUTES", tt.attrs)

			res, err := newResource(t.Context())
			require.NoError(t, err)

			got, ok := res.Set().Value(semconv.ServiceInstanceIDKey)
			require.True(t, ok)
			assert.Equal(t, tt.want, got.AsString())
		})
	}
}
