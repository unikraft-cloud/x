// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package imagespec

import (
	"archive/tar"
	"bytes"
	"cmp"
	"io"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/core/remotes"
	"github.com/containerd/containerd/v2/plugins/content/local"
	"github.com/containerd/platforms"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/require"

	"unikraft.com/x/image-spec/ociindex"
	"unikraft.com/x/image-spec/schemes"
)

// unikraftImage returns an image of platform p with a kernel, an initrd and what opts add.
func unikraftImage(p ocispec.Platform, opts ...NewImageOpt) *Image {
	created := time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC)
	return NewImage(append([]NewImageOpt{
		WithPlatform(p),
		WithImageConfig(ocispec.ImageConfig{Cmd: []string{"/app", "--" + p.Architecture}, Env: []string{"A=1"}}),
		WithImageMetadata(ImageMetadata{Created: &created, Author: "Unikraft"}),
		WithKernel(NewStaticFile("kernel", []byte("kernel for "+p.Architecture))),
		WithInitrd(NewStaticFile("initrd", []byte("initrd for "+p.Architecture))),
	}, opts...)...)
}

var (
	fcIntel = ocispec.Platform{OS: "fc", Architecture: ArchitectureIntel}
	fcArm   = ocispec.Platform{OS: "fc", Architecture: ArchitectureArm}
)

// loadedImage is what a load gives of an image, without where it came from.
type loadedImage struct {
	Manifest         ocispec.Descriptor
	Config           *ocispec.Image
	Annotations      map[string]string
	IndexAnnotations map[string]string
	Runtime          RuntimeKind
	Kernel           ocispec.Descriptor
	KernelDebug      ocispec.Descriptor
	Initrd           ocispec.Descriptor
	Roms             []ocispec.Descriptor
	Compression      Compression
}

func loadedImages(t *testing.T, imgs []*Image) []loadedImage {
	t.Helper()

	source := func(f File) ocispec.Descriptor {
		if f == nil {
			return ocispec.Descriptor{}
		}
		desc, _ := f.Source()
		require.NotEmpty(t, desc.Digest, f.Path())
		return desc
	}
	loaded := make([]loadedImage, 0, len(imgs))
	for _, img := range imgs {
		l := loadedImage{
			Manifest:         img.ManifestDescriptor,
			Config:           img.Image,
			Annotations:      img.Annotations,
			IndexAnnotations: img.IndexAnnotations,
			Runtime:          img.Runtime,
			Kernel:           source(img.Kernel),
			KernelDebug:      source(img.KernelDebug),
			Initrd:           source(img.Initrd),
			Compression:      img.Compression,
		}
		for _, rom := range img.Roms {
			l.Roms = append(l.Roms, source(rom))
		}
		loaded = append(loaded, l)
	}
	return loaded
}

// parts returns the content of the kernel, the kernel debug image, the initrd and the ROMs of img, "" for a missing part.
func parts(t *testing.T, img *Image) []string {
	t.Helper()

	var got []string
	for _, f := range append([]File{img.Kernel, img.KernelDebug, img.Initrd}, img.Roms...) {
		if f == nil {
			got = append(got, "")
			continue
		}
		got = append(got, string(readInitrd(t, f)))
	}
	return got
}

