// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package imagespec

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path/filepath"

	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/platforms"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"golang.org/x/sync/errgroup"

	"unikraft.com/x/mergefs"
)

// LoadOpt is an option of a load.
type LoadOpt func(*loadOptions)

type loadOptions struct {
	rootfsDir   string
	rootfsWrite RootfsWriter
	mergeOpts   []mergefs.Option
}

func newLoadOptions(opts []LoadOpt) loadOptions {
	var o loadOptions
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

func LoadContent(ctx context.Context, store content.Provider, desc ocispec.Descriptor, platform platforms.MatchComparer, opts ...LoadOpt) (*Image, error) {
	o := newLoadOptions(opts)
	mfsts, err := runtimeManifests(ctx, store, desc, platform)
	if err != nil {
		return nil, fmt.Errorf("failed to get image manifest: %w", err)
	}
	annotations, err := indexAnnotations(ctx, store, desc)
	if err != nil {
		return nil, err
	}
	img, err := loadCtrdImageMfst(ctx, store, desc, mfsts[0], o)
	if err != nil {
		return nil, err
	}
	img.IndexAnnotations = annotations
	return img, nil
}

func LoadAllContent(ctx context.Context, store content.Provider, desc ocispec.Descriptor, platform platforms.MatchComparer, opts ...LoadOpt) ([]*Image, error) {
	o := newLoadOptions(opts)
	mfsts, err := runtimeManifests(ctx, store, desc, platform)
	if err != nil {
		return nil, fmt.Errorf("failed to get image manifest: %w", err)
	}

	annotations, err := indexAnnotations(ctx, store, desc)
	if err != nil {
		return nil, err
	}

	imgs := make([]*Image, len(mfsts))

	eg, ctx := errgroup.WithContext(ctx)
	for i, mfst := range mfsts {
		eg.Go(func() error {
			img, err := loadCtrdImageMfst(ctx, store, desc, mfst, o)
			if err != nil {
				return fmt.Errorf("failed to load image manifest: %w", err)
			}
			img.IndexAnnotations = maps.Clone(annotations)
			imgs[i] = img
			return nil
		})
	}
	if err := eg.Wait(); err != nil {
		for _, img := range imgs {
			if img != nil {
				_ = img.Close()
			}
		}
		return nil, err
	}

	return imgs, nil
}

// runtimeManifests returns the manifests of desc for platform, and of the
// linux platforms whose images the Docker runtime runs on it, those of the
// Unikraft runtime first. It leaves out a Docker image of an architecture that
// a Unikraft image has.
func runtimeManifests(ctx context.Context, store content.Provider, desc ocispec.Descriptor, platform platforms.MatchComparer) ([]ocispec.Descriptor, error) {
	if platform == nil {
		platform = platforms.All
	}
	mfsts, err := ManifestDescriptors(ctx, store, desc, ignoringOSFeatures(unikraftFirst{platform}))
	if err != nil {
		return nil, err
	}

	unikraft := map[string]bool{}
	var out []ocispec.Descriptor
	for _, mfst := range mfsts {
		config, err := ManifestConfig(ctx, store, mfst)
		if err != nil {
			return nil, err
		}
		kind, _ := RuntimeOf(config.Platform)
		arch, _ := NormalizeArch(config.Architecture)
		switch {
		case kind == RuntimeKindUnikraft:
			unikraft[arch] = true
		case kind == RuntimeKindDocker && unikraft[arch]:
			continue
		}
		out = append(out, mfst)
	}
	return out, nil
}

// loadCtrdImageMfst loads the image whose manifest is desc, and records root as its source.
func loadCtrdImageMfst(ctx context.Context, store content.Provider, root ocispec.Descriptor, desc ocispec.Descriptor, opts loadOptions) (*Image, error) {
	mfst, err := readManifest(ctx, store, desc)
	if err != nil {
		return nil, fmt.Errorf("failed to read image manifest: %w", err)
	}
	img := &Image{
		Descriptor:         root,
		ManifestDescriptor: desc,
		Annotations:        mfst.Annotations,
	}

	dt, err := readVerifiedBlob(ctx, store, mfst.Config, maxConfigSize)
	if err != nil {
		return nil, fmt.Errorf("failed to read image config blob: %w", err)
	}
	var config ocispec.Image
	if err := json.Unmarshal(dt, &config); err != nil {
		return nil, fmt.Errorf("failed to unmarshal image config blob: %w", err)
	}
	img.Image = &config
	kind, ok := RuntimeOf(config.Platform)
	if !ok {
		return nil, fmt.Errorf("image %s is for OS %q: %w", desc.Digest, config.OS, ErrNoRuntime)
	}
	if err := kind.ValidateManifest(mfst); err != nil {
		return nil, fmt.Errorf("image %s is for the %s runtime, but %w: %w", desc.Digest, kind, err, ErrNoRuntime)
	}
	img.Runtime = kind

	if kind == RuntimeKindDocker {
		arch, ok := baseArch(config.Platform)
		if !ok {
			return nil, fmt.Errorf("image %s is for %s, which no Unikraft platform runs: %w", desc.Digest, platforms.Format(config.Platform), ErrNoRuntime)
		}
		config.Platform = ocispec.Platform{OS: PlatformKraftcloud, Architecture: arch}
		img.Initrd = newRootfsFile(store, mfst.Layers, opts)
		return img, nil
	}

	for i, layer := range mfst.Layers {
		if layer.MediaType == MediaTypeRom {
			img.Roms = append(img.Roms, NewContentStoreFile(store, layer, ""))
			continue
		}
		// A save computes a DiffID with digest.Canonical, so it takes only a hint with that algorithm.
		// The digest of a compressed layer is never its DiffID, so it is no hint.
		var hint digest.Digest
		if isCompressedLayer(layer.MediaType) && len(config.RootFS.DiffIDs) == len(mfst.Layers) {
			if id := config.RootFS.DiffIDs[i]; id.Validate() == nil && id.Algorithm() == digest.Canonical && id != layer.Digest {
				hint = id
			}
		}
		file := func(p string) *ContentStoreFile {
			f := NewContentStoreFile(store, layer, p)
			f.diffID, f.hintFor = hint, layer.Digest
			return f
		}
		if p := layer.Annotations[AnnotationKernelPath]; p != "" {
			img.Kernel = file(p)
		}
		if p := layer.Annotations[AnnotationKernelDbgPath]; p != "" {
			img.KernelDebug = file(p)
		}
		if p := layer.Annotations[AnnotationKernelInitrdPath]; p != "" {
			img.Initrd = file(p)
		}
		if layer.MediaType == ocispec.MediaTypeImageLayerZstd {
			img.Compression = CompressionZstd
		}
	}

	return img, nil
}

// closerFunc is a Closer that calls itself.
type closerFunc func() error

func (f closerFunc) Close() error { return f() }

// ContentStoreFile is a File backed by a content.Provider and OCI descriptor.
type ContentStoreFile struct {
	Store content.Provider
	Desc  ocispec.Descriptor
	Path_ string

	maxSize int64         // the limit of the decompressed bytes that Open reads, maxLayerSize if 0
	diffID  digest.Digest // the DiffID that the config of the source gives, unchecked
	hintFor digest.Digest // the layer that diffID applies to
}

// diffIDHint returns the DiffID that the config of the source of file gives for its layer, or "" if there is none.
// A save uses it only if the destination has the layer already, as it then does not read the layer.
func diffIDHint(file File) digest.Digest {
	if f, ok := file.(*ContentStoreFile); ok && f.hintFor == f.Desc.Digest {
		return f.diffID
	}
	return ""
}

// NewContentStoreFile creates a new ContentStoreFile.
func NewContentStoreFile(store content.Provider, desc ocispec.Descriptor, path string) *ContentStoreFile {
	return &ContentStoreFile{
		Store: store,
		Desc:  desc,
		Path_: path,
	}
}

func (f *ContentStoreFile) Path() string {
	return f.Path_
}

func (f *ContentStoreFile) Open(ctx context.Context) (rc io.ReadCloser, size int64, rerr error) {
	r, err := f.Store.ReaderAt(ctx, f.Desc)
	if err != nil {
		return nil, 0, err
	}
	defer func() {
		if rerr != nil {
			r.Close()
		}
	}()
	// NOTE: checked here: only an entry of the blob may be read and the rest
	// thrown away, so no writer ever sees the whole blob to check it.
	vr, err := newVerifiedReader(r, f.Desc)
	if err != nil {
		return nil, 0, err
	}

	if f.Path_ == "" {
		return vr, f.Desc.Size, nil
	}

	target := filepath.Join("/", f.Path_)

	blob, err := decompressLayer(f.Desc.MediaType, vr.blob)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to decompress layer %s: %w", f.Desc.Digest, err)
	}
	limit := f.maxSize
	if limit == 0 {
		limit = maxLayerSize
	}
	tr := tar.NewReader(&boundedReader{ctx: ctx, r: blob, limit: limit})
	hdr, rr, err := ReadTarFile(tr, target)
	if err != nil {
		blob.Close()
		return nil, 0, err
	}
	// The stream does not contain the holes of a sparse entry, so apply the limit and ctx to the entry also.
	if hdr.Size > limit {
		blob.Close()
		return nil, 0, fmt.Errorf("%w: %s is %d bytes, more than %d", ErrLayerTooLarge, target, hdr.Size, limit)
	}
	vr.entry, vr.remaining = &boundedReader{ctx: ctx, r: rr, limit: limit}, hdr.Size
	return struct {
		io.Reader
		io.Closer
	}{vr, closerFunc(func() error { return errors.Join(blob.Close(), vr.Close()) })}, hdr.Size, nil
}

