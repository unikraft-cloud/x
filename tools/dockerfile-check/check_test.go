// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const digest = "sha256:82f6ff4a7f982960c8aa51617fea3aabc485df6e55cce80d22deb1de36f1bc3c"

func TestUnpinned(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		dockerfile string
		allow      []string
		buildArgs  map[string]string
		want       []string
	}{
		{
			name:       "tag and digest",
			dockerfile: "FROM registry:3.1.2@" + digest + "\n",
		},
		{
			name:       "tag only",
			dockerfile: "FROM registry:3.1.2\n",
			want:       []string{"docker.io/library/registry:3.1.2"},
		},
		{
			name:       "digest only",
			dockerfile: "FROM ghcr.io/acme/base@" + digest + "\n",
			want:       []string{"ghcr.io/acme/base@" + digest},
		},
		{
			name:       "neither",
			dockerfile: "FROM busybox\n",
			want:       []string{"docker.io/library/busybox:latest"},
		},
		{
			name:       "repeated",
			dockerfile: "FROM busybox\nFROM busybox\nCOPY --from=busybox / /\n",
			want:       []string{"docker.io/library/busybox:latest"},
		},
		{
			name:       "scratch and earlier stage",
			dockerfile: "FROM golang:1.27.4@" + digest + " AS build\nFROM build\nFROM scratch\n",
		},
		{
			name:       "meta arg",
			dockerfile: "ARG IMAGE=alpine:3.22\nFROM $IMAGE\n",
			want:       []string{"docker.io/library/alpine:3.22"},
		},
		{
			name:       "build arg",
			dockerfile: "ARG IMAGE=alpine:3.22\nFROM $IMAGE\n",
			buildArgs:  map[string]string{"IMAGE": "alpine:3.22@" + digest},
		},
		{
			name:       "build arg without default",
			dockerfile: "ARG IMAGE\nFROM $IMAGE\n",
			buildArgs:  map[string]string{"IMAGE": "alpine:3.22"},
			want:       []string{"docker.io/library/alpine:3.22"},
		},
		{
			name:       "build arg not declared",
			dockerfile: "FROM alpine:3.22@" + digest + "\n",
			buildArgs:  map[string]string{"IMAGE": "alpine:3.22"},
		},
		{
			name: "copy from",
			dockerfile: "FROM alpine:3.22@" + digest + " AS Base\n" +
				"COPY --from=busybox:1 /bin/sh /sh\n" +
				"COPY --from=base / /\n" +
				"COPY --from=0 / /\n" +
				"COPY --from=scratch / /\n",
			want: []string{"docker.io/library/busybox:1"},
		},
		{
			name: "copy from later stage",
			dockerfile: "FROM alpine:3.22@" + digest + "\n" +
				"COPY --from=later / /\n" +
				"FROM alpine:3.22@" + digest + " AS later\n",
		},
		{
			name: "mount from",
			dockerfile: "FROM alpine:3.22@" + digest + " AS base\n" +
				"RUN --mount=type=bind,from=golang:1.27,target=/g --mount=from=BASE,target=/b --mount=type=cache,target=/c true\n",
			want: []string{"docker.io/library/golang:1.27"},
		},
		{
			name:       "syntax",
			dockerfile: "# syntax=docker/dockerfile:1\nFROM alpine:3.22@" + digest + "\n",
			want:       []string{"docker.io/docker/dockerfile:1"},
		},
		{
			name:       "pinned syntax",
			dockerfile: "# syntax=docker/dockerfile:1@" + digest + "\nFROM alpine:3.22@" + digest + "\n",
		},
		{
			name:       "allowed namespace",
			dockerfile: "FROM ghcr.io/acme/base:1\nFROM ghcr.io/acme-evil/base:1\nFROM ghcr.io/other/base:1\n",
			allow:      []string{"ghcr.io/acme"},
			want:       []string{"ghcr.io/acme-evil/base:1", "ghcr.io/other/base:1"},
		},
		{
			name:       "allowed namespace with slash",
			dockerfile: "FROM ghcr.io/acme/base:1\nFROM ghcr.io/acme-evil/base:1\n",
			allow:      []string{"ghcr.io/acme/"},
			want:       []string{"ghcr.io/acme-evil/base:1"},
		},
		{
			name:       "allowed repository",
			dockerfile: "FROM ghcr.io/acme/base:1\nFROM ghcr.io/acme/base-evil:1\n",
			allow:      []string{"ghcr.io/acme/base"},
			want:       []string{"ghcr.io/acme/base-evil:1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := unpinned([]byte(tt.dockerfile), tt.allow, tt.buildArgs)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestUnpinnedError(t *testing.T) {
	t.Parallel()
	_, err := unpinned([]byte("ARG IMAGE\nFROM $IMAGE\n"), nil, nil)
	require.Error(t, err)
}

func TestUnpinnedBadImage(t *testing.T) {
	t.Parallel()
	got, err := unpinned([]byte("FROM Alpine:3\nFROM busybox:1\n"), nil, nil)
	require.ErrorContains(t, err, `"Alpine:3"`)
	assert.Equal(t, []string{"docker.io/library/busybox:1"}, got)
}
