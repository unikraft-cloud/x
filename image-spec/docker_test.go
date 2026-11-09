// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package imagespec

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/core/images"
	"github.com/containerd/containerd/v2/plugins/content/local"
	"github.com/containerd/errdefs"
	"github.com/containerd/platforms"
	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zstd"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/require"
	"github.com/unikraft/go-archivefs"
	"github.com/unikraft/go-archivefs/erofs"

	"unikraft.com/x/image-spec/schemes"
	"unikraft.com/x/mergefs"
)

type tarEntry struct {
	hdr  tar.Header
	data string
}

func tarBlob(t *testing.T, entries ...tarEntry) []byte {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		hdr := e.hdr
		hdr.Format = tar.FormatPAX
		hdr.Size = int64(len(e.data))
		if hdr.Mode == 0 {
			hdr.Mode = 0o644
		}
		require.NoError(t, tw.WriteHeader(&hdr))
		_, err := tw.Write([]byte(e.data))
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())
	return buf.Bytes()
}

func writeBlob(t *testing.T, store content.Store, mediaType string, data []byte, annotations map[string]string) ocispec.Descriptor {
	desc := ocispec.Descriptor{MediaType: mediaType, Digest: digest.FromBytes(data), Size: int64(len(data)), Annotations: annotations}
	require.NoError(t, content.WriteBlob(t.Context(), store, desc.Digest.String(), bytes.NewReader(data), desc))
	return desc
}

// dockerImage writes an image for the Docker runtime, with a manifest for each platform to the store in dir, and returns the store and the index.
func dockerImage(t *testing.T, dir string, layerAnnotations map[string]string, plats ...ocispec.Platform) (content.Store, ocispec.Descriptor) {
	store, err := local.NewStore(dir)
	require.NoError(t, err)

	base := tarBlob(t,
		tarEntry{hdr: tar.Header{Typeflag: tar.TypeDir, Name: "bin/", Mode: 0o755}},
		tarEntry{hdr: tar.Header{Typeflag: tar.TypeReg, Name: "bin/sh", Mode: 0o755, PAXRecords: map[string]string{
			"SCHILY.xattr.security.capability": "cap",
		}}, data: "elf"},
		tarEntry{hdr: tar.Header{Typeflag: tar.TypeReg, Name: "etc/old"}, data: "old"},
		tarEntry{hdr: tar.Header{Typeflag: tar.TypeReg, Name: "app/main"}, data: "main"},
	)
	var gz bytes.Buffer
	gw := gzip.NewWriter(&gz)
	_, err = gw.Write(tarBlob(t,
		tarEntry{hdr: tar.Header{Typeflag: tar.TypeReg, Name: "etc/.wh.old"}},
		tarEntry{hdr: tar.Header{Typeflag: tar.TypeReg, Name: "app/.wh.main"}},
	))
	require.NoError(t, err)
	require.NoError(t, gw.Close())
	var zs bytes.Buffer
	zw, err := zstd.NewWriter(&zs)
	require.NoError(t, err)
	_, err = zw.Write(tarBlob(t, tarEntry{hdr: tar.Header{Typeflag: tar.TypeReg, Name: "etc/new"}, data: "new"}))
	require.NoError(t, err)
	require.NoError(t, zw.Close())

	layers := []ocispec.Descriptor{
		writeBlob(t, store, ocispec.MediaTypeImageLayer, base, layerAnnotations),
		writeBlob(t, store, images.MediaTypeDockerSchema2LayerGzip, gz.Bytes(), nil),
		writeBlob(t, store, ocispec.MediaTypeImageLayerZstd, zs.Bytes(), nil),
	}
	var idx ocispec.Index
	idx.SchemaVersion, idx.MediaType = 2, ocispec.MediaTypeImageIndex
	idx.Annotations = map[string]string{ocispec.AnnotationRefName: "test"}
	for _, p := range plats {
		config := writeJSON(t, store, ocispec.MediaTypeImageConfig, ocispec.Image{
			Platform: p,
			Config: ocispec.ImageConfig{
				Entrypoint: []string{"/bin/sh", "-c"},
				Cmd:        []string{"echo hi"},
				WorkingDir: "/app",
				Env:        []string{"PATH=/bin", "PWD=/"},
			},
		})
		mfst := writeJSON(t, store, ocispec.MediaTypeImageManifest, ocispec.Manifest{
			SchemaVersion: 2,
			MediaType:     ocispec.MediaTypeImageManifest,
			Config:        config,
			Layers:        layers,
		})
		mfst.Platform = &p
		idx.Manifests = append(idx.Manifests, mfst)
	}
	return store, writeJSON(t, store, ocispec.MediaTypeImageIndex, idx)
}

