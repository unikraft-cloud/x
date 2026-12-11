// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package main

import (
	"errors"
	"slices"
	"strings"

	"github.com/distribution/reference"

	"unikraft.com/x/dockerfile"
)

// unpinned returns the images that dt pulls without both a tag and a digest,
// other than those in a repository or namespace in allow. An image that
// doesn't parse is reported in the error, and the rest are still checked.
func unpinned(dt []byte, allow []string, buildArgs map[string]string) ([]string, error) {
	images, err := dockerfile.Pulls(dt, dockerfile.WithBuildArgs(buildArgs))
	errs := []error{err}
	var out []string
	for _, image := range images {
		if allowed(image, allow) {
			continue
		}
		ref, err := reference.ParseNormalizedNamed(image)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		_, tagged := ref.(reference.Tagged)
		_, digested := ref.(reference.Digested)
		if !tagged || !digested {
			out = append(out, image)
		}
	}
	return out, errors.Join(errs...)
}

// allowed reports whether image is in a repository or namespace in allow.
func allowed(image string, allow []string) bool {
	return slices.ContainsFunc(allow, func(prefix string) bool {
		rest, ok := strings.CutPrefix(image, strings.TrimSuffix(prefix, "/"))
		return ok && (rest == "" || strings.ContainsRune("/:@", rune(rest[0])))
	})
}
