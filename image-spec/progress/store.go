// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package progress

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
	"time"

	"github.com/containerd/containerd/v2/core/content"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// WrapIngester wraps a content.Ingester to report write progress via the
// Tracker stored in the context.
func WrapIngester(store content.Ingester) content.Ingester {
	return &trackingIngester{store: store}
}

// WrapProvider wraps a content.Provider to report read progress via the
// Tracker stored in the context.
func WrapProvider(store content.Provider) content.Provider {
	return &trackingProvider{store: store}
}

type trackingIngester struct {
	store content.Ingester
}

func (t *trackingIngester) Writer(ctx context.Context, opts ...content.WriterOpt) (content.Writer, error) {
	var wOpts content.WriterOpts
	for _, opt := range opts {
		if err := opt(&wOpts); err != nil {
			return nil, err
		}
	}

	w, err := t.store.Writer(ctx, opts...)
	if err != nil {
		return nil, err
	}

	tracker, ok := FromContext(ctx)
	if !ok {
		return w, nil
	}

	tw := &trackingWriter{
		Writer:  w,
		tracker: tracker,
		desc:    wOpts.Desc,
		started: time.Now(),
	}
	tw.update(time.Time{})
	return tw, nil
}

type trackingProvider struct {
	store content.Provider
}

func (t *trackingProvider) ReaderAt(ctx context.Context, desc ocispec.Descriptor) (content.ReaderAt, error) {
	ra, err := t.store.ReaderAt(ctx, desc)
	if err != nil {
		return nil, err
	}

	tracker, ok := FromContext(ctx)
	if !ok {
		return ra, nil
	}

	tr := &trackingReaderAt{
		ReaderAt: ra,
		tracker:  tracker,
		desc:     desc,
		started:  time.Now(),
	}
	tr.update(0, time.Time{})
	return tr, nil
}

type trackingWriter struct {
	content.Writer
	tracker Tracker
	desc    ocispec.Descriptor
	current atomic.Int64
	started time.Time
	done    atomic.Bool
}

func (w *trackingWriter) Write(p []byte) (n int, err error) {
	n, err = w.Writer.Write(p)
	if errors.Is(err, content.ErrReset) {
		w.resync()
	} else {
		w.current.Add(int64(n))
	}
	w.update(time.Time{})
	return n, err
}

func (w *trackingWriter) Commit(ctx context.Context, size int64, expected digest.Digest, opts ...content.Opt) error {
	err := w.Writer.Commit(ctx, size, expected, opts...)
	if errors.Is(err, content.ErrReset) {
		w.resync()
		w.update(time.Time{})
		return err
	}
	w.finish()
	return err
}

// Close ends a write that never committed, as a failed copy leaves it.
func (w *trackingWriter) Close() error {
	w.finish()
	return w.Writer.Close()
}

// resync sets the count to the offset of the writer after a reset.
func (w *trackingWriter) resync() {
	status, err := w.Status()
	if err != nil {
		w.current.Store(0)
		return
	}
	w.current.Store(status.Offset)
}

func (w *trackingWriter) finish() {
	if w.done.CompareAndSwap(false, true) {
		w.update(time.Now())
	}
}

func (w *trackingWriter) update(completed time.Time) {
	w.tracker.Update(Progress{
		Descriptor: w.desc,
		Action:     ActionUploading,
		Current:    w.current.Load(),
		Started:    w.started,
		Completed:  completed,
	})
}

// trackingReaderAt is safe for concurrent use, matching the io.ReaderAt contract.
type trackingReaderAt struct {
	content.ReaderAt
	tracker Tracker
	desc    ocispec.Descriptor
	current atomic.Int64
	started time.Time
	done    atomic.Bool
}

func (r *trackingReaderAt) ReadAt(p []byte, off int64) (n int, err error) {
	n, err = r.ReaderAt.ReadAt(p, off)
	current := r.current.Add(int64(n))
	if err == io.EOF {
		r.finish()
	} else {
		r.update(current, time.Time{})
	}
	return n, err
}

func (r *trackingReaderAt) Close() error {
	r.finish()
	return r.ReaderAt.Close()
}

func (r *trackingReaderAt) finish() {
	if r.done.CompareAndSwap(false, true) {
		r.update(r.current.Load(), time.Now())
	}
}

func (r *trackingReaderAt) update(current int64, completed time.Time) {
	r.tracker.Update(Progress{
		Descriptor: r.desc,
		Action:     ActionDownloading,
		Current:    min(current, r.desc.Size),
		Started:    r.started,
		Completed:  completed,
	})
}