var (
	linuxAmd64    = ocispec.Platform{OS: "linux", Architecture: "amd64"}
	linuxArm64    = ocispec.Platform{OS: "linux", Architecture: "arm64", Variant: "v8"}
	linuxAmd64v3  = ocispec.Platform{OS: "linux", Architecture: "amd64", Variant: "v3"}
	kraftcloud    = ocispec.Platform{OS: PlatformKraftcloud, Architecture: ArchitectureIntel}
	kraftcloudArm = ocispec.Platform{OS: PlatformKraftcloud, Architecture: ArchitectureArm}
)

func TestLoadDocker(t *testing.T) {
	// The temporary EROFS image goes to TMPDIR, so that the test sees it.
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	store, desc := dockerImage(t, t.TempDir(), nil, linuxAmd64v3, linuxAmd64, linuxArm64)

	for _, tc := range []struct {
		name string
		want ocispec.Platform
		arch string
	}{
		{"kraftcloud", kraftcloud, ArchitectureIntel},
		{"fc arm64", ocispec.Platform{OS: PlatformFirecracker, Architecture: ArchitectureArm}, ArchitectureArm},
		{"linux", linuxAmd64, ArchitectureIntel},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img, err := LoadContent(t.Context(), store, desc, platforms.Only(tc.want))
			require.NoError(t, err)
			require.Equal(t, RuntimeKindDocker, img.Runtime)
			// Whatever the load asks for, the image converts to kraftcloud, and keeps the rest of its config.
			require.Equal(t, ocispec.Platform{OS: PlatformKraftcloud, Architecture: tc.arch}, img.Image.Platform)
			require.Equal(t, []string{"/bin/sh", "-c"}, img.Image.Config.Entrypoint)
			require.Equal(t, "test", img.IndexAnnotations[ocispec.AnnotationRefName])
			desc, _ := img.Initrd.Source()
			require.Empty(t, desc.Digest)

			data := readInitrd(t, img.Initrd)
			again := readInitrd(t, img.Initrd)
			require.True(t, bytes.Equal(data, again), "all opens read the same image")

			fsys, err := erofs.Open(bytes.NewReader(data))
			require.NoError(t, err)
			for name, want := range map[string]string{"bin/sh": "elf", "etc/new": "new"} {
				got, err := fs.ReadFile(fsys, name)
				require.NoError(t, err)
				require.Equal(t, want, string(got))
			}
			for _, name := range []string{"etc/old", "app/main"} {
				_, err := fs.Stat(fsys, name)
				require.ErrorIs(t, err, fs.ErrNotExist, name)
			}
			fi, err := fs.Stat(fsys, "bin/sh")
			require.NoError(t, err)
			xattrs, err := archivefs.GetXattrs(fi.Sys())
			require.NoError(t, err)
			require.Equal(t, "cap", xattrs["security.capability"])

			require.NoError(t, img.Close())
			left, err := filepath.Glob(filepath.Join(tmp, "rootfs-*"))
			require.NoError(t, err)
			require.Empty(t, left, "Close must remove the EROFS image")
		})
	}

	all, err := LoadAllContent(t.Context(), store, desc, platforms.Only(ocispec.Platform{OS: PlatformQemu, Architecture: ArchitectureIntel}))
	require.NoError(t, err)
	require.Len(t, all, 1)
	require.Equal(t, kraftcloud, all[0].Image.Platform)
	require.NoError(t, all[0].Close())

	_, err = LoadContent(t.Context(), store, desc, platforms.Only(ocispec.Platform{OS: PlatformKraftcloud, Architecture: "riscv64"}))
	require.ErrorIs(t, err, errdefs.ErrNotFound)
}

