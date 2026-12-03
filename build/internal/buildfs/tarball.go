// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH and The KraftKit Authors.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package buildfs

import (
	"io/fs"

	"github.com/unikraft/go-archivefs/tarfs"

	"unikraft.com/x/compress"
)

// TarballFS opens a tarball (optionally gzip or zstd compressed) as an fs.FS.
// Unsupported tar entry types such as device nodes and FIFOs are represented
// in the filesystem but cannot be read as regular files. The returned
// filesystem implements fs.ReadLinkFS.
func TarballFS(source compress.ReaderAt) (fs.FS, error) {
	source, err := compress.MaybeDecompressAt(source)
	if err != nil {
		return nil, err
	}
	return tarfs.Open(source)
}
