// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package imagespec

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/core/images"
	"github.com/containerd/containerd/v2/core/remotes/docker"
	"github.com/containerd/errdefs"
	"github.com/containerd/platforms"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// Manifests is a forked version of images.Manifest that returns all matching
// manifests instead of just the first one.
//
// The manifests are ordered by how well they match the given platform, best
// first.
func Manifests(ctx context.Context, provider content.Provider, image ocispec.Descriptor, platform platforms.MatchComparer) ([]ocispec.Manifest, error) {
	descs, err := ManifestDescriptors(ctx, provider, image, platform)
	if err != nil {
		return nil, err
	}
	m := make([]ocispec.Manifest, 0, len(descs))
	for _, desc := range descs {
		manifest, err := readManifest(ctx, provider, desc)
		if err != nil {
			return nil, err
		}
		m = append(m, manifest)
	}
	return m, nil
}

func readManifest(ctx context.Context, provider content.Provider, desc ocispec.Descriptor) (ocispec.Manifest, error) {
	p, err := readVerifiedBlob(ctx, provider, desc, docker.MaxManifestSize)
	if err != nil {
		return ocispec.Manifest{}, err
	}
	var manifest ocispec.Manifest
	if err := json.Unmarshal(p, &manifest); err != nil {
		return ocispec.Manifest{}, err
	}
	return manifest, nil
}

// indexAnnotations returns the annotations of the image index at desc, if any.
func indexAnnotations(ctx context.Context, provider content.Provider, desc ocispec.Descriptor) (map[string]string, error) {
	if !images.IsIndexType(desc.MediaType) {
		return nil, nil
	}
	p, err := readVerifiedBlob(ctx, provider, desc, docker.MaxManifestSize)
	if err != nil {
		return nil, fmt.Errorf("failed to read image index: %w", err)
	}
	var idx ocispec.Index
	if err := json.Unmarshal(p, &idx); err != nil {
		return nil, fmt.Errorf("failed to unmarshal image index: %w", err)
	}
	return idx.Annotations, nil
}

// ConfigPlatform is a forked version of images.ConfigPlatform that checks the
// config against its digest.
func ConfigPlatform(ctx context.Context, provider content.Provider, configDesc ocispec.Descriptor) (ocispec.Platform, error) {
	p, err := readVerifiedBlob(ctx, provider, configDesc, maxConfigSize)
	if err != nil {
		return ocispec.Platform{}, err
	}

	var imagePlatform ocispec.Platform
	if err := json.Unmarshal(p, &imagePlatform); err != nil {
		return ocispec.Platform{}, err
	}

	return platforms.Normalize(imagePlatform), nil
}

// ManifestConfig reads the manifest desc and its image config, each within a
// size limit and checked against its digest, and returns the config.
func ManifestConfig(ctx context.Context, provider content.Provider, desc ocispec.Descriptor) (ocispec.Image, error) {
	manifest, err := readManifest(ctx, provider, desc)
	if err != nil {
		return ocispec.Image{}, err
	}
	p, err := readVerifiedBlob(ctx, provider, manifest.Config, maxConfigSize)
	if err != nil {
		return ocispec.Image{}, err
	}
	var config ocispec.Image
	if err := json.Unmarshal(p, &config); err != nil {
		return ocispec.Image{}, fmt.Errorf("reading config %s: %w", manifest.Config.Digest, err)
	}
	return config, nil
}

// manifestMatches reports whether platform matches the manifest desc: its platform, else the platform of its config.
func manifestMatches(ctx context.Context, provider content.Provider, desc ocispec.Descriptor, platform platforms.MatchComparer) (bool, error) {
	p, err := manifestPlatform(ctx, provider, desc)
	if err != nil {
		return false, err
	}
	return platform.Match(p), nil
}

// manifestPlatform returns the platform of the manifest desc: its own, else the platform of its config.
func manifestPlatform(ctx context.Context, provider content.Provider, desc ocispec.Descriptor) (ocispec.Platform, error) {
	if desc.Platform != nil {
		return *desc.Platform, nil
	}
	manifest, err := readManifest(ctx, provider, desc)
	if err != nil {
		return ocispec.Platform{}, err
	}
	return ConfigPlatform(ctx, provider, manifest.Config)
}

// ManifestDescriptors is like Manifests, but returns the descriptors of the
// matching manifests instead of the manifests themselves.
func ManifestDescriptors(ctx context.Context, provider content.Provider, image ocispec.Descriptor, platform platforms.MatchComparer) ([]ocispec.Descriptor, error) {
	var (
		m        []ocispec.Descriptor
		plats    = map[digest.Digest]ocispec.Platform{}
		wasIndex bool
	)

	if err := images.Walk(ctx, images.HandlerFunc(func(ctx context.Context, desc ocispec.Descriptor) ([]ocispec.Descriptor, error) {
		if images.IsManifestType(desc.MediaType) {
			if desc.Digest != image.Digest && platform != nil {
				p, err := manifestPlatform(ctx, provider, desc)
				if err != nil {
					return nil, err
				}
				if !platform.Match(p) {
					return nil, nil
				}
				plats[desc.Digest] = p
			}

			m = append(m, desc)

			return nil, nil
		} else if images.IsIndexType(desc.MediaType) {
			p, err := readVerifiedBlob(ctx, provider, desc, docker.MaxManifestSize)
			if err != nil {
				return nil, err
			}

			var idx ocispec.Index
			if err := json.Unmarshal(p, &idx); err != nil {
				return nil, err
			}

			if platform == nil {
				return idx.Manifests, nil
			}

			var descs []ocispec.Descriptor
			for _, d := range idx.Manifests {
				if d.Platform == nil || platform.Match(*d.Platform) {
					descs = append(descs, d)
				}
			}

			wasIndex = true

			return descs, nil
		}
		return nil, fmt.Errorf("unexpected media type %v for %v: %w", desc.MediaType, desc.Digest, errdefs.ErrNotFound)
	}), image); err != nil {
		return nil, err
	}

	if len(m) == 0 {
		err := fmt.Errorf("manifest %v: %w", image.Digest, errdefs.ErrNotFound)
		if wasIndex {
			err = fmt.Errorf("no match for platform in manifest %v: %w", image.Digest, errdefs.ErrNotFound)
		}
		return nil, err
	}

	// One sort over all the manifests, so that one without a platform in its index, or in a nested index, takes its place.
	if platform != nil {
		sort.SliceStable(m, func(i, j int) bool {
			pi, iok := plats[m[i].Digest]
			pj, jok := plats[m[j].Digest]
			return iok && (!jok || platform.Less(pi, pj))
		})
	}
	return m, nil
}

// ignoringOSFeatures strips OSFeatures from candidates before matching, so a
// platform without them still matches descriptors that carry them.
func ignoringOSFeatures(m platforms.MatchComparer) platforms.MatchComparer {
	if m == nil {
		return nil
	}
	return ignoringOSFeaturesMatcher{m}
}

type ignoringOSFeaturesMatcher struct {
	platforms.MatchComparer
}

func (m ignoringOSFeaturesMatcher) Match(p ocispec.Platform) bool {
	p.OSFeatures = nil
	return m.MatchComparer.Match(p)
}

func (m ignoringOSFeaturesMatcher) Less(p1, p2 ocispec.Platform) bool {
	p1.OSFeatures = nil
	p2.OSFeatures = nil
	return m.MatchComparer.Less(p1, p2)
}