func TestLoadDockerPlatformChoice(t *testing.T) {
	t.Parallel()

	store, desc := dockerImage(t, t.TempDir(), nil, linuxAmd64v3, linuxAmd64, linuxArm64)

	// A variant that no Unikraft platform runs is skipped, also by a matcher that matches it.
	img, err := LoadContent(t.Context(), store, desc, Platforms())
	require.NoError(t, err)
	require.Equal(t, kraftcloud, img.Image.Platform)
	require.NoError(t, img.Close())
	for _, p := range []platforms.MatchComparer{Platforms(), nil} {
		all, err := LoadAllContent(t.Context(), store, desc, p)
		require.NoError(t, err)
		require.Len(t, all, 2)
		for _, img := range all {
			require.NoError(t, img.Close())
		}
	}

	// The preference of the matcher between Unikraft platforms picks between linux images too, whatever the order of the index.
	prefer := platforms.Ordered(kraftcloudArm, kraftcloud)
	img, err = LoadContent(t.Context(), store, desc, prefer)
	require.NoError(t, err)
	require.Equal(t, kraftcloudArm, img.Image.Platform)
	require.NoError(t, img.Close())
	require.True(t, DockerPlatforms(prefer).Less(linuxArm64, linuxAmd64))
	require.False(t, DockerPlatforms(prefer).Less(linuxAmd64, linuxArm64))
}

func TestLoadDockerManifest(t *testing.T) {
	t.Parallel()

	// The root descriptor is a manifest, so the loader does not check its platform.
	store, idx := dockerImage(t, t.TempDir(), nil, linuxAmd64)
	blob, err := content.ReadBlob(t.Context(), store, idx)
	require.NoError(t, err)
	var index ocispec.Index
	require.NoError(t, json.Unmarshal(blob, &index))
	mfst := index.Manifests[0]
	mfst.Platform = nil

	img, err := LoadContent(t.Context(), store, mfst, platforms.Only(kraftcloud))
	require.NoError(t, err)
	require.Equal(t, RuntimeKindDocker, img.Runtime)
	require.NotNil(t, img.Initrd)
	require.NoError(t, img.Close())

	all, err := LoadAllContent(t.Context(), store, mfst, platforms.Only(kraftcloud))
	require.NoError(t, err)
	require.Len(t, all, 1)
	require.NotNil(t, all[0].Initrd)
	require.NoError(t, all[0].Close())

	img, err = LoadContent(t.Context(), store, mfst, platforms.Only(linuxAmd64))
	require.NoError(t, err)
	require.Equal(t, RuntimeKindDocker, img.Runtime)
	require.NotNil(t, img.Initrd)
	require.Equal(t, kraftcloud, img.Image.Platform)
	require.NoError(t, img.Close())

	// The load normalizes the variant of the config, from an index and from a manifest.
	for _, variant := range []string{"v8.0", "8"} {
		store, idx := dockerImage(t, t.TempDir(), nil, ocispec.Platform{OS: "linux", Architecture: "arm64", Variant: variant})
		var index ocispec.Index
		require.NoError(t, json.Unmarshal(readBlob(t, store, idx), &index))
		for _, desc := range []ocispec.Descriptor{idx, index.Manifests[0]} {
			img, err := LoadContent(t.Context(), store, desc, platforms.Only(kraftcloudArm))
			require.NoError(t, err, variant)
			require.Equal(t, RuntimeKindDocker, img.Runtime, variant)
			require.NotNil(t, img.Initrd, variant)
			require.NoError(t, img.Close())
		}
	}
}

