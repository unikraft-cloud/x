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
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/core/images"
	"github.com/containerd/containerd/v2/plugins/content/local"
	"github.com/containerd/errdefs"
	"github.com/klauspost/compress/zstd"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/require"

	"unikraft.com/x/mergefs"
)

// blobOpeners returns openers of the blobs of descs in store.
func blobOpeners(ctx context.Context, store content.Provider, descs []ocispec.Descriptor) []func() (io.ReadCloser, error) {
	open := make([]func() (io.ReadCloser, error), len(descs))
	for i, desc := range descs {
		open[i] = func() (io.ReadCloser, error) {
			rc, _, err := NewContentStoreFile(store, desc, "").Open(ctx)
			return rc, err
		}
	}
	return open
}

// tarLayers returns the layers of the tar blobs that open opens.
func tarLayers(open []func() (io.ReadCloser, error)) []mergefs.Layer {
	layers := make([]mergefs.Layer, len(open))
	for i, o := range open {
		layers[i] = TarLayer(o)
	}
	return layers
}

// dockerLayers returns the layers of the first manifest of the index idx.
func dockerLayers(t *testing.T, store content.Provider, idx ocispec.Descriptor) []ocispec.Descriptor {
	var index ocispec.Index
	require.NoError(t, json.Unmarshal(readBlob(t, store, idx), &index))
	var mfst ocispec.Manifest
	require.NoError(t, json.Unmarshal(readBlob(t, store, index.Manifests[0]), &mfst))
	return mfst.Layers
}

// heldLayers holds the top layer until the next ahead layers are requested,
// and holds the other layers until the top layer is closed.
type heldLayers struct {
	content.Provider
	ahead     int
	requested chan struct{}
	topClosed chan struct{}
	closed    chan struct{} // the other layers that are closed

	mu     sync.Mutex
	before []string // the media types of the other layers requested before the top layer closed
}

func newHeldLayers(store content.Provider, ahead int) *heldLayers {
	return &heldLayers{Provider: store, ahead: ahead, requested: make(chan struct{}, 2), topClosed: make(chan struct{}), closed: make(chan struct{}, 2)}
}

