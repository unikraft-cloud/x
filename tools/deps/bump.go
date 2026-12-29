// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

// bump pins each other module of the workspace to the last commit to it in ref.
func (ws *workspace) bump(ctx context.Context, ref string) error {
	commits, err := ws.lastCommits(ref)
	if err != nil || len(commits) == 0 {
		return err
	}
	env := []string{"GOWORK=off"}
	for _, pin := range ws.pins() {
		if err := stream(ctx, ws.dir, env, "go", "get", pin.Mod.Path+"@"+commits[pin.Mod.Path]); err != nil {
			return err
		}
	}
	return stream(ctx, ws.dir, env, "go", "mod", "tidy")
}

// lastCommits maps the path of each pinned module to the last commit to its
// directory in ref.
func (ws *workspace) lastCommits(ref string) (map[string]string, error) {
	pins := ws.pins()
	if len(pins) == 0 {
		return nil, nil
	}
	repo, err := openRepo(ws.dir)
	if err != nil {
		return nil, err
	}
	from, err := repo.ResolveRevision(plumbing.Revision(ref))
	if err != nil {
		return nil, fmt.Errorf("resolving %s: %w", ref, err)
	}
	wt, err := repo.Worktree()
	if err != nil {
		return nil, err
	}
	commits := map[string]string{}
	for _, pin := range pins {
		rel, err := filepath.Rel(wt.Filesystem.Root(), ws.others[pin.Mod.Path])
		if err != nil {
			return nil, err
		}
		prefix := ""
		if rel != "." {
			prefix = filepath.ToSlash(rel) + "/"
		}
		// Like git log: in the default order, go-git matches the merge that
		// brought a change in before the change itself.
		iter, err := repo.Log(&git.LogOptions{
			From:       *from,
			Order:      git.LogOrderCommitterTime,
			PathFilter: func(path string) bool { return strings.HasPrefix(path, prefix) },
		})
		if err != nil {
			return nil, err
		}
		last, err := iter.Next()
		iter.Close()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("no commits to %s in %s", pin.Mod.Path, ref)
		}
		if err != nil {
			return nil, err
		}
		commits[pin.Mod.Path] = last.Hash.String()
	}
	return commits, nil
}