func TestLoadPrefersUnikraft(t *testing.T) {
	t.Parallel()

	store, idx := dockerImage(t, t.TempDir(), nil, linuxAmd64, linuxArm64)
	var dockerIndex ocispec.Index
	require.NoError(t, json.Unmarshal(readBlob(t, store, idx), &dockerIndex))
	unikraft, err := SaveManifest(t.Context(), store, "unikraft", unikraftImage(kraftcloud))
	require.NoError(t, err)
	entries := append(slices.Clone(dockerIndex.Manifests), unikraft)

	// Whatever the order of the index, and with or without its platforms, the Unikraft image comes first.
	for _, order := range [][]int{{0, 1, 2}, {2, 0, 1}, {1, 2, 0}, {0, 2, 1}} {
		for _, labelled := range []bool{true, false} {
			name := fmt.Sprint(order, labelled)
			var manifests []ocispec.Descriptor
			for _, i := range order {
				e := entries[i]
				if !labelled {
					e.Platform = nil
				}
				manifests = append(manifests, e)
			}
			root := writeJSON(t, store, ocispec.MediaTypeImageIndex, ocispec.Index{SchemaVersion: 2, MediaType: ocispec.MediaTypeImageIndex, Manifests: manifests})

			for _, p := range []platforms.MatchComparer{platforms.Only(kraftcloud), Platforms(), platforms.Any(kraftcloud, linuxAmd64)} {
				img, err := LoadContent(t.Context(), store, root, p)
				require.NoError(t, err, name)
				require.Equal(t, RuntimeKindUnikraft, img.Runtime, name)
				require.NoError(t, img.Close())
			}

			// LoadAll keeps the Docker image of an architecture that no Unikraft image has.
			all, err := LoadAllContent(t.Context(), store, root, platforms.Any(kraftcloud, kraftcloudArm))
			require.NoError(t, err, name)
			got := map[string]RuntimeKind{}
			for _, img := range all {
				got[img.Image.Architecture] = img.Runtime
				require.NoError(t, img.Close())
			}
			require.Equal(t, map[string]RuntimeKind{ArchitectureIntel: RuntimeKindUnikraft, ArchitectureArm: RuntimeKindDocker}, got, name)
		}
	}
}

func TestLoadNotDocker(t *testing.T) {
	t.Parallel()

	// An image of a Unikraft platform is no Docker image, also with only tar layers, and its other layers fail the load.
	store, desc := dockerImage(t, t.TempDir(), map[string]string{AnnotationKernelInitrdPath: "/initrd"}, kraftcloud)
	_, err := LoadContent(t.Context(), store, desc, platforms.Only(kraftcloud))
	require.ErrorContains(t, err, "is not a kernel, an initrd or a ROM")
}

func TestSaveDocker(t *testing.T) {
	t.Parallel()

	store, desc := dockerImage(t, t.TempDir(), nil, linuxAmd64)
	converts := 0
	count := WithRootfs(t.TempDir(), func(ctx context.Context, dst *os.File, layers []mergefs.Layer, opts ...mergefs.Option) error {
		converts++
		return mergefs.EROFS(ctx, dst, layers, opts...)
	})
	img, err := LoadContent(t.Context(), store, desc, platforms.Only(kraftcloud), count)
	require.NoError(t, err)

	// The save writes a kernel-less kraftcloud image, whose initrd is the converted rootfs.
	saved, err := SaveManifest(t.Context(), store, "saved", img)
	require.NoError(t, err)
	require.Equal(t, 1, converts)
	require.Equal(t, &kraftcloud, saved.Platform)

	again, err := LoadContent(t.Context(), store, saved, platforms.Only(kraftcloud), count)
	require.NoError(t, err)
	require.Equal(t, RuntimeKindUnikraft, again.Runtime)
	require.Nil(t, again.Kernel)
	require.Equal(t, readInitrd(t, img.Initrd), readInitrd(t, again.Initrd))
	require.Equal(t, 1, converts, "the initrd converts once")
	require.Equal(t, img.Image.Config, again.Image.Config)

	// After the conversion, a save keeps the image.
	resaved, err := SaveManifest(t.Context(), store, "resaved", again)
	require.NoError(t, err)
	require.Equal(t, saved.Digest, resaved.Digest)
	require.NoError(t, img.Close())
	require.NoError(t, again.Close())
}

