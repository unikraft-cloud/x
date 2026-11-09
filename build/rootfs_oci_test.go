// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH and The Unikraft CLI Authors.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package build

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/plugins/content/local"
	"github.com/containerd/errdefs"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/require"
	imagespec "unikraft.com/x/image-spec"
	"unikraft.com/x/image-spec/ociindex"
	"unikraft.com/x/kraftfile"

	"unikraft.com/x/build/internal/buildfs"
)

// writeUnikraftOCIArchive packages srcDir into a CPIO initrd, wraps it in a
// unikraft-style OCI image (with a dedicated initrd component), and saves the
// result as an OCI archive tarball. Extra image options, e.g. a config to
// inherit, are appended. It returns the path to the tarball.
func writeUnikraftOCIArchive(t *testing.T, srcDir string, extra ...imagespec.NewImageOpt) string {
	t.Helper()

	cpioPath := filepath.Join(t.TempDir(), "initrd.cpio")
	f, err := os.Create(cpioPath)
	require.NoError(t, err)
	defer f.Close()

	ctx := context.Background()
	require.NoError(t, buildfs.CreateCPIO(f, os.DirFS(srcDir)))
	require.NoError(t, f.Sync())

	cpioFile, err := os.Open(cpioPath)
	require.NoError(t, err)
	t.Cleanup(func() { cpioFile.Close() })

	img := imagespec.NewImage(append([]imagespec.NewImageOpt{
		imagespec.WithPlatform(ocispec.Platform{OS: "fc", Architecture: "x86_64"}),
		imagespec.WithInitrd(imagespec.NewOSFile(cpioFile)),
	}, extra...)...)

	archivePath := filepath.Join(t.TempDir(), "unikraft-image.tar")
	_, err = imagespec.SaveTarball(ctx, archivePath, img)
	require.NoError(t, err)
	return archivePath
}

// TestRootfsOCIUnikraftImage reads a unikraft-style OCI image that carries a
// dedicated initrd component and verifies that the initrd is passed through
// untouched, without being repackaged.
func TestRootfsOCIUnikraftImage(t *testing.T) {
	srcDir := writeTestDirectory(t)
	archivePath := writeUnikraftOCIArchive(t, srcDir)

	for _, format := range []kraftfile.FsType{"", kraftfile.FsTypeCpio} {
		t.Run(cmp.Or(string(format), "unset"), func(t *testing.T) {
			imgs := runBuildRootfs(t, BuildOpts{
				Rootfs: FSOpts{
					Path:   "oci-archive://" + archivePath,
					Type:   kraftfile.SourceTypeOCI,
					Format: format,
				},
				Platform: []ocispec.Platform{{OS: "fc", Architecture: "x86_64"}},
			})
			require.Len(t, imgs, 1)

			files := readCpioInitrd(t, imgs[0])
			require.Contains(t, files, "hello.txt")
			require.Equal(t, "hello\n", files["hello.txt"])
			require.Contains(t, files, "subdir/nested.txt")
			require.Equal(t, "nested\n", files["subdir/nested.txt"])
		})
	}
}

// TestRootfsOCIUnikraftImageFormatMismatch asserts that a format the initrd
// cannot satisfy is reported rather than silently ignored.
func TestRootfsOCIUnikraftImageFormatMismatch(t *testing.T) {
	srcDir := writeTestDirectory(t)
	archivePath := writeUnikraftOCIArchive(t, srcDir)

	_, err := Builder{}.BuildRootfs(t.Context(), BuildOpts{
		Rootfs: FSOpts{
			Path:   "oci-archive://" + archivePath,
			Type:   kraftfile.SourceTypeOCI,
			Format: kraftfile.FsTypeErofs,
		},
		Platform: []ocispec.Platform{{OS: "fc", Architecture: "x86_64"}},
	})
	require.ErrorContains(t, err, "rootfs format mismatch")
}

