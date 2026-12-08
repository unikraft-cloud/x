// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package imagespec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/platforms"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"unikraft.com/x/compress"
	"unikraft.com/x/mergefs"
)

// RootfsWriter writes the rootfs of the layers of a Docker image to dst, and gives opts to the merge of the layers.
type RootfsWriter func(ctx context.Context, dst *os.File, layers []mergefs.Layer, opts ...mergefs.Option) error

// WithRootfs makes a load write the rootfs of a Docker image with write (EROFS if nil), and its temporary files to dir (os.TempDir if empty).
func WithRootfs(dir string, write RootfsWriter) LoadOpt {
	return func(o *loadOptions) {
		o.rootfsDir = dir
		o.rootfsWrite = write
	}
}

// WithMergeOptions gives opts to the merge of the layers of a Docker image, such as [mergefs.WithLimits].
func WithMergeOptions(opts ...mergefs.Option) LoadOpt {
	return func(o *loadOptions) {
		o.mergeOpts = append(o.mergeOpts, opts...)
	}
}

// rootfsFile is the Initrd of a Docker image: the first Open writes the rootfs of the layers to a temporary file.
type rootfsFile struct {
	store  content.Provider
	layers []ocispec.Descriptor
	opts   loadOptions

	mu  sync.Mutex
	img *os.File
}

func newRootfsFile(store content.Provider, layers []ocispec.Descriptor, opts loadOptions) File {
	return newFileShared(&rootfsFile{store: store, layers: layers, opts: opts})
}

func (f *rootfsFile) Path() string { return "" }

func (f *rootfsFile) Open(ctx context.Context) (io.ReadCloser, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.img == nil {
		img, err := f.convert(ctx)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to convert the layers to a rootfs: %w", err)
		}
		f.img = img
	}
	fi, err := f.img.Stat()
	if err != nil {
		return nil, 0, err
	}
	rc, err := os.Open(f.img.Name())
	if err != nil {
		return nil, 0, err
	}
	return rc, fi.Size(), nil
}

func (f *rootfsFile) convert(ctx context.Context) (*os.File, error) {
	layers := make([]mergefs.Layer, len(f.layers))
	for i, desc := range f.layers {
		blob := NewContentStoreFile(f.store, desc, "")
		layers[i] = TarLayer(func() (io.ReadCloser, error) {
			rc, _, err := blob.Open(ctx)
			return rc, err
		})
	}
	img, err := os.CreateTemp(f.opts.rootfsDir, "rootfs-*")
	if err != nil {
		return nil, err
	}
	opts := append([]mergefs.Option{mergefs.WithSpoolDir(f.opts.rootfsDir)}, f.opts.mergeOpts...)
	if f.opts.rootfsWrite != nil {
		err = f.opts.rootfsWrite(ctx, img, layers, opts...)
	} else {
		err = mergefs.EROFS(ctx, img, layers, opts...)
	}
	if err != nil {
		return nil, errors.Join(err, img.Close(), os.Remove(img.Name()))
	}
	return img, nil
}

func (f *rootfsFile) Cleanup() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.img == nil {
		return nil
	}
	err := errors.Join(f.img.Close(), os.Remove(f.img.Name()))
	f.img = nil
	return err
}

func (f *rootfsFile) Clone() (File, error) {
	return newRootfsFile(f.store, f.layers, f.opts), nil
}

// Source returns no descriptor, as no blob holds the rootfs.
func (f *rootfsFile) Source() (ocispec.Descriptor, content.Provider) {
	return ocispec.Descriptor{}, nil
}

// baseArch returns the Unikraft architecture of the linux platform p, if p is its base variant.
func baseArch(p ocispec.Platform) (string, bool) {
	if p.OS != "linux" {
		return "", false
	}
	// Only the base variant, which Normalize makes empty, runs on all the CPUs of the architecture.
	p = platforms.Normalize(p)
	arch, err := NormalizeArch(p.Architecture)
	if err != nil || p.Variant != "" {
		return "", false
	}
	return arch, true
}

// unikraftFirst matches the platforms that m matches, and the linux platforms
// whose images the Docker runtime runs on them. It orders the platforms of the
// Unikraft runtime first, and then as m does.
type unikraftFirst struct {
	m platforms.MatchComparer
}

func (u unikraftFirst) Match(p ocispec.Platform) bool {
	// No Unikraft platform runs a linux image of another variant, also when m matches it.
	if _, ok := baseArch(p); p.OS == "linux" && !ok {
		return false
	}
	return u.m.Match(p) || (dockerPlatforms{u.m}).Match(p)
}

func (u unikraftFirst) Less(a, b ocispec.Platform) bool {
	if ua, ub := isUnikraft(a), isUnikraft(b); ua != ub {
		return ua
	}
	return (dockerPlatforms{u.m}).Less(a, b)
}

func isUnikraft(p ocispec.Platform) bool {
	kind, ok := RuntimeOf(p)
	return ok && kind == RuntimeKindUnikraft
}

// dockerPlatforms matches the linux platforms (base variant) whose images the Docker runtime runs on the Unikraft platforms that it matches.
type dockerPlatforms struct {
	platforms.MatchComparer
}

func (g dockerPlatforms) Match(p ocispec.Platform) bool {
	_, ok := g.unikraft(p)
	return ok
}

// Less orders two linux platforms as the Unikraft platforms that their images run on.
func (g dockerPlatforms) Less(a, b ocispec.Platform) bool {
	ua, _ := g.unikraft(a)
	ub, _ := g.unikraft(b)
	return g.MatchComparer.Less(ua, ub)
}

// unikraft returns the Unikraft platform that the matcher matches for the
// linux platform p, or else p and false.
func (g dockerPlatforms) unikraft(p ocispec.Platform) (ocispec.Platform, bool) {
	arch, ok := baseArch(p)
	if !ok {
		return p, false
	}
	for _, os := range RuntimeKindUnikraft.oses() {
		if u := (ocispec.Platform{OS: os, Architecture: arch}); g.MatchComparer.Match(u) {
			return u, true
		}
	}
	return p, false
}

// TarLayer returns the layer of the tar blob that open opens, decompressed as its first bytes say.
func TarLayer(open func() (io.ReadCloser, error)) mergefs.Layer {
	return func() (io.ReadCloser, error) {
		blob, err := open()
		if err != nil {
			return nil, err
		}
		rc, err := compress.MaybeDecompress(blob)
		if err != nil {
			return nil, errors.Join(fmt.Errorf("reading layer: %w", err), blob.Close())
		}
		return layerReader{rc, blob}, nil
	}
}

// layerReader is the tar stream of a layer, which also closes its blob.
type layerReader struct {
	io.ReadCloser
	blob io.Closer
}

func (r layerReader) Close() error {
	return errors.Join(r.blob.Close(), r.ReadCloser.Close())
}
