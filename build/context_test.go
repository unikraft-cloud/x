// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2027, Unikraft GmbH and The Unikraft CLI Authors.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package build

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResolveContextSource(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	require.NoError(t, os.WriteFile(file, nil, 0o644))

	t.Run("local", func(t *testing.T) {
		got, err := ResolveContextSource(dir)
		require.NoError(t, err)
		require.Equal(t, LocalSource{Dir: dir}, got)
	})
	for _, ref := range []string{
		"docker-image://busybox:latest",
		"docker-image://scratch",
		"https://example.com/archive.tar.gz",
	} {
		t.Run(ref, func(t *testing.T) {
			got, err := ResolveContextSource(ref)
			require.NoError(t, err)
			require.Equal(t, FrontendSource{Ref: ref}, got)
		})
	}
	for _, ref := range []string{
		"https://example.com/org/repo.git#main:src",
		"https://example.com/org/repo.git?branch=main&subdir=src",
		"git://example.com/org/repo.git",
		"ssh://git@example.com/org/repo.git#main",
		"git@example.com:org/repo.git#main",
	} {
		t.Run(ref, func(t *testing.T) {
			got, err := ResolveContextSource(ref)
			require.NoError(t, err)
			require.IsType(t, StateSource{}, got)
			// Marshaling the Git LLB doesn't fetch the repository.
			_, err = got.(StateSource).State.Marshal(t.Context())
			require.NoError(t, err)
		})
	}
	for _, tc := range []struct {
		ref string
		err string
	}{
		{"", "source is empty"},
		{file, "not a directory"},
		{filepath.Join(dir, "missing"), "accessing context directory"},
		{"docker-image://", "invalid Docker image"},
		{"ssh://", "invalid build context URL"},
		{"http://", "invalid build context URL"},
		{"ftp://example.com/a", "unsupported build context"},
	} {
		t.Run(tc.ref, func(t *testing.T) {
			_, err := ResolveContextSource(tc.ref)
			require.ErrorContains(t, err, tc.err)
		})
	}
}