// TestRootfsOCIUnikraftImageTooLarge asserts that an initrd past
// MaxRootfsSize fails the build, and one at the limit does not.
func TestRootfsOCIUnikraftImageTooLarge(t *testing.T) {
	srcDir := writeTestDirectory(t)
	archivePath := writeUnikraftOCIArchive(t, srcDir)
	opts := BuildOpts{
		Rootfs:   FSOpts{Path: "oci-archive://" + archivePath, Type: kraftfile.SourceTypeOCI},
		Platform: []ocispec.Platform{{OS: "fc", Architecture: "x86_64"}},
	}

	imgs := runBuildRootfs(t, opts)
	require.Len(t, imgs, 1)
	rc, size, err := imgs[0].Initrd.Open(t.Context())
	require.NoError(t, err)
	require.NoError(t, rc.Close())

	_, err = Builder{TempDir: t.TempDir(), MaxRootfsSize: size - 1}.BuildRootfs(t.Context(), opts)
	require.ErrorIs(t, err, ErrTooLarge)

	imgs, err = Builder{TempDir: t.TempDir(), MaxRootfsSize: size}.BuildRootfs(t.Context(), opts)
	require.NoError(t, err)
	for _, img := range imgs {
		require.NoError(t, img.Close())
	}
}

// TestRootfsOCIUnikraftImageConfig asserts that the source image's config
// survives, and that the build options still override it.
func TestRootfsOCIUnikraftImageConfig(t *testing.T) {
	srcDir := writeTestDirectory(t)
	archivePath := writeUnikraftOCIArchive(t, srcDir, imagespec.WithImageConfig(ocispec.ImageConfig{
		Cmd: []string{"/from-image"},
		Env: []string{"FROM_IMAGE=1", "SHADOWED=image"},
	}))

	t.Run("inherited", func(t *testing.T) {
		imgs := runBuildRootfs(t, BuildOpts{
			Rootfs: FSOpts{
				Path: "oci-archive://" + archivePath,
				Type: kraftfile.SourceTypeOCI,
			},
			Platform: []ocispec.Platform{{OS: "fc", Architecture: "x86_64"}},
		})
		require.Len(t, imgs, 1)
		require.Equal(t, []string{"/from-image"}, imgs[0].Image.Config.Cmd)
		require.Contains(t, imgs[0].Image.Config.Env, "FROM_IMAGE=1")
	})

	t.Run("overridden", func(t *testing.T) {
		imgs := runBuildRootfs(t, BuildOpts{
			Rootfs: FSOpts{
				Path: "oci-archive://" + archivePath,
				Type: kraftfile.SourceTypeOCI,
			},
			Platform: []ocispec.Platform{{OS: "fc", Architecture: "x86_64"}},
			Cmd:      []string{"/from-opts"},
			Env:      kraftfile.Map{{Key: "SHADOWED", Value: "opts"}},
		})
		require.Len(t, imgs, 1)
		require.Equal(t, []string{"/from-opts"}, imgs[0].Image.Config.Cmd)
		require.Equal(t, []string{"FROM_IMAGE=1", "SHADOWED=opts"},
			imgs[0].Image.Config.Env)
	})
}

// TestRomOCIUnikraftImagePadded covers the path buildRoms takes: a ROM must be
// page-aligned or the platform rejects it.
func TestRomOCIUnikraftImagePadded(t *testing.T) {
	srcDir := writeTestDirectory(t)
	archivePath := writeUnikraftOCIArchive(t, srcDir)

	roms, err := Builder{}.buildRoms(t.Context(), BuildOpts{
		Roms: []FSOpts{{
			Path:   "oci-archive://" + archivePath,
			Type:   kraftfile.SourceTypeOCI,
			Format: kraftfile.FsTypeCpio,
			Pad:    4096,
		}},
		Platform: []ocispec.Platform{{OS: "fc", Architecture: "x86_64"}},
	})
	require.NoError(t, err)
	require.Len(t, roms, 1)
	require.Len(t, roms[0], 1)
	t.Cleanup(func() { _ = roms[0][0].Cleanup() })

	_, size, err := roms[0][0].Open(t.Context())
	require.NoError(t, err)
	require.NotZero(t, size)
	require.Zero(t, size%4096, "rom must be padded to page alignment")
}

// TestRootfsOCISinglePlatformImageMultiplePlatforms verifies that a
// single-platform image is not silently reused for every requested platform.
func TestRootfsOCISinglePlatformImageMultiplePlatforms(t *testing.T) {
	srcDir := writeTestDirectory(t)
	archivePath := writeUnikraftOCIArchive(t, srcDir)

	_, err := Builder{}.BuildRootfs(t.Context(), BuildOpts{
		Rootfs: FSOpts{
			Path: "oci-archive://" + archivePath,
			Type: kraftfile.SourceTypeOCI,
		},
		Platform: []ocispec.Platform{
			{OS: "fc", Architecture: "x86_64"},
			{OS: "fc", Architecture: "arm64"},
		},
	})
	require.ErrorContains(t, err, "does not contain platform")
}