func (h *heldLayers) ReaderAt(ctx context.Context, desc ocispec.Descriptor) (content.ReaderAt, error) {
	if !images.IsLayerType(desc.MediaType) {
		return h.Provider.ReaderAt(ctx, desc)
	}
	top := desc.MediaType == ocispec.MediaTypeImageLayerZstd
	h.mu.Lock()
	select {
	case <-h.topClosed:
	default:
		if !top {
			h.before = append(h.before, desc.MediaType)
		}
	}
	h.mu.Unlock()
	for range h.ahead {
		if !top {
			select {
			case h.requested <- struct{}{}:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			break
		}
		select {
		case <-h.requested:
		case <-time.After(10 * time.Second):
			return nil, fmt.Errorf("the next layers are not requested")
		}
	}
	if !top {
		select {
		case <-h.topClosed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	ra, err := h.Provider.ReaderAt(ctx, desc)
	if err != nil {
		return nil, err
	}
	return heldReader{ra, func() {
		if top {
			close(h.topClosed)
		} else {
			h.closed <- struct{}{}
		}
	}}, nil
}

type heldReader struct {
	content.ReaderAt
	closed func()
}

func (r heldReader) Close() error {
	r.closed()
	return r.ReaderAt.Close()
}

// heldBlob serves a blob up to at bytes, and the rest after free, or after 10 s.
type heldBlob struct {
	content.Provider
	digest  digest.Digest
	at      int64
	reached chan struct{} // closed when the first at bytes are read
	release chan struct{}
	early   atomic.Bool // a read past at came before free
	late    atomic.Bool // the hold ended without free
	once    sync.Once
}

func newHeldBlob(store content.Provider, d digest.Digest, at int64) *heldBlob {
	return &heldBlob{Provider: store, digest: d, at: at, reached: make(chan struct{}), release: make(chan struct{})}
}

func (h *heldBlob) free() { h.once.Do(func() { close(h.release) }) }

func (h *heldBlob) ReaderAt(ctx context.Context, desc ocispec.Descriptor) (content.ReaderAt, error) {
	ra, err := h.Provider.ReaderAt(ctx, desc)
	if err != nil || desc.Digest != h.digest {
		return ra, err
	}
	return heldBlobReader{ra, h}, nil
}

type heldBlobReader struct {
	content.ReaderAt
	h *heldBlob
}

// ReadAt reads short at the hold, as a download that waits for more data.
func (r heldBlobReader) ReadAt(p []byte, off int64) (int, error) {
	h := r.h
	if off < h.at {
		n, err := r.ReaderAt.ReadAt(p[:min(int64(len(p)), h.at-off)], off)
		if off+int64(n) == h.at {
			close(h.reached)
		}
		return n, err
	}
	select {
	case <-h.release:
	default:
		h.early.Store(true)
		select {
		case <-h.release:
		case <-time.After(10 * time.Second):
			h.late.Store(true)
			h.free()
		}
	}
	return r.ReaderAt.ReadAt(p, off)
}

// readLayer reads the blob that open opens to its end.
func readLayer(t *testing.T, open func() (io.ReadCloser, error)) []byte {
	rc, err := open()
	require.NoError(t, err)
	data, err := io.ReadAll(rc)
	require.NoError(t, errors.Join(err, rc.Close()))
	return data
}

func TestFetchAhead(t *testing.T) {
	t.Parallel()

	store, idx := dockerImage(t, t.TempDir(), nil, linuxAmd64)
	held := newHeldLayers(store, 1)
	opens, stop := FetchAhead(t.Context(), t.TempDir(), 2, blobOpeners(t.Context(), held, dockerLayers(t, store, idx)))
	_, err := mergefs.Merge(t.Context(), tarLayers(opens), mergefs.InMemory())
	stop()
	require.NoError(t, err)
	require.Equal(t, []string{images.MediaTypeDockerSchema2LayerGzip}, held.before, "the next layer in merge order downloads first")
}

func TestFetchAheadMissingBlob(t *testing.T) {
	t.Parallel()

	store, idx := dockerImage(t, t.TempDir(), nil, linuxAmd64)
	layers := dockerLayers(t, store, idx)
	require.NoError(t, store.Delete(t.Context(), layers[0].Digest))
	opens, stop := FetchAhead(t.Context(), t.TempDir(), 3, blobOpeners(t.Context(), store, layers))
	defer stop()
	_, err := mergefs.Merge(t.Context(), tarLayers(opens), mergefs.InMemory())
	require.ErrorIs(t, err, errdefs.ErrNotFound)
}

func TestFetchAheadNotOpened(t *testing.T) {
	t.Parallel()

	// The merge reads the top layer only, and the downloads of the other layers end.
	store, idx := dockerImage(t, t.TempDir(), nil, linuxAmd64)
	held := newHeldLayers(store, 2)
	opens, stop := FetchAhead(t.Context(), t.TempDir(), 3, blobOpeners(t.Context(), held, dockerLayers(t, store, idx)))
	defer stop()
	readLayer(t, opens[2])
	for range 2 {
		select {
		case <-held.closed:
		case <-time.After(10 * time.Second):
			t.Fatal("the next layers do not download")
		}
	}
}

func TestFetchAheadStopRead(t *testing.T) {
	t.Parallel()

	// The read of the base layer blocks, as a stalled source that ignores the context.
	store, idx := dockerImage(t, t.TempDir(), nil, linuxAmd64)
	layers := dockerLayers(t, store, idx)
	held := newHeldBlob(store, layers[0].Digest, 512)
	defer held.free()
	opens, stop := FetchAhead(t.Context(), t.TempDir(), 3, blobOpeners(t.Context(), held, layers))
	readLayer(t, opens[2])
	require.Eventually(t, held.early.Load, 10*time.Second, time.Millisecond, "the download of the base layer does not block")
	stop()
	require.False(t, held.late.Load(), "stop waits for the read of a blob")
}

func TestFetchAheadStream(t *testing.T) {
	t.Parallel()

	store, idx := dockerImage(t, t.TempDir(), nil, linuxAmd64)
	layers := dockerLayers(t, store, idx)
	base := readBlob(t, store, layers[0])
	held := newHeldBlob(store, layers[0].Digest, 512)
	dir := t.TempDir()
	opens, stop := FetchAhead(t.Context(), dir, 3, blobOpeners(t.Context(), held, layers))
	defer stop()

	// The top layer starts the download of the base layer, which the merge reads before the download ends.
	readLayer(t, opens[2])
	rc, err := opens[0]()
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		left, err := os.ReadDir(dir)
		require.NoError(t, err)
		require.Empty(t, left, "a crash leaves the downloads in the directory")
	}
	head := make([]byte, 512)
	_, err = io.ReadFull(rc, head)
	require.NoError(t, err)
	require.False(t, held.late.Load(), "the merge waits for the whole download")
	held.free()
	rest, err := io.ReadAll(rc)
	require.NoError(t, errors.Join(err, rc.Close()))
	require.Equal(t, base, append(head, rest...))
}

func TestFetchAheadRing(t *testing.T) {
	t.Parallel()

	// The base layer is larger than maxAhead, and the top layer starts its download.
	store, err := local.NewStore(t.TempDir())
	require.NoError(t, err)
	var hdr bytes.Buffer
	require.NoError(t, tar.NewWriter(&hdr).WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "big", Size: maxAhead, Mode: 0o644}))
	data := make([]byte, maxAhead)
	for i := range data {
		data[i] = byte(i % 251)
	}
	big := func() io.Reader {
		return io.MultiReader(bytes.NewReader(hdr.Bytes()), bytes.NewReader(data), bytes.NewReader(make([]byte, 1024)))
	}
	d, err := digest.FromReader(big())
	require.NoError(t, err)
	base := ocispec.Descriptor{MediaType: ocispec.MediaTypeImageLayer, Digest: d, Size: int64(hdr.Len()) + maxAhead + 1024}
	require.NoError(t, content.WriteBlob(t.Context(), store, d.String(), big(), base))
	top := writeBlob(t, store, ocispec.MediaTypeImageLayer, tarBlob(t, tarEntry{hdr: tar.Header{Typeflag: tar.TypeReg, Name: "small"}, data: "small"}), nil)
	held := newHeldBlob(store, d, maxAhead)
	opens, stop := FetchAhead(t.Context(), t.TempDir(), 2, blobOpeners(t.Context(), held, []ocispec.Descriptor{base, top}))
	defer stop()

	readLayer(t, opens[1])
	select {
	case <-held.reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the base layer does not download")
	}
	// Time for a download past maxAhead to show.
	time.Sleep(100 * time.Millisecond)
	require.False(t, held.early.Load(), "the download goes past maxAhead before the merge reads")

	rc, err := opens[0]()
	require.NoError(t, err)
	held.free()
	got, err := digest.FromReader(rc)
	require.NoError(t, err)
	require.Equal(t, d, got)
	fi, err := rc.(*download).f.Stat()
	require.NoError(t, err)
	require.LessOrEqual(t, fi.Size(), int64(maxAhead), "the file of a download holds more than maxAhead bytes")
	require.NoError(t, rc.Close())
}

