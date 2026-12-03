// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

// Package dockerfile reads the images that a Dockerfile builds from, and
// every image that a build of it pulls.
//
// It resolves them as dockerfile2llb does, so a Dockerfile of one FROM line
// can carry an image for Dependabot to bump, and the code that uses it can
// embed the file and read the image back.
package dockerfile

import (
	"bytes"
	// go-digest can only parse a digest whose hash is linked in.
	_ "crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/distribution/reference"
	"github.com/moby/buildkit/frontend/dockerfile/instructions"
	"github.com/moby/buildkit/frontend/dockerfile/parser"
	"github.com/moby/buildkit/frontend/dockerfile/shell"
)

const scratch = "scratch"

// Option adjusts how Images and Pulls read a Dockerfile.
type Option func(*options)

type options struct {
	buildArgs map[string]string
}

// WithBuildArgs sets the values of the ARGs before the first FROM, as
// docker build --build-arg does. An ARG that isn't declared is ignored.
func WithBuildArgs(args map[string]string) Option {
	return func(o *options) { o.buildArgs = args }
}

// Images returns the images that the stages of dt build from, in order, as
// normalized references such as docker.io/library/alpine:latest. A stage
// from scratch or from an earlier stage has no image. An ARG before the
// first FROM expands to its default, unless WithBuildArgs sets it.
func Images(dt []byte, opts ...Option) ([]string, error) {
	refs, err := read(dt, false, opts)
	if err != nil {
		return nil, err
	}
	images := make([]string, 0, len(refs))
	for _, ref := range refs {
		image, err := normalize(ref)
		if err != nil {
			return nil, err
		}
		images = append(images, image)
	}
	return images, nil
}

// Pulls returns every image that a build of dt pulls, normalized as Images
// does, in order and without repeats: the frontend of its syntax directive,
// and each FROM, COPY --from and RUN --mount from= that isn't scratch or a
// stage. An image that doesn't parse is reported in the error, alongside the
// images that do.
func Pulls(dt []byte, opts ...Option) ([]string, error) {
	refs, err := read(dt, true, opts)
	if err != nil {
		return nil, err
	}
	var images []string
	var errs []error
	for _, ref := range refs {
		image, err := normalize(ref)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !slices.Contains(images, image) {
			images = append(images, image)
		}
	}
	return images, errors.Join(errs...)
}

func normalize(image string) (string, error) {
	ref, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return "", fmt.Errorf("parsing %q: %w", image, err)
	}
	return reference.TagNameOnly(ref).String(), nil
}

// read returns the images that the stages of dt build from, and with pulls,
// the rest of the images that a build of it pulls, as written.
func read(dt []byte, pulls bool, opts []Option) ([]string, error) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}

	res, err := parser.Parse(bytes.NewReader(dt))
	if err != nil {
		return nil, err
	}
	stages, metaArgs, err := instructions.Parse(res.AST, nil)
	if err != nil {
		return nil, err
	}

	lex := shell.NewLex(res.EscapeToken)
	globals := args{}
	for _, cmd := range metaArgs {
		for _, kv := range cmd.Args {
			if v, ok := o.buildArgs[kv.Key]; ok {
				globals[kv.Key] = v
				continue
			}
			if kv.Value == nil {
				continue
			}
			v, err := lex.ProcessWordWithMatches(*kv.Value, globals)
			if err != nil {
				return nil, fmt.Errorf("expanding ARG %s: %w", kv.Key, err)
			}
			globals[kv.Key] = v.Result
		}
	}

	var refs []string
	pull := func(ref string) {
		if ref != scratch {
			refs = append(refs, ref)
		}
	}
	if syntax, _, _, ok := parser.DetectSyntax(dt); ok && pulls {
		pull(syntax)
	}

	// Like dockerfile2llb, FROM sees only earlier stages and matches their
	// names case-sensitively, but COPY and RUN --mount see every stage.
	earlier := map[string]bool{}
	all := map[string]bool{}
	for _, st := range stages {
		if st.Name != "" {
			all[strings.ToLower(st.Name)] = true
		}
	}
	for _, st := range stages {
		base, err := lex.ProcessWordWithMatches(st.BaseName, globals)
		if err != nil {
			return nil, fmt.Errorf("expanding %s: %w", st.OrigCmd, err)
		}
		if base.Result == "" {
			return nil, fmt.Errorf("base name (%s) should not be blank", st.BaseName)
		}
		if !earlier[base.Result] {
			pull(base.Result)
		}
		if st.Name != "" {
			earlier[strings.ToLower(st.Name)] = true
		}
		if !pulls {
			continue
		}

		for _, cmd := range st.Commands {
			switch cmd := cmd.(type) {
			case *instructions.CopyCommand:
				if cmd.From == "" || all[strings.ToLower(cmd.From)] {
					continue
				}
				if _, err := strconv.Atoi(cmd.From); err != nil {
					pull(cmd.From)
				}
			case *instructions.RunCommand:
				for _, m := range instructions.GetMounts(cmd) {
					if m.From != "" && !all[strings.ToLower(m.From)] {
						pull(m.From)
					}
				}
			}
		}
	}
	return refs, nil
}

// Image returns the only image that dt builds from.
func Image(dt []byte) (string, error) {
	images, err := Images(dt)
	if err != nil {
		return "", err
	}
	if len(images) != 1 {
		return "", fmt.Errorf("want one image, got %d: %v", len(images), images)
	}
	return images[0], nil
}

// MustImage is like Image, but panics on an error. It's for a Dockerfile
// embedded with go:embed, where an error is a bug.
func MustImage(dt []byte) string {
	image, err := Image(dt)
	if err != nil {
		panic(err)
	}
	return image
}

type args map[string]string

func (a args) Get(key string) (string, bool) {
	v, ok := a[key]
	return v, ok
}

func (a args) Keys() []string {
	return slices.Sorted(maps.Keys(a))
}