func TestLoadSaveLoad(t *testing.T) {
	_, host, resolver := startTestRegistry(t)

	// docker loads a Docker image for platform, from a store with its manifests for linux.
	docker := func(platform ocispec.Platform) func(t *testing.T) []*Image {
		return func(t *testing.T) []*Image {
			store, desc := dockerImage(t, t.TempDir(), nil, linuxAmd64)
			imgs, err := LoadAllContent(t.Context(), store, desc, platforms.Only(platform))
			require.NoError(t, err)
			return imgs
		}
	}
	kinds := map[string]struct {
		images   func(t *testing.T) []*Image
		platform platforms.MatchComparer
	}{
		"every part and annotation": {images: func(*testing.T) []*Image {
			img := unikraftImage(fcIntel,
				WithDebugKernel(NewStaticFile("kernel.dbg", []byte("debug kernel"))),
				WithRom(NewStaticFile("rom0", []byte("first rom"))),
				WithRom(NewStaticFile("rom1", []byte("second rom"))),
			)
			img.Annotations[AnnotationName] = "app"
			img.IndexAnnotations = map[string]string{AnnotationBuildID: "42"}
			return []*Image{img}
		}},
		"multi-platform": {images: func(*testing.T) []*Image {
			return []*Image{unikraftImage(fcIntel), unikraftImage(fcArm)}
		}},
		"docker for linux":      {images: docker(linuxAmd64), platform: platforms.Only(kraftcloud)},
		"docker for kraftcloud": {images: docker(kraftcloud), platform: platforms.Only(kraftcloud)},
		"zstd": {images: func(*testing.T) []*Image {
			img := unikraftImage(fcIntel,
				WithDebugKernel(NewStaticFile("kernel.dbg", []byte("debug kernel"))),
				WithRom(NewStaticFile("rom0", []byte("first rom"))),
			)
			img.Compression = CompressionZstd
			return []*Image{img}
		}},
	}
	// Each backend saves the images, and loads them again for the platform.
	backends := map[string]func(t *testing.T, name string, imgs []*Image, platform platforms.MatchComparer) (digest.Digest, []*Image){
		"layout": func(t *testing.T, name string, imgs []*Image, platform platforms.MatchComparer) (digest.Digest, []*Image) {
			return saveLoad(t, resolver, &Location{Scheme: schemes.OCILayout, Path: t.TempDir() + ":" + name}, imgs, platform)
		},
		"tarball": func(t *testing.T, name string, imgs []*Image, platform platforms.MatchComparer) (digest.Digest, []*Image) {
			return saveLoad(t, resolver, &Location{Scheme: schemes.OCIArchive, Path: filepath.Join(t.TempDir(), name+".tar")}, imgs, platform)
		},
		"registry": func(t *testing.T, name string, imgs []*Image, platform platforms.MatchComparer) (digest.Digest, []*Image) {
			return saveLoad(t, resolver, &Location{Scheme: schemes.OCI, Path: host + "/acme/" + name + ":v1"}, imgs, platform)
		},
		"store": func(t *testing.T, name string, imgs []*Image, platform platforms.MatchComparer) (digest.Digest, []*Image) {
			store, err := local.NewStore(t.TempDir())
			require.NoError(t, err)
			desc, err := SaveContent(t.Context(), store, name, imgs...)
			require.NoError(t, err)
			loaded, err := LoadAllContent(t.Context(), store, desc, platform)
			require.NoError(t, err)
			return desc.Digest, loaded
		},
	}

	for kind, tc := range kinds {
		for backend, saveLoad := range backends {
			t.Run(kind+"/"+backend, func(t *testing.T) {
				platform := cmp.Or[platforms.MatchComparer](tc.platform, platforms.All)
				images := tc.images(t)
				saved, first := saveLoad(t, "first", images, platform)
				again, second := saveLoad(t, "second", first, platform)

				require.Equal(t, saved, again)
				if tc.platform == nil {
					for i, want := range images {
						require.Equal(t, want.Compression, first[i].Compression)
						require.Equal(t, parts(t, want), parts(t, first[i]))
						for _, part := range []File{first[i].Kernel, first[i].KernelDebug, first[i].Initrd} {
							if part != nil {
								desc, _ := part.Source()
								require.Equal(t, want.Compression == CompressionZstd, desc.MediaType == ocispec.MediaTypeImageLayerZstd)
							}
						}
					}
				}
				require.Equal(t, loadedImages(t, first), loadedImages(t, second))
				if tc.platform != nil {
					// The save of a Docker image writes the kraftcloud image that it converts to.
					for i, img := range images {
						require.Equal(t, RuntimeKindUnikraft, first[i].Runtime)
						require.Equal(t, img.Image.Config, first[i].Image.Config)
						require.Equal(t, readInitrd(t, img.Initrd), readInitrd(t, first[i].Initrd))
					}
				}
				for _, img := range slices.Concat(images, first, second) {
					require.NoError(t, img.Close())
				}
			})
		}
	}
}

