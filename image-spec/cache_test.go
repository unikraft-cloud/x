// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package imagespec

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/core/images"
	"github.com/containerd/platforms"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"unikraft.com/x/image-spec/reference"
)

type countingProvider struct {
	content.Provider

	mu    sync.Mutex
	reads map[digest.Digest]int
}

func (c *countingProvider) ReaderAt(ctx context.Context, desc ocispec.Descriptor) (content.ReaderAt, error) {
	c.mu.Lock()
	if c.reads == nil {
		c.reads = map[digest.Digest]int{}
	}
	c.reads[desc.Digest]++
	c.mu.Unlock()
	return c.Provider.ReaderAt(ctx, desc)
}

func (c *countingProvider) requireReadOnce(t *testing.T, root ocispec.Descriptor) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	err := images.Walk(t.Context(), images.HandlerFunc(func(ctx context.Context, desc ocispec.Descriptor) ([]ocispec.Descriptor, error) {
		if images.IsIndexType(desc.MediaType) || images.IsManifestType(desc.MediaType) || images.IsConfigType(desc.MediaType) {
			assert.Equal(t, 1, c.reads[desc.Digest], "%s %s", desc.MediaType, desc.Digest)
		}
		return images.Children(ctx, c.Provider, desc)
	}), root)
	require.NoError(t, err)
}

func TestLoadReadsMetadataOnce(t *testing.T) {
	store := mustStore(t, t.TempDir())
	root, err := SaveContent(t.Context(), store, "latest", testImage)
	require.NoError(t, err)

	counting := &countingProvider{Provider: store}
	imgs, err := LoadAllContent(t.Context(), counting, root, platforms.All)
	require.NoError(t, err)
	for _, img := range imgs {
		require.NoError(t, img.Close())
	}
	counting.requireReadOnce(t, root)
}

func TestCopyReadsMetadataOnce(t *testing.T) {
	store := mustStore(t, t.TempDir())
	root, err := SaveContent(t.Context(), store, "latest", testImage)
	require.NoError(t, err)

	counting := &countingProvider{Provider: store}
	dst := ingestRef(mustStore(t, filepath.Join(t.TempDir(), "dst")), "latest")
	_, err = copyContent(t.Context(), counting, dst, dst, reference.Reference{}, root, nil)
	require.NoError(t, err)
	counting.requireReadOnce(t, root)
}