func TestLoadDockerMergeOptions(t *testing.T) {
	t.Parallel()

	// Limits are opt-in: the conversion only keeps to the ones that the load gives it.
	store, desc := dockerImage(t, t.TempDir(), nil, linuxAmd64)
	img, err := LoadContent(t.Context(), store, desc, platforms.Only(kraftcloud), WithRootfs(t.TempDir(), nil), WithMergeOptions(mergefs.WithMaxSize(1)))
	require.NoError(t, err)
	_, _, err = img.Initrd.Open(t.Context())
	require.ErrorIs(t, err, mergefs.ErrTooLarge)
	require.NoError(t, img.Close())
}

func TestLoadDockerCPIO(t *testing.T) {
	t.Parallel()

	layout, tmp := t.TempDir(), t.TempDir()
	_, desc := dockerImage(t, layout, nil, linuxAmd64)
	cpio := WithRootfs(tmp, func(ctx context.Context, dst *os.File, layers []mergefs.Layer, opts ...mergefs.Option) error {
		return mergefs.CPIO(ctx, dst, layers, opts...)
	})
	res := Resolved{Location: Location{Scheme: schemes.OCILayout, Path: layout}, Descriptor: desc}
	img, err := NewAccessor().Load(t.Context(), res, platforms.Only(kraftcloud), cpio)
	require.NoError(t, err)

	data := readInitrd(t, img.Initrd)
	require.Equal(t, "070701", string(data[:6]))
	left, err := os.ReadDir(tmp)
	require.NoError(t, err)
	require.Len(t, left, 1, "the rootfs is in the directory of the option")
	require.NoError(t, img.Close())
	left, err = os.ReadDir(tmp)
	require.NoError(t, err)
	require.Empty(t, left)
}

func TestLoadDockerError(t *testing.T) {
	t.Parallel()

	// The config of the only linux manifest is not JSON, and Load must say so.
	store, err := local.NewStore(t.TempDir())
	require.NoError(t, err)
	config := writeBlob(t, store, ocispec.MediaTypeImageConfig, []byte("not json"), nil)
	mfst := writeJSON(t, store, ocispec.MediaTypeImageManifest, ocispec.Manifest{
		SchemaVersion: 2,
		MediaType:     ocispec.MediaTypeImageManifest,
		Config:        config,
		Layers:        []ocispec.Descriptor{writeBlob(t, store, ocispec.MediaTypeImageLayer, tarBlob(t), nil)},
	})
	mfst.Platform = &linuxAmd64
	idx := writeJSON(t, store, ocispec.MediaTypeImageIndex, ocispec.Index{
		SchemaVersion: 2,
		MediaType:     ocispec.MediaTypeImageIndex,
		Manifests:     []ocispec.Descriptor{mfst},
	})
	_, err = LoadContent(t.Context(), store, idx, platforms.Only(kraftcloud))
	require.ErrorContains(t, err, config.Digest.String())
}

func readInitrd(t *testing.T, f File) []byte {
	rc, size, err := f.Open(context.Background())
	require.NoError(t, err)
	defer func() { require.NoError(t, rc.Close()) }()
	data, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.Equal(t, size, int64(len(data)))
	return data
}

func TestRuntimeOf(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		plat ocispec.Platform
		want RuntimeKind
		ok   bool
	}{
		{kraftcloud, RuntimeKindUnikraft, true},
		{fcArm, RuntimeKindUnikraft, true},
		{ocispec.Platform{OS: PlatformQemu, Architecture: ArchitectureIntel}, RuntimeKindUnikraft, true},
		{linuxAmd64, RuntimeKindDocker, true},
		{linuxAmd64v3, RuntimeKindDocker, true},
		{ocispec.Platform{OS: "windows", Architecture: "amd64"}, 0, false},
		{ocispec.Platform{OS: "unknown", Architecture: "unknown"}, 0, false},
		{ocispec.Platform{Architecture: "amd64"}, 0, false},
	} {
		kind, ok := RuntimeOf(tc.plat)
		require.Equal(t, tc.ok, ok, platforms.Format(tc.plat))
		require.Equal(t, tc.want, kind, platforms.Format(tc.plat))
	}
}