// cutBlob ends a blob after its first at bytes.
type cutBlob struct {
	content.Provider
	digest digest.Digest
	at     int64
}

func (c cutBlob) ReaderAt(ctx context.Context, desc ocispec.Descriptor) (content.ReaderAt, error) {
	ra, err := c.Provider.ReaderAt(ctx, desc)
	if err != nil || desc.Digest != c.digest {
		return ra, err
	}
	return cutReader{ra, c.at}, nil
}

type cutReader struct {
	content.ReaderAt
	at int64
}

func (r cutReader) ReadAt(p []byte, off int64) (int, error) {
	if off >= r.at {
		return 0, io.EOF
	}
	n, err := r.ReaderAt.ReadAt(p[:min(int64(len(p)), r.at-off)], off)
	if err == nil && n < len(p) {
		err = io.EOF
	}
	return n, err
}

func TestFetchAheadCut(t *testing.T) {
	t.Parallel()

	// The base layer has a zstd frame for each tar entry, and the blob ends after the first one.
	var raw, blob bytes.Buffer
	tw := tar.NewWriter(&raw)
	var frames []int
	for _, name := range []string{"kept", "dropped"} {
		require.NoError(t, tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Size: 1, Mode: 0o644}))
		_, err := tw.Write([]byte("x"))
		require.NoError(t, err)
		require.NoError(t, tw.Flush())
		frames = append(frames, raw.Len())
	}
	require.NoError(t, tw.Close())
	frames[1] = raw.Len()
	from := 0
	cut := 0
	for _, to := range frames {
		zw, err := zstd.NewWriter(&blob)
		require.NoError(t, err)
		_, err = zw.Write(raw.Bytes()[from:to])
		require.NoError(t, err)
		require.NoError(t, zw.Close())
		from = to
		if cut == 0 {
			cut = blob.Len()
		}
	}
	store, err := local.NewStore(t.TempDir())
	require.NoError(t, err)
	layers := []ocispec.Descriptor{
		writeBlob(t, store, ocispec.MediaTypeImageLayerZstd, blob.Bytes(), nil),
		writeBlob(t, store, ocispec.MediaTypeImageLayer, tarBlob(t, tarEntry{hdr: tar.Header{Typeflag: tar.TypeReg, Name: "top"}, data: "top"}), nil),
	}
	cutStore := cutBlob{store, layers[0].Digest, int64(cut)}

	// The merge reads a valid tar stream that stops early, and only the check of the blob sees it.
	for _, n := range []int{1, 2} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			opens, stop := FetchAhead(t.Context(), t.TempDir(), n, blobOpeners(t.Context(), cutStore, layers))
			defer stop()
			_, err := mergefs.Merge(t.Context(), tarLayers(opens), mergefs.InMemory())
			require.ErrorContains(t, err, "layer 0")
		})
	}
}
