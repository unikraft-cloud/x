// SPDX-License-Identifier: Apache-2.0
// Copyright (c) 2027, The buildx authors.
// Licensed under the Apache License, Version 2.0 (the "License").
// You may not use this file except in compliance with the License.

package buildflags

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseContextNames(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values []string
		want   map[string]string
		err    string
	}{
		{name: "empty"},
		{name: "local", values: []string{"shared=./shared"}, want: map[string]string{"shared": "./shared"}},
		{
			name:   "normalized and tagged names",
			values: []string{"docker.io/library/alpine:latest=docker-image://alpine:latest", "ghcr.io/acme/base:v1=./base"},
			want:   map[string]string{"alpine": "docker-image://alpine:latest", "ghcr.io/acme/base:v1": "./base"},
		},
		{
			name:   "equals in source",
			values: []string{"shared=https://example.com/repo.git?branch=main&subdir=src"},
			want:   map[string]string{"shared": "https://example.com/repo.git?branch=main&subdir=src"},
		},
		{name: "missing equals", values: []string{"shared"}, err: "expected name=value"},
		{name: "empty flag", values: []string{""}, err: "expected name=value"},
		{name: "empty name", values: []string{"=./shared"}, err: "expected name=value"},
		{name: "empty source", values: []string{"shared="}, err: "expected name=value"},
		{name: "invalid name", values: []string{"UpperCase=./shared"}, err: "invalid context name"},
		{name: "duplicate", values: []string{"shared=./one", "shared=./two"}, err: "duplicate context"},
		{name: "normalized duplicate", values: []string{"alpine=./one", "docker.io/library/alpine:latest=./two"}, err: "duplicate context"},
		{name: "reserved context", values: []string{"context=./one"}, err: "invalid context name"},
		{name: "reserved dockerfile", values: []string{"dockerfile:latest=./one"}, err: "invalid context name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseContextNames(tc.values)
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}