func (f *ContentStoreFile) Cleanup() error {
	return nil
}

func (f *ContentStoreFile) Clone() (File, error) {
	c := NewContentStoreFile(f.Store, f.Desc, f.Path_)
	c.maxSize, c.diffID, c.hintFor = f.maxSize, f.diffID, f.hintFor
	return c, nil
}

func (f *ContentStoreFile) Source() (ocispec.Descriptor, content.Provider) {
	return f.Desc, f.Store
}

// ReadTarFile returns the header and the contents of the regular file at
// target in tr. It compares the paths as clean absolute paths.
//
// Unlike [unikraft.com/x/mergefs.Merge], it uses the first entry at
// target, not the last entry, and it does not follow links. A symlink or a
// hard link at target causes an error.
func ReadTarFile(tr *tar.Reader, target string) (*tar.Header, io.Reader, error) {
	target = filepath.Join("/", target)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, err
		}

		if filepath.Join("/", hdr.Name) != target {
			continue
		}

		if t := hdr.Typeflag; t != tar.TypeReg {
			return nil, nil, fmt.Errorf("%s is not a regular file (type %q)", target, t)
		}

		return hdr, tr, nil
	}

	return nil, nil, &fs.PathError{Op: "open", Path: target, Err: fs.ErrNotExist}
}
