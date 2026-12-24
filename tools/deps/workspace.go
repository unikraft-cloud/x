// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v5"
	"golang.org/x/mod/modfile"
)

// workspace is a module, and the other modules of its workspace.
type workspace struct {
	dir  string
	file *modfile.File
	// others maps the path of each other module of the workspace to its directory.
	others map[string]string
}

func loadWorkspace(ctx context.Context, dir string) (*workspace, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "go.mod")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	file, err := modfile.Parse(path, data, nil)
	if err != nil {
		return nil, err
	}
	ws := &workspace{dir: dir, file: file, others: map[string]string{}}

	cmd := exec.CommandContext(ctx, "go", "env", "GOWORK")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go env GOWORK: %w", err)
	}
	gowork := strings.TrimSpace(string(out))
	if gowork == "" || gowork == "off" {
		return ws, nil
	}
	data, err = os.ReadFile(gowork)
	if err != nil {
		return nil, err
	}
	work, err := modfile.ParseWork(gowork, data, nil)
	if err != nil {
		return nil, err
	}
	for _, use := range work.Use {
		other := use.Path
		if !filepath.IsAbs(other) {
			other = filepath.Join(filepath.Dir(gowork), other)
		}
		data, err := os.ReadFile(filepath.Join(other, "go.mod"))
		if err != nil {
			return nil, err
		}
		if path := modfile.ModulePath(data); path != file.Module.Mod.Path {
			ws.others[path] = other
		}
	}
	return ws, nil
}

// pins are the requires on the other modules of the workspace.
func (ws *workspace) pins() []*modfile.Require {
	var pins []*modfile.Require
	for _, req := range ws.file.Require {
		if _, ok := ws.others[req.Mod.Path]; ok {
			pins = append(pins, req)
		}
	}
	return pins
}

func openRepo(dir string) (*git.Repository, error) {
	return git.PlainOpenWithOptions(dir, &git.PlainOpenOptions{DetectDotGit: true, EnableDotGitCommonDir: true})
}

// exitError is a command that failed after printing why.
type exitError struct{ err error }

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }

// stream runs a command with its output on ours.
func stream(ctx context.Context, dir string, env []string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return &exitError{fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)}
	}
	return nil
}
