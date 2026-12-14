// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/mod/modfile"
)

// isolate writes the go.mod and go.sum of the module to out, as importers see
// them, to build with -modfile.
func (ws *workspace) isolate(out string) error {
	data, err := importerModFile(ws.file)
	if err != nil {
		return err
	}
	sum, err := os.ReadFile(filepath.Join(ws.dir, "go.sum"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "go.mod"), data, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "go.sum"), sum, 0o644)
}

// importerModFile formats a go.mod without its replaces onto local
// directories, which importers ignore.
func importerModFile(file *modfile.File) ([]byte, error) {
	for _, rep := range slices.Clone(file.Replace) {
		if !modfile.IsDirectoryPath(rep.New.Path) {
			continue
		}
		if err := file.DropReplace(rep.Old.Path, rep.Old.Version); err != nil {
			return nil, err
		}
	}
	file.Cleanup()
	return file.Format()
}