func TestRootfsOCIUnikraftImageOtherPlatform(t *testing.T) {
	archivePath := writeUnikraftOCIArchive(t, writeTestDirectory(t))

	_, err := Builder{}.BuildRootfs(t.Context(), BuildOpts{
		Rootfs: FSOpts{
			Path: "oci-archive://" + archivePath,
			Type: kraftfile.SourceTypeOCI,
		},
		Platform: []ocispec.Platform{{OS: "fc", Architecture: "arm64"}},
	})
	require.ErrorContains(t, err, `does not contain platform "fc/arm64"`)
}

func TestRootfsOCIRegularImageNonRegistry(t *testing.T) {
	// Without an initrd component the image is a regular one, which only
	// BuildKit can flatten, and that needs a registry to pull from.
	linux := ocispec.Platform{OS: "linux", Architecture: "amd64"}
	build := func(t *testing.T, path string) {
		t.Helper()
		_, err := Builder{}.BuildRootfs(t.Context(), BuildOpts{
			Rootfs: FSOpts{
				Path:   path,
				Type:   kraftfile.SourceTypeOCI,
				Format: kraftfile.FsTypeCpio,
			},
			Platform: []ocispec.Platform{{OS: "fc", Architecture: "x86_64"}},
		})
		require.ErrorContains(t, err, "must be a registry reference")
	}

	t.Run("no layers", func(t *testing.T) {
		archivePath := filepath.Join(t.TempDir(), "regular-image.tar")
		_, err := imagespec.SaveTarball(t.Context(), archivePath, imagespec.NewImage(imagespec.WithPlatform(linux)))
		require.NoError(t, err)
		build(t, "oci-archive://"+archivePath)
	})

	t.Run("docker", func(t *testing.T) {
		layout := t.TempDir()
		store, err := local.NewStore(layout)
		require.NoError(t, err)
		require.NoError(t, ociindex.NewStoreIndex(layout).Put(writeDockerManifest(t, store, linux), "latest"))
		build(t, "oci-layout://"+layout+":latest")
	})
}

// writeDockerManifest writes to store a linux image of p, which the Docker
// runtime runs, with one tar layer, and returns its manifest.
func writeDockerManifest(t *testing.T, store content.Ingester, p ocispec.Platform) ocispec.Descriptor {
	t.Helper()

	write := func(mediaType string, data []byte) ocispec.Descriptor {
		desc := ocispec.Descriptor{MediaType: mediaType, Digest: digest.FromBytes(data), Size: int64(len(data))}
		require.NoError(t, content.WriteBlob(t.Context(), store, desc.Digest.String(), bytes.NewReader(data), desc))
		return desc
	}
	var layer bytes.Buffer
	tw := tar.NewWriter(&layer)
	require.NoError(t, tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "a", Mode: 0o644, Size: 1}))
	_, err := tw.Write([]byte("a"))
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	config, err := json.Marshal(ocispec.Image{Platform: p})
	require.NoError(t, err)
	mfst, err := json.Marshal(ocispec.Manifest{
		SchemaVersion: 2,
		MediaType:     ocispec.MediaTypeImageManifest,
		Config:        write(ocispec.MediaTypeImageConfig, config),
		Layers:        []ocispec.Descriptor{write(ocispec.MediaTypeImageLayer, layer.Bytes())},
	})
	require.NoError(t, err)
	desc := write(ocispec.MediaTypeImageManifest, mfst)
	desc.Platform = &p
	return desc
}

