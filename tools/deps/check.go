// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package main

import (
	"errors"
	"fmt"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

// checkHistory checks that the commit of each pseudo-version pin is in the
// history of HEAD, so importers can fetch it.
func (ws *workspace) checkHistory() error {
	var pins []*modfile.Require
	for _, pin := range ws.pins() {
		if module.IsPseudoVersion(pin.Mod.Version) {
			pins = append(pins, pin)
		}
	}
	if len(pins) == 0 {
		return nil
	}

	repo, err := openRepo(ws.dir)
	if err != nil {
		return err
	}
	shallow, err := repo.Storer.Shallow()
	if err != nil {
		return err
	}
	if len(shallow) > 0 {
		return fmt.Errorf("needs the whole git history (fetch-depth: 0) to check the pins of %s", ws.file.Module.Mod.Path)
	}
	head, err := repo.Head()
	if err != nil {
		return err
	}
	commits, err := repo.Log(&git.LogOptions{From: head.Hash()})
	if err != nil {
		return err
	}
	// Pseudo-versions carry the first 12 characters of the hash.
	history := map[string]bool{}
	if err := commits.ForEach(func(c *object.Commit) error {
		history[c.Hash.String()[:12]] = true
		return nil
	}); err != nil {
		return err
	}

	var errs []error
	for _, pin := range pins {
		rev, err := module.PseudoVersionRev(pin.Mod.Version)
		if err != nil {
			return err
		}
		if !history[rev] {
			errs = append(errs, fmt.Errorf("%s requires %s %s, which is not in the history of HEAD", ws.file.Module.Mod.Path, pin.Mod.Path, pin.Mod.Version))
		}
	}
	return errors.Join(errs...)
}
