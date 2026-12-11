// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

// Package progress reports the progress of content store transfers to a
// Tracker carried in the context, as log.G carries a logger.
package progress

import (
	"context"
	"sync"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"golang.org/x/time/rate"
)

// Action is the direction of a content transfer.
type Action string

const (
	ActionDownloading Action = "downloading"
	ActionUploading   Action = "uploading"
)

// Progress is the state of one content transfer.
type Progress struct {
	// Descriptor is the content being transferred, and its size is the
	// transfer's total.
	Descriptor ocispec.Descriptor

	Action Action

	// Current is the number of bytes transferred so far.
	Current int64

	Started time.Time

	// Completed is when the transfer ended, successfully or not, or zero
	// while it is still running.
	Completed time.Time
}

// Tracker receives progress updates for content transfers.
type Tracker interface {
	// Update is called as each transfer starts and makes progress, and one
	// final time with Completed set when it ends.
	Update(Progress)
}

type contextKey struct{}

// WithTracker returns a new context with the given tracker attached.
func WithTracker(ctx context.Context, t Tracker) context.Context {
	return context.WithValue(ctx, contextKey{}, t)
}

// FromContext returns the Tracker from the context, if present.
func FromContext(ctx context.Context) (Tracker, bool) {
	t, ok := ctx.Value(contextKey{}).(Tracker)
	return t, ok
}

// G returns the Tracker from the context, or a no-op tracker if not present.
func G(ctx context.Context) Tracker {
	if t, ok := FromContext(ctx); ok {
		return t
	}
	return nopTracker{}
}

type nopTracker struct{}

func (nopTracker) Update(Progress) {}

// TrackerFunc is an adapter to allow ordinary functions to be used as Trackers.
type TrackerFunc func(Progress)

func (f TrackerFunc) Update(p Progress) {
	f(p)
}

// WithLimiter wraps a Tracker so updates are rate-limited.
//
// The wrapped tracker always receives the first and last (Completed) update for
// each transfer, while intermediate updates are propagated only when the
// limiter allows. A limiter that allows nothing, rate.NewLimiter(0, 0), leaves
// only the first and last.
func WithLimiter(t Tracker, limiter *rate.Limiter) Tracker {
	if t == nil {
		return nopTracker{}
	}
	if limiter == nil {
		return t
	}

	return &limitedTracker{
		tracker: t,
		limiter: limiter,
		seen:    make(map[progressKey]struct{}),
	}
}

type limitedTracker struct {
	tracker Tracker
	limiter *rate.Limiter

	mu   sync.Mutex
	seen map[progressKey]struct{}
}

type progressKey struct {
	action  Action
	digest  digest.Digest
	started time.Time
}

func (l *limitedTracker) Update(p Progress) {
	key := progressKey{action: p.Action, digest: p.Descriptor.Digest, started: p.Started}
	isLast := !p.Completed.IsZero()

	l.mu.Lock()
	_, seen := l.seen[key]
	if !seen {
		l.seen[key] = struct{}{}
	}
	if isLast {
		delete(l.seen, key)
	}
	l.mu.Unlock()

	if !seen || isLast || l.limiter.Allow() {
		l.tracker.Update(p)
	}
}
