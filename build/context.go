// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2027, Unikraft GmbH and The Unikraft CLI Authors.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package build

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	distref "github.com/distribution/reference"
	"github.com/moby/buildkit/frontend/dockerui"
	"github.com/moby/buildkit/util/gitutil"
)

// ResolveContextSource resolves a named context as a local directory, a Git
// LLB input, or a reference understood directly by the Dockerfile frontend.
func ResolveContextSource(source string) (Source, error) {
	if source == "" {
		return nil, fmt.Errorf("build context source is empty")
	}
	if strings.HasPrefix(source, "docker-image://") {
		if err := validateFrontendContextRef(source); err != nil {
			return nil, err
		}
		return FrontendSource{Ref: source}, nil
	}

	if gitutil.IsGitTransport(source) {
		// Validate explicit transport URLs before asking BuildKit to parse
		// them. SCP-style Git references have no :// separator.
		if strings.Contains(source, "://") {
			if err := validateContextURL(source); err != nil {
				return nil, err
			}
		}
		state, isGit, err := dockerui.DetectGitContext(source, nil)
		if isGit {
			if err != nil {
				return nil, fmt.Errorf("invalid Git build context: %w", err)
			}
			return StateSource{State: *state}, nil
		}
		// BuildKit also supports non-Git HTTP(S) references. Its Git
		// detector returns an error with isGit=false for these.
		if strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://") {
			return FrontendSource{Ref: source}, nil
		}
		return nil, fmt.Errorf("invalid Git build context")
	}
	if strings.Contains(source, "://") {
		return nil, fmt.Errorf("unsupported build context source scheme")
	}

	dir, err := filepath.Abs(source)
	if err != nil {
		return nil, fmt.Errorf("resolving context directory: %w", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("accessing context directory: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("build context %q is not a directory", source)
	}
	return LocalSource{Dir: dir}, nil
}

// validateFrontendContextRef permits only references that the frontend can
// resolve directly; local/session/input contexts must use their own types.
func validateFrontendContextRef(ref string) error {
	switch {
	case strings.HasPrefix(ref, "docker-image://"):
		if _, err := distref.ParseNormalizedNamed(strings.TrimPrefix(ref, "docker-image://")); err != nil {
			return fmt.Errorf("invalid Docker image context: %w", err)
		}
		return nil
	case strings.HasPrefix(ref, "http://"), strings.HasPrefix(ref, "https://"):
		return validateContextURL(ref)
	default:
		return fmt.Errorf("unsupported frontend build context reference")
	}
}

func validateContextURL(ref string) error {
	u, err := url.Parse(ref)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid build context URL")
	}
	return nil
}
