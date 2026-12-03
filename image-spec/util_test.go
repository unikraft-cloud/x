// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package imagespec

import (
	"testing"

	"github.com/containerd/platforms"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/require"
)

func TestManifestDescriptorsOrder(t *testing.T) {
	t.Parallel()

	store := mustStore(t, t.TempDir())
	manifest := func(p ocispec.Platform) ocispec.Descriptor {
		config := writeJSON(t, store, ocispec.MediaTypeImageConfig, ocispec.Image{Platform: p})
		return writeJSON(t, store, ocispec.MediaTypeImageManifest, ocispec.Manifest{SchemaVersion: 2, MediaType: ocispec.MediaTypeImageManifest, Config: config})
	}
	labelled := func(desc ocispec.Descriptor, p ocispec.Platform) ocispec.Descriptor {
		desc.Platform = &p
		return desc
	}
	index := func(entries ...ocispec.Descriptor) ocispec.Descriptor {
		return writeJSON(t, store, ocispec.MediaTypeImageIndex, ocispec.Index{SchemaVersion: 2, MediaType: ocispec.MediaTypeImageIndex, Manifests: entries})
	}
	amd64 := ocispec.Platform{OS: "linux", Architecture: "amd64"}
	arm64 := ocispec.Platform{OS: "linux", Architecture: "arm64"}
	a, b := manifest(amd64), manifest(arm64)

	for name, root := range map[string]ocispec.Descriptor{
		"labelled":   index(labelled(a, amd64), labelled(b, arm64)),
		"unlabelled": index(labelled(a, amd64), b),
		"nested":     index(labelled(a, amd64), index(b)),
	} {
		got, err := ManifestDescriptors(t.Context(), store, root, platforms.Ordered(arm64, amd64))
		require.NoError(t, err, name)
		digests := make([]digest.Digest, len(got))
		for i, d := range got {
			digests[i] = d.Digest
		}
		require.Equal(t, []digest.Digest{b.Digest, a.Digest}, digests, name)
	}
}
