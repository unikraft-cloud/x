// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package imagespec

import (
	"errors"
	"fmt"
	"slices"

	"github.com/containerd/containerd/v2/core/images"
	"github.com/containerd/platforms"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// RuntimeKind is what runs an image.
type RuntimeKind int

const (
	// RuntimeKindUnikraft runs the kernel, initrd and ROMs of an image.
	RuntimeKindUnikraft RuntimeKind = iota
	// RuntimeKindDocker runs the tar layers of a linux image as its rootfs.
	RuntimeKindDocker
)

func (k RuntimeKind) String() string {
	switch k {
	case RuntimeKindUnikraft:
		return "unikraft"
	case RuntimeKindDocker:
		return "docker"
	}
	return fmt.Sprintf("RuntimeKind(%d)", int(k))
}

// ErrNoRuntime is returned when loading an image of an OS that no runtime
// runs.
var ErrNoRuntime = errors.New("no runtime runs the image")

// oses returns the OSes of the images that k runs, in the order Platforms
// prefers them.
func (k RuntimeKind) oses() []string {
	switch k {
	case RuntimeKindUnikraft:
		return []string{PlatformKraftcloud, PlatformFirecracker, PlatformQemu}
	case RuntimeKindDocker:
		return []string{"linux"}
	}
	return nil
}

var runtimeKinds = []RuntimeKind{RuntimeKindUnikraft, RuntimeKindDocker}

// RuntimeOf returns the runtime that runs the images of platform p, by its OS
// alone, or false if none does.
func RuntimeOf(p ocispec.Platform) (RuntimeKind, bool) {
	for _, k := range runtimeKinds {
		if slices.Contains(k.oses(), p.OS) {
			return k, true
		}
	}
	return 0, false
}

// ValidateManifest returns why k cannot run an image with the manifest mfst,
// or nil: a Unikraft image has only kernels, initrds and ROMs, and a Docker
// image has only tar layers, at least one.
func (k RuntimeKind) ValidateManifest(mfst ocispec.Manifest) error {
	switch k {
	case RuntimeKindUnikraft:
		for _, layer := range mfst.Layers {
			switch layer.MediaType {
			case MediaTypeRom:
				continue
			case ocispec.MediaTypeImageLayer, images.MediaTypeDockerSchema2Layer, ocispec.MediaTypeImageLayerGzip,
				ocispec.MediaTypeImageLayerZstd, images.MediaTypeDockerSchema2LayerGzip:
				if layer.Annotations[AnnotationKernelPath] != "" || layer.Annotations[AnnotationKernelDbgPath] != "" || layer.Annotations[AnnotationKernelInitrdPath] != "" {
					continue
				}
			}
			return fmt.Errorf("layer %s of type %s is not a kernel, an initrd or a ROM", layer.Digest, layer.MediaType)
		}
	case RuntimeKindDocker:
		if len(mfst.Layers) == 0 {
			return errors.New("the image has no layers")
		}
		for _, layer := range mfst.Layers {
			switch layer.MediaType {
			case ocispec.MediaTypeImageLayer, ocispec.MediaTypeImageLayerGzip, ocispec.MediaTypeImageLayerZstd,
				ocispec.MediaTypeImageLayerNonDistributable, ocispec.MediaTypeImageLayerNonDistributableGzip, //nolint:staticcheck // Old images still use them.
				ocispec.MediaTypeImageLayerNonDistributableZstd, //nolint:staticcheck // Old images still use it.
				images.MediaTypeDockerSchema2Layer, images.MediaTypeDockerSchema2LayerGzip, images.MediaTypeDockerSchema2LayerZstd:
			default:
				return fmt.Errorf("layer %s of type %s is not a tar layer", layer.Digest, layer.MediaType)
			}
		}
	}
	return nil
}

// architectures are the architectures that Platforms matches, in the order it
// prefers them.
var architectures = []string{ArchitectureIntel, ArchitectureArm}

// Platforms matches the platforms that runtimes run, on any architecture
// NormalizeArch knows, or those of every known runtime if none is given, so
// that a load skips what nothing runs, such as an attestation. It orders them
// by the runtime, then the OS, then the architecture. A caller can still pass
// its own matcher instead.
func Platforms(runtimes ...RuntimeKind) platforms.MatchComparer {
	if len(runtimes) == 0 {
		runtimes = runtimeKinds
	}
	return runtimePlatforms(slices.Clone(runtimes))
}

type runtimePlatforms []RuntimeKind

func (r runtimePlatforms) Match(p ocispec.Platform) bool {
	return r.rank(p) >= 0
}

func (r runtimePlatforms) Less(p1, p2 ocispec.Platform) bool {
	a, b := r.rank(p1), r.rank(p2)
	return a >= 0 && (b < 0 || a < b)
}

// rank is the place of p in the order of r, or -1 if r does not match it.
func (r runtimePlatforms) rank(p ocispec.Platform) int {
	arch, err := NormalizeArch(p.Architecture)
	if err != nil {
		return -1
	}
	offset := 0
	for _, k := range r {
		oses := k.oses()
		if i := slices.Index(oses, p.OS); i >= 0 {
			return (offset+i)*len(architectures) + slices.Index(architectures, arch)
		}
		offset += len(oses)
	}
	return -1
}

// DockerPlatforms matches the linux platforms whose images the Docker runtime
// runs on a Unikraft platform that platform matches, such as linux/amd64 for
// kraftcloud/x86_64. Only the base variant of an architecture matches.
func DockerPlatforms(platform platforms.MatchComparer) platforms.MatchComparer {
	return dockerPlatforms{platform}
}