// saveLoad saves imgs to dest with an accessor of resolver, and loads them again for the platform.
func saveLoad(t *testing.T, resolver remotes.Resolver, dest *Location, imgs []*Image, platform platforms.MatchComparer) (digest.Digest, []*Image) {
	t.Helper()

	a := NewAccessor(WithResolver(resolver))
	saved, err := a.Save(t.Context(), dest, imgs...)
	require.NoError(t, err)
	loaded, err := a.LoadAll(t.Context(), saved, platform)
	require.NoError(t, err)
	return saved.Descriptor.Digest, loaded
}

func TestSaveKeepsPartPaths(t *testing.T) {
	ctx := t.Context()
	read := func(f File) string {
		rc, _, err := f.Open(ctx)
		require.NoError(t, err)
		defer rc.Close()
		data, err := io.ReadAll(rc)
		require.NoError(t, err)
		return string(data)
	}

	t.Run("a copied part keeps the path in its source layer", func(t *testing.T) {
		dir := t.TempDir()
		store := mustStore(t, dir)
		parts := []struct{ annotation, path string }{
			{AnnotationKernelPath, "/boot/kernel"},
			{AnnotationKernelDbgPath, "/boot/kernel.dbg"},
			{AnnotationKernelInitrdPath, "/boot/initrd"},
		}
		var layers []ocispec.Descriptor
		for _, p := range parts {
			tarball := tarBlob(t, tarEntry{hdr: tar.Header{Name: p.path[1:]}, data: p.annotation})
			layers = append(layers, writeBlob(t, store, ocispec.MediaTypeImageLayer, tarball, map[string]string{p.annotation: p.path}))
		}
		config := writeJSON(t, store, ocispec.MediaTypeImageConfig, ocispec.Image{Platform: fcIntel})
		src := Resolved{
			Location:   Location{Scheme: schemes.OCILayout, Path: dir},
			Descriptor: writeJSON(t, store, ocispec.MediaTypeImageManifest, ocispec.Manifest{MediaType: ocispec.MediaTypeImageManifest, Config: config, Layers: layers}),
		}
		a := NewAccessor()

		for i := range 2 {
			loaded, err := a.LoadAll(ctx, src, platforms.All)
			require.NoError(t, err)
			for j, part := range []File{loaded[0].Kernel, loaded[0].KernelDebug, loaded[0].Initrd} {
				require.Equal(t, parts[j].path, part.Path(), "load %d", i)
				require.Equal(t, parts[j].annotation, read(part), "load %d", i)
			}
			src, err = a.Save(ctx, &Location{Scheme: schemes.OCILayout, Path: t.TempDir() + ":v1"}, loaded...)
			require.NoError(t, err)
			require.NoError(t, loaded[0].Close())
		}
	})

	t.Run("a part whose source has no path goes to the well-known path", func(t *testing.T) {
		dir := t.TempDir()
		store := mustStore(t, dir)
		blob := writeBlob(t, store, MediaTypeRom, []byte("kernel"), nil)
		a := NewAccessor()
		saved, err := a.Save(ctx, &Location{Scheme: schemes.OCILayout, Path: dir + ":v1"}, NewImage(WithPlatform(fcIntel), WithKernel(NewContentStoreFile(store, blob, ""))))
		require.NoError(t, err)
		img, err := a.Load(ctx, saved, platforms.All)
		require.NoError(t, err)
		defer img.Close()
		require.Equal(t, WellKnownKernelPath, img.Kernel.Path())
		require.Equal(t, "kernel", read(img.Kernel))
	})
}

