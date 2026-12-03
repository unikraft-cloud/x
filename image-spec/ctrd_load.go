// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package imagespec

import (
	"archive/tar"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path/filepath"

	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/core/images"
	"github.com/containerd/platforms"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"golang.org/x/sync/errgroup"
)

// LoadOpt is an option of a load.
type LoadOpt func(*loadOptions)

type loadOptions struct{}

func LoadContent(ctx context.Context, store content.Provider, desc ocispec.Descriptor, platform platforms.MatchComparer, opts ...LoadOpt) (*Image, error) {
	mfsts, err := ManifestDescriptors(ctx, store, desc, ignoringOSFeatures(platform))
	if err != nil {
		return nil, fmt.Errorf("failed to get image manifest: %w", err)
	}
	annotations, err := indexAnnotations(ctx, store, desc)
	if err != nil {
		return nil, err
	}
	img, err := loadCtrdImageMfst(ctx, store, desc, mfsts[0])
	if err != nil {
		return nil, err
	}
	img.IndexAnnotations = annotations
	return img, nil
}

func LoadAllContent(ctx context.Context, store content.Provider, desc ocispec.Descriptor, platform platforms.MatchComparer, opts ...LoadOpt) ([]*Image, error) {
	mfsts, err := ManifestDescriptors(ctx, store, desc, ignoringOSFeatures(platform))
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
			img, err := loadCtrdImageMfst(ctx, store, desc, mfst)
			if err != nil {
				return fmt.Errorf("failed to load image manifest: %w", err)
			}
			img.IndexAnnotations = maps.Clone(annotations)
			imgs[i] = img
			return nil
		})
	}
	if err := eg.Wait(); err != nil {
		return nil, err
	}

	return imgs, nil
}

// loadCtrdImageMfst loads the image whose manifest is desc, recording root as
// what it was loaded from.
func loadCtrdImageMfst(ctx context.Context, store content.Provider, root ocispec.Descriptor, desc ocispec.Descriptor) (*Image, error) {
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
	if _, ok := runtimeOf(config.OS); !ok {
		return nil, fmt.Errorf("image %s is for OS %q: %w", desc.Digest, config.OS, ErrNoRuntime)
	}

	for _, layer := range mfst.Layers {
		part := true
		switch layer.MediaType {
		// Classic OCI layer (old-style image layer).
		case ocispec.MediaTypeImageLayer, images.MediaTypeDockerSchema2Layer:
			part = false
			if p := layer.Annotations[AnnotationKernelPath]; p != "" {
				img.Kernel = NewContentStoreFile(store, layer, p)
				part = true
			}
			if p := layer.Annotations[AnnotationKernelDbgPath]; p != "" {
				img.KernelDebug = NewContentStoreFile(store, layer, p)
				part = true
			}
			if p := layer.Annotations[AnnotationKernelInitrdPath]; p != "" {
				img.Initrd = NewContentStoreFile(store, layer, p)
				part = true
			}

		case MediaTypeRom:
			img.Roms = append(img.Roms, NewContentStoreFile(store, layer, ""))

		default:
			part = false
		}
		if !part {
			return nil, fmt.Errorf("image %s is a Unikraft image, but its layer %s of type %s is not a kernel, an initrd or a ROM", desc.Digest, layer.Digest, layer.MediaType)
		}
	}

	return img, nil
}

// ContentStoreFile is a File backed by a content.Provider and OCI descriptor.
type ContentStoreFile struct {
	Store content.Provider
	Desc  ocispec.Descriptor
	Path_ string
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

	tr := tar.NewReader(vr.blob)
	hdr, rr, err := readTarFile(tr, target)
	if err != nil {
		return nil, 0, err
	}
	vr.entry, vr.remaining = rr, hdr.Size
	return vr, hdr.Size, nil
}

func (f *ContentStoreFile) Cleanup() error {
	return nil
}

func (f *ContentStoreFile) Clone() (File, error) {
	return NewContentStoreFile(f.Store, f.Desc, f.Path_), nil
}

func (f *ContentStoreFile) Source() (ocispec.Descriptor, content.Provider) {
	return f.Desc, f.Store
}

func readTarFile(tr *tar.Reader, target string) (*tar.Header, io.Reader, error) {
	target = filepath.Join("/", target)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}

		if filepath.Join("/", hdr.Name) != target {
			continue
		}

		if t := hdr.Typeflag; t != tar.TypeReg {
			return nil, nil, fmt.Errorf("file has wrong type %d", t)
		}

		return hdr, tr, nil
	}

	return nil, nil, &fs.PathError{Op: "open", Path: target, Err: fs.ErrNotExist}
}
