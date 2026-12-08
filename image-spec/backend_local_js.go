// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

//go:build js

package imagespec

import (
	"context"
	"fmt"
	"io"

	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/errdefs"
	"github.com/containerd/platforms"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"unikraft.com/x/image-spec/reference"
)

// errLocalImages is returned on js, which has no local content store.
var errLocalImages = fmt.Errorf("local image files are not supported on js: %w", errdefs.ErrNotImplemented)

func LoadOCILayout(ctx context.Context, path string, desc ocispec.Descriptor, platform platforms.MatchComparer, opts ...LoadOpt) (*Image, error) {
	return nil, errLocalImages
}

func LoadAllOCILayouts(ctx context.Context, path string, desc ocispec.Descriptor, platform platforms.MatchComparer, opts ...LoadOpt) ([]*Image, error) {
	return nil, errLocalImages
}

func LoadOCILayoutNamed(ctx context.Context, path string, tag string, platform platforms.MatchComparer, opts ...LoadOpt) (*Image, error) {
	return nil, errLocalImages
}

func LoadAllOCILayoutsNamed(ctx context.Context, path string, tag string, platform platforms.MatchComparer, opts ...LoadOpt) ([]*Image, error) {
	return nil, errLocalImages
}

func SaveOCILayout(ctx context.Context, path string, tag string, image ...*Image) (ocispec.Descriptor, error) {
	return ocispec.Descriptor{}, errLocalImages
}

func SaveOCILayoutNamed(ctx context.Context, path string, tag string, image ...*Image) (ocispec.Descriptor, error) {
	return ocispec.Descriptor{}, errLocalImages
}

func DeleteOCILayoutNamed(path string, tag string) error {
	return errLocalImages
}

func DeleteTarballNamed(ctx context.Context, tarballPath string, tag string) error {
	return errLocalImages
}

func LoadTarball(ctx context.Context, tarballPath string, desc ocispec.Descriptor, platform platforms.MatchComparer, opts ...LoadOpt) (*Image, error) {
	return nil, errLocalImages
}

func LoadTarballNamed(ctx context.Context, tarballPath string, tag string, platform platforms.MatchComparer, opts ...LoadOpt) (*Image, error) {
	return nil, errLocalImages
}

func LoadAllTarballs(ctx context.Context, tarballPath string, desc ocispec.Descriptor, platform platforms.MatchComparer, opts ...LoadOpt) ([]*Image, error) {
	return nil, errLocalImages
}

func LoadAllTarballsNamed(ctx context.Context, tarballPath string, tag string, platform platforms.MatchComparer, opts ...LoadOpt) ([]*Image, error) {
	return nil, errLocalImages
}

func LoadTarballReader(ctx context.Context, r io.Reader, desc ocispec.Descriptor, platform platforms.MatchComparer, opts ...LoadOpt) (*Image, error) {
	return nil, errLocalImages
}

func LoadTarballReaderNamed(ctx context.Context, r io.Reader, tag string, platform platforms.MatchComparer, opts ...LoadOpt) (*Image, error) {
	return nil, errLocalImages
}

func LoadAllTarballReaders(ctx context.Context, r io.Reader, desc ocispec.Descriptor, platform platforms.MatchComparer, opts ...LoadOpt) ([]*Image, error) {
	return nil, errLocalImages
}

func LoadAllTarballReadersNamed(ctx context.Context, r io.Reader, tag string, platform platforms.MatchComparer, opts ...LoadOpt) ([]*Image, error) {
	return nil, errLocalImages
}

func SaveTarball(ctx context.Context, tarballPath string, image ...*Image) (ocispec.Descriptor, error) {
	return ocispec.Descriptor{}, errLocalImages
}

func SaveTarballNamed(ctx context.Context, tarballPath string, tag string, image ...*Image) (ocispec.Descriptor, error) {
	return ocispec.Descriptor{}, errLocalImages
}

func tarballSaveTag(ctx context.Context, archivePath string) (string, string, error) {
	return "", "", errLocalImages
}

func replaceTarball(tarballPath string, write func(io.Writer) (ocispec.Descriptor, error)) (ocispec.Descriptor, error) {
	return ocispec.Descriptor{}, errLocalImages
}

func SaveTarballWriter(ctx context.Context, w io.Writer, image ...*Image) (ocispec.Descriptor, error) {
	return ocispec.Descriptor{}, errLocalImages
}

func SaveTarballWriterNamed(ctx context.Context, w io.Writer, tag string, image ...*Image) (ocispec.Descriptor, error) {
	return ocispec.Descriptor{}, errLocalImages
}

func openOCILayout(path string, tag string, desc ocispec.Descriptor) (content.Provider, ocispec.Descriptor, func() error, error) {
	return nil, ocispec.Descriptor{}, nil, errLocalImages
}

func copyToOCILayout(ctx context.Context, path string, tag string, provider content.Provider, source reference.Reference, root ocispec.Descriptor, platform platforms.MatchComparer) (ocispec.Descriptor, error) {
	return ocispec.Descriptor{}, errLocalImages
}

func importTarball(ctx context.Context, r io.Reader, tag string, desc ocispec.Descriptor) (content.Store, ocispec.Descriptor, func() error, error) {
	return nil, ocispec.Descriptor{}, nil, errLocalImages
}

func copyToTarball(ctx context.Context, w io.Writer, tag string, provider content.Provider, source reference.Reference, root ocispec.Descriptor, platform platforms.MatchComparer) (ocispec.Descriptor, error) {
	return ocispec.Descriptor{}, errLocalImages
}
