// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package progress

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/containerd/containerd/v2/core/content"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"
)

type collectingTracker struct {
	mu      sync.Mutex
	updates []Progress
}

func (t *collectingTracker) Update(p Progress) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.updates = append(t.updates, p)
}

func (t *collectingTracker) Updates() []Progress {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]Progress{}, t.updates...)
}

type memoryReaderAt struct {
	*bytes.Reader
}

func (m *memoryReaderAt) Close() error {
	return nil
}

type memoryProvider struct {
	data map[digest.Digest][]byte
}

func (m *memoryProvider) ReaderAt(_ context.Context, desc ocispec.Descriptor) (content.ReaderAt, error) {
	data, ok := m.data[desc.Digest]
	if !ok {
		return nil, errNotFound("not found")
	}
	return &memoryReaderAt{Reader: bytes.NewReader(data)}, nil
}

type errNotFound string

func (e errNotFound) Error() string { return string(e) }
func (e errNotFound) NotFound()     {}

type memoryIngester struct {
	commitErr error
	resets    int
}

func (m *memoryIngester) Writer(_ context.Context, _ ...content.WriterOpt) (content.Writer, error) {
	return &memoryWriter{commitErr: m.commitErr, resets: m.resets}, nil
}

type memoryWriter struct {
	buf       bytes.Buffer
	closed    bool
	committed bool
	commitErr error
	resets    int
}

func (m *memoryWriter) Write(p []byte) (n int, err error) {
	if m.closed {
		return 0, io.ErrClosedPipe
	}
	return m.buf.Write(p)
}

func (m *memoryWriter) Close() error {
	m.closed = true
	return nil
}

func (m *memoryWriter) Digest() digest.Digest {
	if !m.committed {
		return ""
	}
	return digest.FromBytes(m.buf.Bytes())
}

func (m *memoryWriter) Commit(_ context.Context, _ int64, _ digest.Digest, _ ...content.Opt) error {
	if m.resets > 0 {
		m.resets--
		m.buf.Reset()
		return content.ErrReset
	}
	m.closed = true
	if m.commitErr != nil {
		return m.commitErr
	}
	m.committed = true
	return nil
}

func (m *memoryWriter) Status() (content.Status, error) {
	return content.Status{Offset: int64(m.buf.Len())}, nil
}

func (m *memoryWriter) Truncate(size int64) error {
	if size < 0 {
		return errors.New("negative truncate size")
	}
	b := m.buf.Bytes()
	if int(size) <= len(b) {
		m.buf.Reset()
		_, _ = m.buf.Write(b[:size])
		return nil
	}

	padding := make([]byte, int(size)-len(b))
	_, _ = m.buf.Write(padding)
	return nil
}

func TestWrapProviderEmitsProgress(t *testing.T) {
	data := []byte("hello world test data for progress tracking")
	dgst := digest.FromBytes(data)

	provider := &memoryProvider{
		data: map[digest.Digest][]byte{dgst: data},
	}

	tracker := &collectingTracker{}
	ctx := WithTracker(context.Background(), tracker)

	desc := ocispec.Descriptor{
		MediaType: "application/octet-stream",
		Size:      int64(len(data)),
		Digest:    dgst,
	}

	wrapped := WrapProvider(provider)
	ra, err := wrapped.ReaderAt(ctx, desc)
	require.NoError(t, err)

	updates := tracker.Updates()
	require.NotEmpty(t, updates)
	assert.Equal(t, int64(0), updates[0].Current)
	assert.Equal(t, desc, updates[0].Descriptor)
	assert.Equal(t, ActionDownloading, updates[0].Action)

	buf := make([]byte, len(data))
	_, err = ra.ReadAt(buf, 0)
	require.True(t, err == nil || err == io.EOF, "unexpected read error: %v", err)

	require.NoError(t, ra.Close())

	updates = tracker.Updates()
	require.NotEmpty(t, updates)
	last := updates[len(updates)-1]
	assert.False(t, last.Completed.IsZero())
	assert.Equal(t, ActionDownloading, last.Action)
}

