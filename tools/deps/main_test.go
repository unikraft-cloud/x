// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/mod/modfile"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

var clock = time.Unix(1_700_000_000, 0)

func signature() *object.Signature {
	clock = clock.Add(time.Minute)
	return &object.Signature{Name: "test", Email: "test@example.com", When: clock}
}

// commit commits every change in the worktree of dir.
func commit(t *testing.T, dir, msg string) string {
	t.Helper()
	r, err := git.PlainOpen(dir)
	require.NoError(t, err)
	wt, err := r.Worktree()
	require.NoError(t, err)
	require.NoError(t, wt.AddWithOptions(&git.AddOptions{All: true}))
	hash, err := wt.Commit(msg, &git.CommitOptions{Author: signature()})
	require.NoError(t, err)
	return hash.String()
}

// repo makes a workspace of example.com/a and example.com/b, where b pins a
// at the pseudo-version that pin returns, given the commit that added a.
func repo(t *testing.T, pin func(commit string) string) string {
	t.Helper()
	dir := t.TempDir()
	_, err := git.PlainInit(dir, false)
	require.NoError(t, err)
	write(t, filepath.Join(dir, "go.work"), "go 1.27\n\nuse (\n\t./a\n\t./b\n)\n")
	write(t, filepath.Join(dir, "a", "go.mod"), "module example.com/a\n\ngo 1.27\n")
	write(t, filepath.Join(dir, "a", "a.go"), "package a\n")
	a := commit(t, dir, "a")[:12]

	write(t, filepath.Join(dir, "b", "go.mod"), "module example.com/b\n\ngo 1.27\n\nrequire example.com/a "+pin(a)+"\n\nreplace example.com/a => ../a\n")
	write(t, filepath.Join(dir, "b", "b.go"), "package b\n\nimport _ \"example.com/a\"\n")
	commit(t, dir, "b")
	t.Setenv("GOWORK", filepath.Join(dir, "go.work"))
	return dir
}

func TestLoadWorkspace(t *testing.T) {
	dir := repo(t, func(commit string) string { return "v0.0.0-20260101000000-" + commit })

	ws, err := loadWorkspace(t.Context(), filepath.Join(dir, "b"))
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"example.com/a": filepath.Join(dir, "a")}, ws.others)
	require.Len(t, ws.pins(), 1)
	assert.Equal(t, "example.com/a", ws.pins()[0].Mod.Path)
}

func TestCheckHistory(t *testing.T) {
	t.Run("a pin on a commit in the history passes", func(t *testing.T) {
		dir := repo(t, func(commit string) string { return "v0.0.0-20260101000000-" + commit })
		ws, err := loadWorkspace(t.Context(), filepath.Join(dir, "b"))
		require.NoError(t, err)
		assert.NoError(t, ws.checkHistory())
	})

	t.Run("a pin on a commit not in the history fails", func(t *testing.T) {
		dir := repo(t, func(string) string { return "v0.0.0-20260101000000-0123456789ab" })
		ws, err := loadWorkspace(t.Context(), filepath.Join(dir, "b"))
		require.NoError(t, err)
		assert.ErrorContains(t, ws.checkHistory(), "example.com/b requires example.com/a v0.0.0-20260101000000-0123456789ab, which is not in the history of HEAD")
	})

	t.Run("the placeholder version fails", func(t *testing.T) {
		dir := repo(t, func(string) string { return "v0.0.0-00010101000000-000000000000" })
		ws, err := loadWorkspace(t.Context(), filepath.Join(dir, "b"))
		require.NoError(t, err)
		assert.ErrorContains(t, ws.checkHistory(), "not in the history of HEAD")
	})

	t.Run("a tagged version is not checked", func(t *testing.T) {
		dir := repo(t, func(string) string { return "v1.2.3" })
		ws, err := loadWorkspace(t.Context(), filepath.Join(dir, "b"))
		require.NoError(t, err)
		assert.NoError(t, ws.checkHistory())
	})
}

func TestCheckHistoryShallow(t *testing.T) {
	dir := repo(t, func(commit string) string { return "v0.0.0-20260101000000-" + commit })
	clone := t.TempDir()
	_, err := git.PlainClone(clone, false, &git.CloneOptions{URL: dir, Depth: 1})
	require.NoError(t, err)
	t.Setenv("GOWORK", filepath.Join(clone, "go.work"))

	ws, err := loadWorkspace(t.Context(), filepath.Join(clone, "b"))
	require.NoError(t, err)
	assert.ErrorContains(t, ws.checkHistory(), "needs the whole git history")
}

func TestIsolate(t *testing.T) {
	dir := repo(t, func(commit string) string { return "v0.0.0-20260101000000-" + commit })
	ws, err := loadWorkspace(t.Context(), filepath.Join(dir, "b"))
	require.NoError(t, err)

	out := filepath.Join(t.TempDir(), "out")
	require.NoError(t, ws.isolate(out))
	data, err := os.ReadFile(filepath.Join(out, "go.mod"))
	require.NoError(t, err)
	assert.NotContains(t, string(data), "replace")
	assert.FileExists(t, filepath.Join(out, "go.sum"))
}

func TestImporterModFile(t *testing.T) {
	file, err := modfile.Parse("go.mod", []byte(`module example.com/b

go 1.27

require (
	example.com/a v0.0.0-20260101000000-0123456789ab
	example.com/c v1.0.0
)

replace example.com/a => ../a

replace example.com/c v1.0.0 => ./c

replace example.com/d => example.com/fork v1.0.0
`), nil)
	require.NoError(t, err)
	data, err := importerModFile(file)
	require.NoError(t, err)

	file, err = modfile.Parse("go.mod", data, nil)
	require.NoError(t, err)
	require.Len(t, file.Replace, 1)
	assert.Equal(t, "example.com/d", file.Replace[0].Old.Path)
	assert.Len(t, file.Require, 2)
}

func TestLastCommits(t *testing.T) {
	t.Run("the last commit to the module, not to the repo", func(t *testing.T) {
		dir := repo(t, func(string) string { return "v0.0.0-20260101000000-0123456789ab" })
		write(t, filepath.Join(dir, "a", "a.go"), "package a\n\nconst A = 1\n")
		a := commit(t, dir, "a again")
		write(t, filepath.Join(dir, "b", "b.go"), "package b\n\nimport _ \"example.com/a\"\n\nconst B = 1\n")
		commit(t, dir, "b again")

		ws, err := loadWorkspace(t.Context(), filepath.Join(dir, "b"))
		require.NoError(t, err)
		commits, err := ws.lastCommits("HEAD")
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"example.com/a": a}, commits)
	})

	t.Run("the change, not the merge that brought it in", func(t *testing.T) {
		dir := repo(t, func(string) string { return "v0.0.0-20260101000000-0123456789ab" })
		r, err := git.PlainOpen(dir)
		require.NoError(t, err)
		base, err := r.Head()
		require.NoError(t, err)
		write(t, filepath.Join(dir, "a", "a.go"), "package a\n\nconst A = 1\n")
		a := commit(t, dir, "a again")
		wt, err := r.Worktree()
		require.NoError(t, err)
		_, err = wt.Commit("merge", &git.CommitOptions{
			Author:            signature(),
			Parents:           []plumbing.Hash{base.Hash(), plumbing.NewHash(a)},
			AllowEmptyCommits: true,
		})
		require.NoError(t, err)

		ws, err := loadWorkspace(t.Context(), filepath.Join(dir, "b"))
		require.NoError(t, err)
		commits, err := ws.lastCommits("HEAD")
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"example.com/a": a}, commits)
	})
}
