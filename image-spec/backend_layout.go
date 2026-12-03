// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

//go:build !js

package imagespec

import (
	"context"
	"fmt"

	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/plugins/content/local"
	"github.com/containerd/platforms"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"unikraft.com/x/image-spec/ociindex"
	"unikraft.com/x/image-spec/reference"
)

// This file provides functions for loading and saving images to/from OCI layouts.
// This implements the OCI image layout spec at https://github.com/opencontainers/image-spec/blob/main/image-layout.md
//
// This is essentially equivalent to the tarball archive loaders/savers, but
// unpacked and managing an index file. It's very useful for debugging :)

func LoadOCILayout(ctx context.Context, path string, desc ocispec.Descriptor, platform platforms.MatchComparer, opts ...LoadOpt) (*Image, error) {
	store, err := layoutStore(path)
	if err != nil {
		return nil, err
	}
	return LoadContent(ctx, store, desc, platform, opts...)
}

func LoadAllOCILayouts(ctx context.Context, path string, desc ocispec.Descriptor, platform platforms.MatchComparer, opts ...LoadOpt) ([]*Image, error) {
	store, err := layoutStore(path)
	if err != nil {
		return nil, err
	}
	return LoadAllContent(ctx, store, desc, platform, opts...)
}

// layoutStore opens the content store of a layout. Its index.json can be the
// root of an image, but is not a blob, so it is served from memory.
func layoutStore(path string) (content.Provider, error) {
	store, err := local.NewStore(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open content store at %q: %w", path, err)
	}
	index, err := ociindex.NewStoreIndex(path).Read()
	if err != nil {
		return store, nil
	}
	return ociindex.WithIndex(store, index), nil
}

func LoadOCILayoutNamed(ctx context.Context, path string, tag string, platform platforms.MatchComparer, opts ...LoadOpt) (*Image, error) {
	desc, err := layoutRoot(path, tag)
	if err != nil {
		return nil, err
	}
	return LoadOCILayout(ctx, path, desc, platform, opts...)
}

func LoadAllOCILayoutsNamed(ctx context.Context, path string, tag string, platform platforms.MatchComparer, opts ...LoadOpt) ([]*Image, error) {
	desc, err := layoutRoot(path, tag)
	if err != nil {
		return nil, err
	}
	return LoadAllOCILayouts(ctx, path, desc, platform, opts...)
}

func layoutRoot(path string, tag string) (ocispec.Descriptor, error) {
	desc, err := ociindex.NewStoreIndex(path).Get(tag)
	if err != nil {
		return ocispec.Descriptor{}, fmt.Errorf("layout %q: %w", path, err)
	}
	return desc, nil
}

func SaveOCILayout(ctx context.Context, path string, tag string, image ...*Image) (ocispec.Descriptor, error) {
	store, err := local.NewStore(path)
	if err != nil {
		return ocispec.Descriptor{}, fmt.Errorf("failed to open content store at %q: %w", path, err)
	}
	return SaveContent(ctx, store, tag, image...)
}

func SaveOCILayoutNamed(ctx context.Context, path string, tag string, image ...*Image) (ocispec.Descriptor, error) {
	store, err := local.NewStore(path)
	if err != nil {
		return ocispec.Descriptor{}, fmt.Errorf("failed to open content store at %q: %w", path, err)
	}
	idx := ociindex.NewStoreIndex(path)

	desc, err := SaveContent(ctx, store, tag, image...)
	if err != nil {
		return ocispec.Descriptor{}, fmt.Errorf("failed to save ctrd image: %w", err)
	}

	err = idx.Put(desc, tag)
	if err != nil {
		return ocispec.Descriptor{}, fmt.Errorf("failed to update index: %w", err)
	}

	return desc, nil
}

// openOCILayout returns the layout at path and the root of its image: desc if it is set, or else what tag names.
func openOCILayout(path string, tag string, desc ocispec.Descriptor) (content.Provider, ocispec.Descriptor, func() error, error) {
	if desc.Digest == "" {
		var err error
		if desc, err = layoutRoot(path, tag); err != nil {
			return nil, ocispec.Descriptor{}, nil, err
		}
	}
	store, err := layoutStore(path)
	if err != nil {
		return nil, ocispec.Descriptor{}, nil, err
	}
	return store, desc, func() error { return nil }, nil
}

// copyToOCILayout copies root from provider to the layout at path under tag, as copyContent does, and returns the root it wrote.
func copyToOCILayout(ctx context.Context, path string, tag string, provider content.Provider, source reference.Reference, root ocispec.Descriptor, platform platforms.MatchComparer) (ocispec.Descriptor, error) {
	store, err := local.NewStore(path)
	if err != nil {
		return ocispec.Descriptor{}, fmt.Errorf("failed to open content store at %q: %w", path, err)
	}
	ingester := ingestRef(store, tag)
	root, err = copyContent(ctx, provider, ingester, ingester, source, root, platform)
	if err != nil {
		return ocispec.Descriptor{}, fmt.Errorf("failed to copy image to %q: %w", path, err)
	}
	root = ocispec.Descriptor{MediaType: root.MediaType, Digest: root.Digest, Size: root.Size}
	if err := ociindex.NewStoreIndex(path).Put(root, tag); err != nil {
		return ocispec.Descriptor{}, fmt.Errorf("failed to update index: %w", err)
	}
	return root, nil
}

func DeleteOCILayoutNamed(path string, tag string) error {
	if err := ociindex.NewStoreIndex(path).Delete(tag); err != nil {
		return fmt.Errorf("layout %q: %w", path, err)
	}
	return nil
}