func TestValidateManifest(t *testing.T) {
	t.Parallel()

	tarLayer := ocispec.Descriptor{MediaType: ocispec.MediaTypeImageLayerGzip}
	part := ocispec.Descriptor{MediaType: ocispec.MediaTypeImageLayer, Annotations: map[string]string{AnnotationKernelInitrdPath: WellKnownInitrdPath}}
	rom := ocispec.Descriptor{MediaType: MediaTypeRom}
	for name, tc := range map[string]struct {
		kind   RuntimeKind
		layers []ocispec.Descriptor
		err    string
	}{
		"unikraft parts":         {RuntimeKindUnikraft, []ocispec.Descriptor{part, rom}, ""},
		"unikraft tar layer":     {RuntimeKindUnikraft, []ocispec.Descriptor{part, tarLayer}, "is not a kernel, an initrd or a ROM"},
		"docker tar layers":      {RuntimeKindDocker, []ocispec.Descriptor{tarLayer, tarLayer}, ""},
		"docker plain layer":     {RuntimeKindDocker, []ocispec.Descriptor{{MediaType: images.MediaTypeDockerSchema2Layer}}, ""},
		"docker with a part":     {RuntimeKindDocker, []ocispec.Descriptor{tarLayer, part}, ""},
		"docker no layers":       {RuntimeKindDocker, nil, "no layers"},
		"docker rom":             {RuntimeKindDocker, []ocispec.Descriptor{tarLayer, rom}, "is not a tar layer"},
		"docker encrypted layer": {RuntimeKindDocker, []ocispec.Descriptor{{MediaType: ocispec.MediaTypeImageLayerGzip + "+encrypted"}}, "is not a tar layer"},
	} {
		err := tc.kind.ValidateManifest(ocispec.Manifest{Layers: tc.layers})
		if tc.err == "" {
			require.NoError(t, err, name)
			continue
		}
		require.ErrorContains(t, err, tc.err, name)
	}
}

func TestDockerPlatforms(t *testing.T) {
	intel := DockerPlatforms(platforms.Only(kraftcloud))
	arm := DockerPlatforms(platforms.Only(kraftcloudArm))
	for _, tc := range []struct {
		m    platforms.MatchComparer
		p    ocispec.Platform
		want bool
	}{
		{intel, ocispec.Platform{OS: "linux", Architecture: "amd64"}, true},
		{intel, ocispec.Platform{OS: "linux", Architecture: "amd64", Variant: "v1"}, true},
		{intel, ocispec.Platform{OS: "linux", Architecture: "x86_64"}, true},
		{intel, ocispec.Platform{OS: "linux", Architecture: "amd64", Variant: "v3"}, false},
		{intel, ocispec.Platform{OS: "linux", Architecture: "arm64"}, false},
		{intel, ocispec.Platform{OS: "windows", Architecture: "amd64"}, false},
		{intel, ocispec.Platform{Architecture: "amd64"}, false},
		{arm, ocispec.Platform{OS: "linux", Architecture: "arm64"}, true},
		{arm, ocispec.Platform{OS: "linux", Architecture: "arm64", Variant: "v8"}, true},
		{arm, ocispec.Platform{OS: "linux", Architecture: "arm64", Variant: "v8.0"}, true},
		{arm, ocispec.Platform{OS: "linux", Architecture: "arm64", Variant: "8"}, true},
		{arm, ocispec.Platform{OS: "linux", Architecture: "aarch64"}, true},
		{arm, ocispec.Platform{OS: "linux", Architecture: "arm64", Variant: "v9"}, false},
		{arm, ocispec.Platform{OS: "linux", Architecture: "amd64"}, false},
	} {
		require.Equal(t, tc.want, tc.m.Match(tc.p), platforms.Format(tc.p))
	}
}

