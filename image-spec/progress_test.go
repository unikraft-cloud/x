// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package imagespec

import (
	"context"
	"io"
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

	"unikraft.com/x/image-spec/progress"
	"unikraft.com/x/image-spec/schemes"
)

type transferKey struct {
	action progress.Action
	digest digest.Digest
}

type transfer struct {
	starts, ends int
	last         progress.Progress
}

type recordingTracker struct {
	mu        sync.Mutex
	transfers map[transferKey]*transfer
}

func (r *recordingTracker) Update(p progress.Progress) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.transfers == nil {
		r.transfers = map[transferKey]*transfer{}
	}
	key := transferKey{p.Action, p.Descriptor.Digest}
	tr := r.transfers[key]
	if tr == nil {
		tr = &transfer{}
		r.transfers[key] = tr
	}
	if p.Current == 0 && p.Completed.IsZero() {
		tr.starts++
	}
	if !p.Completed.IsZero() {
		tr.ends++
	}
	tr.last = p
}

// requireTransferred checks that each of descs was transferred by action exactly once, and in full.
func (r *recordingTracker) requireTransferred(t *testing.T, action progress.Action, descs ...ocispec.Descriptor) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, desc := range descs {
		tr := r.transfers[transferKey{action, desc.Digest}]
		require.NotNil(t, tr, "%s %s %s", action, desc.MediaType, desc.Digest)
		assert.Equal(t, 1, tr.starts, "%s %s %s", action, desc.MediaType, desc.Digest)
		assert.Equal(t, 1, tr.ends, "%s %s %s", action, desc.MediaType, desc.Digest)
		assert.Equal(t, desc.Size, tr.last.Current, "%s %s %s", action, desc.MediaType, desc.Digest)
	}
}

func treeOf(t *testing.T, store content.Provider, root ocispec.Descriptor) (indexes, blobs []ocispec.Descriptor) {
	t.Helper()
	err := images.Walk(t.Context(), images.HandlerFunc(func(ctx context.Context, desc ocispec.Descriptor) ([]ocispec.Descriptor, error) {
		if images.IsIndexType(desc.MediaType) {
			indexes = append(indexes, desc)
		} else {
			blobs = append(blobs, desc)
		}
		return images.Children(ctx, store, desc)
	}), root)
	require.NoError(t, err)
	return indexes, blobs
}

func TestSaveReportsProgress(t *testing.T) {
	store := mustStore(t, t.TempDir())
	tracker := &recordingTracker{}
	ctx := progress.WithTracker(t.Context(), tracker)

	root, err := SaveContent(ctx, store, "latest", testImage)
	require.NoError(t, err)

	indexes, blobs := treeOf(t, store, root)
	tracker.requireTransferred(t, progress.ActionUploading, append(indexes, blobs...)...)
}

func TestCopyReportsProgress(t *testing.T) {
	src := t.TempDir()
	_, err := SaveOCILayoutNamed(t.Context(), src, "v1", testImage)
	require.NoError(t, err)

	for _, dest := range []Location{
		{Scheme: schemes.OCILayout, Path: filepath.Join(t.TempDir(), "layout") + ":v1"},
		{Scheme: schemes.OCIArchive, Path: filepath.Join(t.TempDir(), "image.tar")},
	} {
		t.Run(string(dest.Scheme), func(t *testing.T) {
			tracker := &recordingTracker{}
			ctx := progress.WithTracker(t.Context(), tracker)

			copied, err := NewAccessor().Copy(ctx, Resolved{Location: Location{Scheme: schemes.OCILayout, Path: src + ":v1"}}, &dest, nil)
			require.NoError(t, err)

			indexes, blobs := treeOf(t, mustStore(t, src), copied.Descriptor)
			tracker.requireTransferred(t, progress.ActionDownloading, append(indexes, blobs...)...)
			tracker.requireTransferred(t, progress.ActionUploading, append(indexes, blobs...)...)
		})
	}
}

func TestLoadReportsProgress(t *testing.T) {
	store := mustStore(t, t.TempDir())
	root, err := SaveContent(t.Context(), store, "latest", testImage)
	require.NoError(t, err)

	tracker := &recordingTracker{}
	ctx := progress.WithTracker(t.Context(), tracker)
	imgs, err := LoadAllContent(ctx, store, root, platforms.All)
	require.NoError(t, err)
	for _, img := range imgs {
		for _, f := range append([]File{img.Kernel, img.Initrd}, img.Roms...) {
			rc, _, err := f.Open(ctx)
			require.NoError(t, err)
			_, err = io.Copy(io.Discard, rc)
			require.NoError(t, err)
			require.NoError(t, rc.Close())
		}
		require.NoError(t, img.Close())
	}

	indexes, blobs := treeOf(t, store, root)
	tracker.requireTransferred(t, progress.ActionDownloading, append(indexes, blobs...)...)
}