func TestWrapProviderNoTracker(t *testing.T) {
	data := []byte("test")
	dgst := digest.FromBytes(data)

	provider := &memoryProvider{
		data: map[digest.Digest][]byte{dgst: data},
	}

	ctx := context.Background()

	desc := ocispec.Descriptor{
		MediaType: "application/octet-stream",
		Size:      int64(len(data)),
		Digest:    dgst,
	}

	wrapped := WrapProvider(provider)
	ra, err := wrapped.ReaderAt(ctx, desc)
	require.NoError(t, err)

	buf := make([]byte, len(data))
	_, err = ra.ReadAt(buf, 0)
	require.True(t, err == nil || err == io.EOF, "unexpected read error: %v", err)
	require.NoError(t, ra.Close())
}

func TestWrapIngesterEmitsProgress(t *testing.T) {
	ingester := &memoryIngester{}

	tracker := &collectingTracker{}
	ctx := WithTracker(context.Background(), tracker)

	data := []byte("hello upload progress")
	desc := ocispec.Descriptor{
		MediaType: "application/octet-stream",
		Size:      int64(len(data)),
		Digest:    digest.FromBytes(data),
	}

	wrapped := WrapIngester(ingester)
	w, err := wrapped.Writer(ctx, content.WithDescriptor(desc))
	require.NoError(t, err)

	updates := tracker.Updates()
	require.NotEmpty(t, updates)
	assert.Equal(t, ActionUploading, updates[0].Action)
	assert.Equal(t, int64(0), updates[0].Current)
	assert.Equal(t, desc, updates[0].Descriptor)

	_, err = w.Write(data[:5])
	require.NoError(t, err)
	_, err = w.Write(data[5:])
	require.NoError(t, err)

	err = w.Commit(ctx, desc.Size, desc.Digest)
	require.NoError(t, err)

	updates = tracker.Updates()
	require.GreaterOrEqual(t, len(updates), 4)
	last := updates[len(updates)-1]
	assert.Equal(t, ActionUploading, last.Action)
	assert.Equal(t, int64(len(data)), last.Current)
	assert.False(t, last.Completed.IsZero())
}

func TestWrapIngesterRestartsCountAfterReset(t *testing.T) {
	ingester := &memoryIngester{resets: 1}

	tracker := &collectingTracker{}
	ctx := WithTracker(context.Background(), tracker)

	data := []byte("upload that is sent twice")
	desc := ocispec.Descriptor{
		MediaType: "application/octet-stream",
		Size:      int64(len(data)),
		Digest:    digest.FromBytes(data),
	}

	w, err := WrapIngester(ingester).Writer(ctx, content.WithDescriptor(desc))
	require.NoError(t, err)

	_, err = w.Write(data)
	require.NoError(t, err)
	require.ErrorIs(t, w.Commit(ctx, desc.Size, desc.Digest), content.ErrReset)

	_, err = w.Write(data)
	require.NoError(t, err)
	require.NoError(t, w.Commit(ctx, desc.Size, desc.Digest))

	var completed int
	for _, u := range tracker.Updates() {
		assert.LessOrEqual(t, u.Current, u.Descriptor.Size)
		if !u.Completed.IsZero() {
			completed++
		}
	}
	assert.Equal(t, 1, completed)
}

func TestWrapIngesterEndsWriteClosedWithoutCommit(t *testing.T) {
	tracker := &collectingTracker{}
	ctx := WithTracker(context.Background(), tracker)

	data := []byte("upload whose source fails halfway")
	desc := ocispec.Descriptor{
		MediaType: "application/octet-stream",
		Size:      int64(len(data)),
		Digest:    digest.FromBytes(data),
	}

	w, err := WrapIngester(&memoryIngester{}).Writer(ctx, content.WithDescriptor(desc))
	require.NoError(t, err)
	_, err = w.Write(data[:5])
	require.NoError(t, err)
	require.NoError(t, w.Close())
	require.NoError(t, w.Close())

	updates := tracker.Updates()
	last := updates[len(updates)-1]
	assert.False(t, last.Completed.IsZero())
	assert.Equal(t, int64(5), last.Current)
	var completed int
	for _, u := range updates {
		if !u.Completed.IsZero() {
			completed++
		}
	}
	assert.Equal(t, 1, completed)
}

