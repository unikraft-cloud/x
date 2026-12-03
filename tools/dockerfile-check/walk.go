// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-git/go-billy/v5/osfs"
	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
)

// isDockerfile reports whether name follows a Dockerfile naming convention:
// Dockerfile, dockerfile, Dockerfile.<x> or <x>.Dockerfile, or the same for
// Containerfile and containerfile.
func isDockerfile(name string) bool {
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".dockerignore") {
		return false
	}
	for _, base := range []string{"Dockerfile", "Containerfile"} {
		// The prefix is case-sensitive, so that dockerfile.go isn't one.
		if name == base || name == strings.ToLower(base) || strings.HasPrefix(name, base+".") ||
			strings.HasSuffix(lower, "."+strings.ToLower(base)) {
			return true
		}
	}
	return false
}

// collect returns the Dockerfiles in paths, sorted. A file named in paths is
// returned as is, and a directory is walked for files that isDockerfile.
func collect(ctx context.Context, paths []string, gitignored bool) ([]string, error) {
	var out []string
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			out = append(out, p)
			continue
		}

		var ig *ignorer
		if gitignored {
			ig, err = newIgnorer(p)
			if err != nil {
				return nil, err
			}
		}

		err = filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if d.IsDir() {
				if path == p {
					return ig.read(path)
				}
				if d.Name() == ".git" {
					return filepath.SkipDir
				}
				ignored, err := ig.ignored(path, true)
				if err != nil {
					return err
				}
				if ignored {
					return filepath.SkipDir
				}
				return ig.read(path)
			}
			if !isDockerfile(d.Name()) {
				return nil
			}
			ignored, err := ig.ignored(path, false)
			if err != nil || ignored {
				return err
			}
			out = append(out, path)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// ignorer matches paths against the gitignore patterns that git would apply
// to them: the system and global excludes, .git/info/exclude, and every
// .gitignore from the root of the repository down. A nil ignorer ignores
// nothing.
type ignorer struct {
	root     string
	patterns []gitignore.Pattern
}

// newIgnorer returns an ignorer for walking dir, with the patterns of every
// directory above it in its repository. The walk adds the rest with read.
func newIgnorer(dir string) (*ignorer, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	ig := &ignorer{root: repoRoot(abs)}

	rootfs := osfs.New("/")
	system, err := gitignore.LoadSystemPatterns(rootfs)
	if err != nil {
		return nil, fmt.Errorf("reading system gitignore patterns: %w", err)
	}
	global, err := gitignore.LoadGlobalPatterns(rootfs)
	if err != nil {
		return nil, fmt.Errorf("reading global gitignore patterns: %w", err)
	}
	ig.patterns = append(system, global...)
	if err := ig.readFile(filepath.Join(commonDir(ig.root), "info", "exclude"), nil); err != nil {
		return nil, err
	}

	rel, err := filepath.Rel(ig.root, abs)
	if err != nil {
		return nil, err
	}
	if rel == "." {
		return ig, nil
	}
	parent := ig.root
	for _, name := range strings.Split(filepath.ToSlash(rel), "/") {
		if err := ig.read(parent); err != nil {
			return nil, err
		}
		parent = filepath.Join(parent, name)
	}
	return ig, nil
}

// repoRoot returns the closest directory at or above dir with a .git, or dir
// if there is none.
func repoRoot(dir string) string {
	for d := dir; ; {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return dir
		}
		d = parent
	}
}

// commonDir returns the git directory of the repository at root that holds
// info/exclude, following the .git file of a worktree or submodule.
func commonDir(root string) string {
	dir := filepath.Join(root, ".git")
	if dt, err := os.ReadFile(dir); err == nil {
		if gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(dt)), "gitdir: "); ok {
			dir = resolve(root, gitdir)
		}
	}
	if dt, err := os.ReadFile(filepath.Join(dir, "commondir")); err == nil {
		dir = resolve(dir, strings.TrimSpace(string(dt)))
	}
	return dir
}

func resolve(base, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(base, path)
}

func (ig *ignorer) read(dir string) error {
	if ig == nil {
		return nil
	}
	domain, err := ig.split(dir)
	if err != nil {
		return err
	}
	return ig.readFile(filepath.Join(dir, ".gitignore"), domain)
}

func (ig *ignorer) readFile(name string, domain []string) error {
	f, err := os.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "#") && strings.TrimSpace(line) != "" {
			ig.patterns = append(ig.patterns, gitignore.ParsePattern(line, domain))
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("reading %s: %w", name, err)
	}
	return nil
}

func (ig *ignorer) ignored(path string, isDir bool) (bool, error) {
	if ig == nil {
		return false, nil
	}
	parts, err := ig.split(path)
	if err != nil {
		return false, err
	}
	return gitignore.NewMatcher(ig.patterns).Match(parts, isDir), nil
}

// split returns the path components of path below the root.
func (ig *ignorer) split(path string) ([]string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(ig.root, abs)
	if err != nil {
		return nil, err
	}
	if rel == "." {
		return nil, nil
	}
	return strings.Split(filepath.ToSlash(rel), "/"), nil
}