func TestRootfsOCIMixedImage(t *testing.T) {
	// An index with a Unikraft image for x86_64, and only a regular image for arm64.
	layout := t.TempDir()
	store, err := local.NewStore(layout)
	require.NoError(t, err)
	var cpio bytes.Buffer
	require.NoError(t, buildfs.CreateCPIO(&cpio, os.DirFS(writeTestDirectory(t))))
	unikraft, err := imagespec.SaveManifest(t.Context(), store, "unikraft", imagespec.NewImage(
		imagespec.WithPlatform(ocispec.Platform{OS: "fc", Architecture: "x86_64"}),
		imagespec.WithInitrd(imagespec.NewStaticFile("", cpio.Bytes())),
	))
	require.NoError(t, err)
	docker := writeDockerManifest(t, store, ocispec.Platform{OS: "linux", Architecture: "arm64"})
	index, err := json.Marshal(ocispec.Index{SchemaVersion: 2, MediaType: ocispec.MediaTypeImageIndex, Manifests: []ocispec.Descriptor{unikraft, docker}})
	require.NoError(t, err)
	root := ocispec.Descriptor{MediaType: ocispec.MediaTypeImageIndex, Digest: digest.FromBytes(index), Size: int64(len(index))}
	require.NoError(t, content.WriteBlob(t.Context(), store, root.Digest.String(), bytes.NewReader(index), root))
	require.NoError(t, ociindex.NewStoreIndex(layout).Put(root, "latest"))

	opts := BuildOpts{
		Rootfs:   FSOpts{Path: "oci-layout://" + layout + ":latest", Type: kraftfile.SourceTypeOCI, Format: kraftfile.FsTypeCpio},
		Platform: []ocispec.Platform{{OS: "fc", Architecture: "x86_64"}},
	}
	imgs := runBuildRootfs(t, opts)
	require.Len(t, imgs, 1)
	require.Equal(t, "hello\n", readCpioInitrd(t, imgs[0])["hello.txt"])

	// The regular image of arm64 only needs BuildKit, which reads it from a registry.
	opts.Platform = append(opts.Platform, ocispec.Platform{OS: "fc", Architecture: "arm64"})
	_, err = Builder{}.BuildRootfs(t.Context(), opts)
	require.ErrorContains(t, err, `does not contain platform "fc/arm64"`)
}

func TestPickOCIManifest(t *testing.T) {
	ctx := context.Background()
	store, err := local.NewStore(t.TempDir())
	require.NoError(t, err)

	write := func(mediaType string, v any) ocispec.Descriptor {
		data, err := json.Marshal(v)
		require.NoError(t, err)
		desc := ocispec.Descriptor{MediaType: mediaType, Digest: digest.FromBytes(data), Size: int64(len(data))}
		require.NoError(t, content.WriteBlob(ctx, store, desc.Digest.String(), bytes.NewReader(data), desc))
		return desc
	}
	manifest := func(p ocispec.Platform) ocispec.Descriptor {
		config := write(ocispec.MediaTypeImageConfig, ocispec.Image{Platform: p})
		return write(ocispec.MediaTypeImageManifest, ocispec.Manifest{
			SchemaVersion: 2,
			MediaType:     ocispec.MediaTypeImageManifest,
			Config:        config,
			Layers:        []ocispec.Descriptor{},
		})
	}
	index := func(entries ...ocispec.Descriptor) ocispec.Descriptor {
		return write(ocispec.MediaTypeImageIndex, ocispec.Index{
			SchemaVersion: 2,
			MediaType:     ocispec.MediaTypeImageIndex,
			Manifests:     entries,
		})
	}
	withPlatform := func(desc ocispec.Descriptor, p ocispec.Platform) ocispec.Descriptor {
		desc.Platform = &p
		return desc
	}

	amd64 := ocispec.Platform{OS: "linux", Architecture: "amd64"}
	arm64 := ocispec.Platform{OS: "linux", Architecture: "arm64"}
	armv7 := ocispec.Platform{OS: "linux", Architecture: "arm", Variant: "v7"}
	i386 := ocispec.Platform{OS: "linux", Architecture: "386"}

	amd64Manifest := manifest(amd64)
	arm64Manifest := manifest(arm64)

	for _, tc := range []struct {
		name string
		root ocispec.Descriptor
		want ocispec.Platform
		pick ocispec.Descriptor
	}{
		{name: "single manifest", root: amd64Manifest, want: amd64, pick: amd64Manifest},
		{name: "single manifest of another platform", root: amd64Manifest, want: arm64},
		{name: "entries without platform", root: index(arm64Manifest, amd64Manifest), want: amd64, pick: amd64Manifest},
		{name: "entry with a false platform", root: index(withPlatform(arm64Manifest, amd64)), want: amd64},
		{name: "no fallback to arm", root: index(withPlatform(manifest(armv7), armv7)), want: arm64},
		{name: "no fallback to 386", root: index(withPlatform(manifest(i386), i386)), want: amd64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			desc, config, err := pickOCIManifest(ctx, store, tc.root, tc.want)
			if tc.pick.Digest == "" {
				require.ErrorIs(t, err, errdefs.ErrNotFound)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.pick.Digest, desc.Digest)
			require.Equal(t, tc.want.Architecture, config.Architecture)
		})
	}
}
