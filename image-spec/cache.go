// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package imagespec

import (
	"bytes"
	"context"
	"io"
	"sync"

	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/core/images"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// cacheMetadata returns provider with each index, manifest and config read
// from it at most once, and every other blob read from it as it is.
func cacheMetadata(provider content.Provider) content.Provider {
	return &metadataCache{provider: provider, blobs: map[digest.Digest]*cachedBlob{}}
}

type metadataCache struct {
	provider content.Provider

	mu    sync.Mutex
	blobs map[digest.Digest]*cachedBlob
}

type cachedBlob struct {
	once sync.Once
	data []byte
	err  error
}

func (c *metadataCache) ReaderAt(ctx context.Context, desc ocispec.Descriptor) (content.ReaderAt, error) {
	if !images.IsIndexType(desc.MediaType) && !images.IsManifestType(desc.MediaType) && !images.IsConfigType(desc.MediaType) {
		return c.provider.ReaderAt(ctx, desc)
	}

	c.mu.Lock()
	blob := c.blobs[desc.Digest]
	if blob == nil {
		blob = &cachedBlob{}
		c.blobs[desc.Digest] = blob
	}
	c.mu.Unlock()

	blob.once.Do(func() {
		var ra content.ReaderAt
		if ra, blob.err = c.provider.ReaderAt(ctx, desc); blob.err != nil {
			return
		}
		defer ra.Close()
		// One byte past desc, so that readVerifiedBlob still sees a store that has more.
		blob.data, blob.err = io.ReadAll(io.NewSectionReader(ra, 0, desc.Size+1))
	})
	if blob.err != nil {
		return nil, blob.err
	}
	return inlineReaderAt{bytes.NewReader(blob.data)}, nil
}