func TestLoadMissingBlob(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		plats     []ocispec.Platform
		noPlat    bool // the index entries have no platform, so the load reads each config
		wantError string
	}{
		{name: "matched manifest", plats: []ocispec.Platform{kraftcloud, linuxAmd64}},
		{name: "matched manifest without index platforms", plats: []ocispec.Platform{kraftcloud, linuxAmd64}, noPlat: true},
		{name: "docker manifest", plats: []ocispec.Platform{linuxAmd64}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The config of the first manifest is missing, and the load must report it, not load another image.
			store, idx := dockerImage(t, t.TempDir(), nil, tc.plats...)
			var index ocispec.Index
			require.NoError(t, json.Unmarshal(readBlob(t, store, idx), &index))
			var mfst ocispec.Manifest
			require.NoError(t, json.Unmarshal(readBlob(t, store, index.Manifests[0]), &mfst))
			require.NoError(t, store.Delete(t.Context(), mfst.Config.Digest))
			if tc.noPlat {
				for i := range index.Manifests {
					index.Manifests[i].Platform = nil
				}
				idx = writeJSON(t, store, ocispec.MediaTypeImageIndex, index)
			}
			_, err := LoadAllContent(t.Context(), store, idx, platforms.Only(kraftcloud))
			require.ErrorIs(t, err, errdefs.ErrNotFound)
			require.NotContains(t, err.Error(), "no match for platform")
			_, err = LoadContent(t.Context(), store, idx, platforms.Only(kraftcloud))
			require.ErrorIs(t, err, errdefs.ErrNotFound)
			require.NotContains(t, err.Error(), "no match for platform")
			require.ErrorContains(t, err, mfst.Config.Digest.String())
		})
	}
}

func readBlob(t *testing.T, store content.Provider, desc ocispec.Descriptor) []byte {
	data, err := content.ReadBlob(t.Context(), store, desc)
	require.NoError(t, err)
	return data
}

func TestLoadDockerOSFeatures(t *testing.T) {
	t.Parallel()

	// OS features in the config neither stop a load nor stay in the kraftcloud platform of the image.
	withFeatures := linuxAmd64
	withFeatures.OSFeatures = []string{"x"}
	store, desc := dockerImage(t, t.TempDir(), nil, withFeatures)
	for _, p := range []platforms.MatchComparer{platforms.Any(kraftcloud, linuxAmd64), platforms.Only(kraftcloud)} {
		img, err := LoadContent(t.Context(), store, desc, p)
		require.NoError(t, err)
		require.NotNil(t, img.Initrd)
		require.Equal(t, kraftcloud, img.Image.Platform)
		require.NoError(t, img.Close())
	}
}

func TestSaveDockerRoundTrip(t *testing.T) {
	t.Parallel()

	kc := platforms.Only(kraftcloud)
	// Each save writes the converted image, which loads as a Unikraft image with the same initrd.
	for name, roundTrip := range map[string]func(t *testing.T, img *Image) *Image{
		"layout": func(t *testing.T, img *Image) *Image {
			dir := t.TempDir()
			saved, err := SaveOCILayout(t.Context(), dir, "x", img)
			require.NoError(t, err)
			again, err := LoadOCILayout(t.Context(), dir, saved, kc, WithRootfs(t.TempDir(), nil))
			require.NoError(t, err)
			return again
		},
		"tarball": func(t *testing.T, img *Image) *Image {
			path := filepath.Join(t.TempDir(), "image.tar")
			saved, err := SaveTarball(t.Context(), path, img)
			require.NoError(t, err)
			again, err := LoadTarball(t.Context(), path, saved, kc, WithRootfs(t.TempDir(), nil))
			require.NoError(t, err)
			return again
		},
		"store": func(t *testing.T, img *Image) *Image {
			dst, err := local.NewStore(t.TempDir())
			require.NoError(t, err)
			saved, err := SaveContent(t.Context(), dst, "x", img)
			require.NoError(t, err)
			again, err := LoadContent(t.Context(), dst, saved, kc, WithRootfs(t.TempDir(), nil))
			require.NoError(t, err)
			return again
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			store, desc := dockerImage(t, t.TempDir(), nil, linuxAmd64)
			img, err := LoadContent(t.Context(), store, desc, kc, WithRootfs(t.TempDir(), nil))
			require.NoError(t, err)
			defer img.Close()
			require.Equal(t, RuntimeKindDocker, img.Runtime)

			again := roundTrip(t, img)
			defer again.Close()
			require.Equal(t, RuntimeKindUnikraft, again.Runtime)
			require.Equal(t, readInitrd(t, img.Initrd), readInitrd(t, again.Initrd))
		})
	}
}