func TestWrapIngesterEndsCommittedWriteOnce(t *testing.T) {
	tracker := &collectingTracker{}
	ctx := WithTracker(context.Background(), tracker)

	data := []byte("upload that is closed after commit")
	desc := ocispec.Descriptor{
		MediaType: "application/octet-stream",
		Size:      int64(len(data)),
		Digest:    digest.FromBytes(data),
	}

	w, err := WrapIngester(&memoryIngester{}).Writer(ctx, content.WithDescriptor(desc))
	require.NoError(t, err)
	_, err = w.Write(data)
	require.NoError(t, err)
	require.NoError(t, w.Commit(ctx, desc.Size, desc.Digest))
	require.NoError(t, w.Close())

	var completed int
	for _, u := range tracker.Updates() {
		if !u.Completed.IsZero() {
			completed++
		}
	}
	assert.Equal(t, 1, completed)
}

func TestWrapIngesterFailedCommitStillEmitsTerminalUpdateWithLimiter(t *testing.T) {
	ingester := &memoryIngester{commitErr: errors.New("commit failed")}

	base := &collectingTracker{}
	limited := WithLimiter(base, rate.NewLimiter(0, 0))
	ctx := WithTracker(context.Background(), limited)

	data := []byte("upload with failure")
	desc := ocispec.Descriptor{
		MediaType: "application/octet-stream",
		Size:      int64(len(data)),
		Digest:    digest.FromBytes(data),
	}

	wrapped := WrapIngester(ingester)
	w, err := wrapped.Writer(ctx, content.WithDescriptor(desc))
	require.NoError(t, err)

	_, err = w.Write(data)
	require.NoError(t, err)

	err = w.Commit(ctx, desc.Size, desc.Digest)
	require.EqualError(t, err, "commit failed")

	updates := base.Updates()
	require.Len(t, updates, 2)
	assert.Equal(t, int64(0), updates[0].Current)
	assert.Equal(t, int64(len(data)), updates[1].Current)
	assert.False(t, updates[1].Completed.IsZero())
}

func TestWithLimiterAlwaysPropagatesFirstAndLast(t *testing.T) {
	base := &collectingTracker{}
	limited := WithLimiter(base, rate.NewLimiter(0, 0))

	started := time.Now()
	desc := ocispec.Descriptor{
		Digest: digest.FromString("first-and-last"),
		Size:   100,
	}

	limited.Update(Progress{Descriptor: desc, Action: ActionUploading, Current: 0, Started: started})
	limited.Update(Progress{Descriptor: desc, Action: ActionUploading, Current: 50, Started: started})
	limited.Update(Progress{Descriptor: desc, Action: ActionUploading, Current: 100, Started: started, Completed: time.Now()})

	updates := base.Updates()
	require.Len(t, updates, 2)
	assert.Equal(t, int64(0), updates[0].Current)
	assert.GreaterOrEqual(t, updates[1].Current, int64(100))
	assert.False(t, updates[1].Completed.IsZero())
}

func TestWithLimiterTracksFirstPerOperation(t *testing.T) {
	base := &collectingTracker{}
	limited := WithLimiter(base, rate.NewLimiter(0, 0))

	started := time.Now()
	desc1 := ocispec.Descriptor{Digest: digest.FromString("op-1"), Size: 10}
	desc2 := ocispec.Descriptor{Digest: digest.FromString("op-2"), Size: 20}

	limited.Update(Progress{Descriptor: desc1, Action: ActionDownloading, Current: 0, Started: started})
	limited.Update(Progress{Descriptor: desc1, Action: ActionDownloading, Current: 5, Started: started})
	limited.Update(Progress{Descriptor: desc2, Action: ActionDownloading, Current: 0, Started: started})

	updates := base.Updates()
	require.Len(t, updates, 2)
	assert.Equal(t, desc1.Digest, updates[0].Descriptor.Digest)
	assert.Equal(t, desc2.Digest, updates[1].Descriptor.Digest)
}