func TestSaveKeepsEdits(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	a := NewAccessor()

	saved, err := a.Save(ctx, &Location{Scheme: schemes.OCILayout, Path: dir + ":v1"}, unikraftImage(fcIntel))
	require.NoError(t, err)
	img, err := a.Load(ctx, saved, platforms.Only(fcIntel))
	require.NoError(t, err)
	kernel, _ := img.Kernel.Source()

	img.Image.Config.Env = append(img.Image.Config.Env, "EDITED=1")
	img.Annotations = map[string]string{"edited": "yes"}
	edited, err := a.Save(ctx, &Location{Scheme: schemes.OCILayout, Path: dir + ":v2"}, img)
	require.NoError(t, err)
	again, err := a.Load(ctx, edited, platforms.All)
	require.NoError(t, err)

	require.NotEqual(t, img.ManifestDescriptor.Digest, again.ManifestDescriptor.Digest)
	require.Equal(t, []string{"A=1", "EDITED=1"}, again.Image.Config.Env)
	require.Equal(t, map[string]string{"edited": "yes"}, again.Annotations)
	got, _ := again.Kernel.Source()
	require.Equal(t, kernel.Digest, got.Digest)
}

func TestSaveToRegistry(t *testing.T) {
	images := func() []*Image { return []*Image{unikraftImage(fcIntel), unikraftImage(fcArm)} }
	want, err := SaveContent(t.Context(), mustStore(t, t.TempDir()), "latest", images()...)
	require.NoError(t, err)
	mfsts := make([]string, 0, 2)
	for _, img := range images() {
		mfst, err := SaveManifest(t.Context(), mustStore(t, t.TempDir()), "latest", img)
		require.NoError(t, err)
		mfsts = append(mfsts, mfst.Digest.String())
	}

	t.Run("only the root goes to the tag", func(t *testing.T) {
		reg, host, resolver := startTestRegistry(t)
		saved, err := NewAccessor(WithResolver(resolver)).Save(t.Context(), &Location{Scheme: schemes.OCI, Path: host + "/acme/app:v1"}, images()...)
		require.NoError(t, err)
		require.Equal(t, want.Digest, saved.Descriptor.Digest)

		puts := reg.manifestPuts()
		require.Len(t, puts, 3)
		require.ElementsMatch(t, mfsts, puts[:2])
		require.Equal(t, "v1", puts[2])
	})

	t.Run("a failed root leaves the tag", func(t *testing.T) {
		ctx := t.Context()
		reg, host, resolver := startTestRegistry(t)
		a := NewAccessor(WithResolver(resolver))
		dest := &Location{Scheme: schemes.OCI, Path: host + "/acme/app:v1"}
		old, err := a.Save(ctx, dest, unikraftImage(fcIntel, WithRom(NewStaticFile("rom", []byte("old")))))
		require.NoError(t, err)

		reg.refuse(want.Digest)
		_, err = a.Save(ctx, dest, images()...)
		require.Error(t, err)
		require.Equal(t, old.Descriptor.Digest, reg.tag("acme/app", "v1"))
	})
}

func TestLoadRefusesOtherLayers(t *testing.T) {
	ctx := t.Context()
	store, err := local.NewStore(t.TempDir())
	require.NoError(t, err)

	write := func(mediaType string, data []byte, annotations map[string]string) ocispec.Descriptor {
		desc := ocispec.Descriptor{MediaType: mediaType, Digest: digest.FromBytes(data), Size: int64(len(data)), Annotations: annotations}
		require.NoError(t, content.WriteBlob(ctx, store, desc.Digest.String(), bytes.NewReader(data), desc))
		return desc
	}
	kernel := write(ocispec.MediaTypeImageLayer, []byte("kernel"), map[string]string{AnnotationKernelPath: WellKnownKernelPath})
	files := write(ocispec.MediaTypeImageLayer, []byte("a layer of files"), nil)
	manifest := func(p ocispec.Platform, layers ...ocispec.Descriptor) ocispec.Descriptor {
		config := writeJSON(t, store, ocispec.MediaTypeImageConfig, ocispec.Image{Platform: p})
		return writeJSON(t, store, ocispec.MediaTypeImageManifest, ocispec.Manifest{
			SchemaVersion: 2, MediaType: ocispec.MediaTypeImageManifest, Config: config, Layers: layers,
		})
	}

	// A Unikraft image with a layer that is no part, as the old debug images have.
	_, err = LoadAllContent(ctx, store, manifest(ocispec.Platform{OS: "kraftcloud", Architecture: "x86_64"}, kernel, files), platforms.All)
	require.ErrorContains(t, err, files.Digest.String())

	// The OS alone picks the runtime: an image of no OS or of windows has none.
	for name, m := range map[string]ocispec.Descriptor{
		"no OS":   manifest(ocispec.Platform{Architecture: "amd64"}, files),
		"windows": manifest(ocispec.Platform{OS: "windows", Architecture: "amd64"}, files),
	} {
		_, err = LoadAllContent(ctx, store, m, platforms.All)
		require.ErrorIs(t, err, ErrNoRuntime, name)
	}

	// A linux image is for the Docker runtime, which refuses a layer that is not a tar layer.
	linux := ocispec.Platform{OS: "linux", Architecture: "amd64"}
	other := write("application/octet-stream", []byte("no tar"), nil)
	_, err = LoadAllContent(ctx, store, manifest(linux, files, other), platforms.All)
	require.ErrorContains(t, err, other.Digest.String())
	require.ErrorIs(t, err, ErrNoRuntime)

	// The annotations of its layers do not make a linux image a Unikraft one.
	loaded, err := LoadAllContent(ctx, store, manifest(linux, kernel, files), platforms.All)
	require.NoError(t, err)
	require.Len(t, loaded, 1)
	require.Equal(t, RuntimeKindDocker, loaded[0].Runtime)
	require.Nil(t, loaded[0].Kernel)
	require.NoError(t, loaded[0].Close())
}