// layerBlob is a layer blob that records if it was closed.
type layerBlob struct {
	*bytes.Reader
	closed bool
}

func (b *layerBlob) Close() error { b.closed = true; return nil }

func TestTarLayer(t *testing.T) {
	t.Parallel()

	data := tarBlob(t, tarEntry{hdr: tar.Header{Typeflag: tar.TypeReg, Name: "a"}, data: "1"})
	for name, compress := range map[string]func(io.Writer) io.WriteCloser{
		"plain": nil,
		"gzip":  func(w io.Writer) io.WriteCloser { return gzip.NewWriter(w) },
		"zstd": func(w io.Writer) io.WriteCloser {
			z, err := zstd.NewWriter(w)
			require.NoError(t, err)
			return z
		},
	} {
		t.Run(name, func(t *testing.T) {
			blob := data
			if compress != nil {
				var buf bytes.Buffer
				w := compress(&buf)
				_, err := w.Write(data)
				require.NoError(t, err)
				require.NoError(t, w.Close())
				blob = buf.Bytes()
			}
			b := &layerBlob{Reader: bytes.NewReader(blob)}
			f, err := mergefs.Merge(t.Context(), []mergefs.Layer{TarLayer(func() (io.ReadCloser, error) { return b, nil })}, mergefs.InMemory())
			require.NoError(t, err)
			got, err := fs.ReadFile(f, "a")
			require.NoError(t, err)
			require.Equal(t, "1", string(got))
			require.Zero(t, b.Len(), "a verifying reader needs the blob read to the end")
			require.True(t, b.closed)
		})
	}

	t.Run("corrupt", func(t *testing.T) {
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		_, err := w.Write(data)
		require.NoError(t, err)
		require.NoError(t, w.Close())
		b := &layerBlob{Reader: bytes.NewReader(buf.Bytes()[:buf.Len()/2])}
		_, err = mergefs.Merge(t.Context(), []mergefs.Layer{TarLayer(func() (io.ReadCloser, error) { return b, nil })}, mergefs.InMemory())
		require.Error(t, err)
		require.True(t, b.closed)
	})
}

// stallingBlob blocks after its data until it is closed, as a stalled download.
type stallingBlob struct {
	*bytes.Reader
	done chan struct{}
	once sync.Once
}

func (s *stallingBlob) Read(p []byte) (int, error) {
	if n, err := s.Reader.Read(p); err != io.EOF {
		return n, err
	}
	<-s.done
	return 0, io.ErrClosedPipe
}

func (s *stallingBlob) Close() error {
	s.once.Do(func() { close(s.done) })
	return nil
}

func TestTarLayerStalledBlob(t *testing.T) {
	t.Parallel()

	// A block that is not a tar header, then a download that stalls.
	var buf bytes.Buffer
	z, err := zstd.NewWriter(&buf)
	require.NoError(t, err)
	_, err = z.Write(bytes.Repeat([]byte{0xff}, 512))
	require.NoError(t, err)
	require.NoError(t, z.Close())
	b := &stallingBlob{Reader: bytes.NewReader(buf.Bytes()), done: make(chan struct{})}

	errc := make(chan error, 1)
	go func() {
		_, err := mergefs.Merge(context.Background(), []mergefs.Layer{TarLayer(func() (io.ReadCloser, error) { return b, nil })}, mergefs.InMemory())
		errc <- err
	}()
	select {
	case err := <-errc:
		require.Error(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("the merge waits for the stalled blob")
	}
}
