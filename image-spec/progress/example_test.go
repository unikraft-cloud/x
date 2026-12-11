// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package progress_test

import (
	"bytes"
	"context"
	"fmt"
	"os"

	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/plugins/content/local"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"unikraft.com/x/image-spec/progress"
)

func ExampleWrapIngester() {
	dir, err := os.MkdirTemp("", "progress-example-*")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	store, err := local.NewStore(dir)
	if err != nil {
		panic(err)
	}

	ctx := progress.WithTracker(context.Background(), progress.TrackerFunc(func(p progress.Progress) {
		if !p.Completed.IsZero() {
			fmt.Printf("%s %s: %d/%d bytes\n", p.Action, p.Descriptor.Digest.Encoded()[:12], p.Current, p.Descriptor.Size)
		}
	}))

	data := []byte("hello world")
	desc := ocispec.Descriptor{
		MediaType: ocispec.MediaTypeImageLayer,
		Digest:    digest.FromBytes(data),
		Size:      int64(len(data)),
	}
	if err := content.WriteBlob(ctx, progress.WrapIngester(store), "hello", bytes.NewReader(data), desc); err != nil {
		panic(err)
	}
	// Output: uploading b94d27b9934d: 11/11 bytes
}