func TestLoadRunnablePlatforms(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	store := mustStore(t, dir)

	mfst, err := SaveManifest(ctx, store, "latest", unikraftImage(fcIntel))
	require.NoError(t, err)
	data := []byte(`{"_type":"https://in-toto.io/Statement/v0.1"}`)
	statement := ocispec.Descriptor{MediaType: "application/vnd.in-toto+json", Digest: digest.FromBytes(data), Size: int64(len(data))}
	require.NoError(t, content.WriteBlob(ctx, store, statement.Digest.String(), bytes.NewReader(data), statement))
	attestation := writeJSON(t, store, ocispec.MediaTypeImageManifest, ocispec.Manifest{
		SchemaVersion: 2, MediaType: ocispec.MediaTypeImageManifest,
		Config: writeJSON(t, store, "application/vnd.oci.empty.v1+json", struct{}{}),
		Layers: []ocispec.Descriptor{statement},
	})
	attestation.Platform = &ocispec.Platform{OS: "unknown", Architecture: "unknown"}
	attestation.Annotations = map[string]string{annotationReferenceType: "attestation-manifest", "vnd.docker.reference.digest": mfst.Digest.String()}
	// The attestation comes first, where a load of one image would take it.
	idx := writeJSON(t, store, ocispec.MediaTypeImageIndex, ocispec.Index{
		SchemaVersion: 2, MediaType: ocispec.MediaTypeImageIndex, Manifests: []ocispec.Descriptor{attestation, mfst},
	})
	require.NoError(t, ociindex.NewStoreIndex(dir).Put(idx, "v1"))
	src := Resolved{Location: Location{Scheme: schemes.OCILayout, Path: dir + ":v1"}}
	a := NewAccessor()

	loaded, err := a.LoadAll(ctx, src, Platforms())
	require.NoError(t, err)
	require.Len(t, loaded, 1)
	require.Equal(t, mfst.Digest, loaded[0].ManifestDescriptor.Digest)
	require.NotNil(t, loaded[0].Kernel)

	img, err := a.Load(ctx, src, Platforms())
	require.NoError(t, err)
	require.Equal(t, mfst.Digest, img.ManifestDescriptor.Digest)

	_, err = a.LoadAll(ctx, src, platforms.All)
	require.ErrorIs(t, err, ErrNoRuntime, "every platform takes the attestation too")

	dst := t.TempDir()
	_, err = a.Copy(ctx, src, &Location{Scheme: schemes.OCILayout, Path: dst + ":v1"}, nil)
	require.NoError(t, err)
	requireLayoutHas(t, dst, idx, mfst, attestation, statement)
}
