// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsDockerfile(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		"Dockerfile":              true,
		"dockerfile":              true,
		"containerfile":           true,
		"containerfile.go":        false,
		"Dockerfile.dev":          true,
		"registry.Dockerfile":     true,
		"registry.dockerfile":     true,
		"Containerfile":           true,
		"base.Containerfile":      true,
		"Dockerfile.dockerignore": false,
		"dockerfile.go":           false,
		"dockerfile_test.go":      false,
		"Dockerfiles":             false,
		"README.md":               false,
	} {
		assert.Equal(t, want, isDockerfile(name), name)
	}
}

func TestCollect(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, p := range []string{
		"Dockerfile",
		"a/b/x.Dockerfile",
		"a/main.go",
		"ignored/Dockerfile",
		".git/Dockerfile",
	} {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, filepath.Dir(p)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, p), nil, 0o644))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("ignored/\n"), 0o644))

	got, err := collect(t.Context(), []string{dir}, true)
	require.NoError(t, err)
	assert.Equal(t, []string{
		filepath.Join(dir, "Dockerfile"),
		filepath.Join(dir, "a/b/x.Dockerfile"),
	}, got)

	got, err = collect(t.Context(), []string{dir}, false)
	require.NoError(t, err)
	assert.Equal(t, []string{
		filepath.Join(dir, "Dockerfile"),
		filepath.Join(dir, "a/b/x.Dockerfile"),
		filepath.Join(dir, "ignored/Dockerfile"),
	}, got)
}

func TestCollectSubdirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for p, dt := range map[string]string{
		".git/info/exclude":       "excluded/\n",
		".gitignore":              "ignored/\n/sub/top.Dockerfile\n",
		"sub/.gitignore":          "nested.Dockerfile\n",
		"sub/Dockerfile":          "",
		"sub/top.Dockerfile":      "",
		"sub/a/nested.Dockerfile": "",
		"sub/a/top.Dockerfile":    "",
		"sub/ignored/Dockerfile":  "",
		"sub/excluded/Dockerfile": "",
		"nested.Dockerfile":       "",
	} {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, filepath.Dir(p)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, p), []byte(dt), 0o644))
	}

	got, err := collect(t.Context(), []string{filepath.Join(dir, "sub")}, true)
	require.NoError(t, err)
	assert.Equal(t, []string{
		filepath.Join(dir, "sub/Dockerfile"),
		filepath.Join(dir, "sub/a/top.Dockerfile"),
	}, got)
}

func TestCollectWorktree(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for p, dt := range map[string]string{
		"main/.git/info/exclude":           "excluded/\n",
		"main/.git/worktrees/wt/commondir": "../..\n",
		"wt/.git":                          "gitdir: ../main/.git/worktrees/wt\n",
		"wt/Dockerfile":                    "",
		"wt/excluded/Dockerfile":           "",
	} {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, filepath.Dir(p)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, p), []byte(dt), 0o644))
	}

	got, err := collect(t.Context(), []string{filepath.Join(dir, "wt")}, true)
	require.NoError(t, err)
	assert.Equal(t, []string{filepath.Join(dir, "wt/Dockerfile")}, got)
}

func TestCollectCanceled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := collect(ctx, []string{t.TempDir()}, false)
	require.ErrorIs(t, err, context.Canceled)
}
