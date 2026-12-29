// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package imagespec

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
)

// maxAhead is the size of the file of a download, which it uses as a ring: the
// most bytes that it writes past what the merge read of its blob.
const maxAhead = 64 << 20

// FetchAhead wraps the blob openers of the layers of an image, base layer first. An opener also starts the downloads of the next n-1 blobs in
// merge order, each to a 64 MiB ring file in dir (os.TempDir if empty) that it reads as it grows. Call stop after the merge: it does not wait for reads.
func FetchAhead(ctx context.Context, dir string, n int, open []func() (io.ReadCloser, error)) (opens []func() (io.ReadCloser, error), stop func()) {
	if n <= 1 {
		return open, func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	p := &layerFetch{
		ctx: ctx, cancel: cancel, blobs: open, dir: dir, ahead: n - 1,
		started: make([]bool, len(open)), dls: make([]*download, len(open)),
	}
	opens = make([]func() (io.ReadCloser, error), len(open))
	for i := range open {
		opens[i] = func() (io.ReadCloser, error) {
			return p.open(i)
		}
	}
	return opens, p.close
}

// layerFetch opens the blobs of the layers of an image. It downloads the next
// blobs in the order of [mergefs.Merge], from the top layer down.
type layerFetch struct {
	ctx    context.Context
	cancel context.CancelFunc
	blobs  []func() (io.ReadCloser, error)
	dir    string
	ahead  int // the number of blobs to download after the open blob

	mu      sync.Mutex
	started []bool      // the blob is open, or its download started
	dls     []*download // the downloads that the merge did not open
}

// open returns blob i, and starts the downloads of the blobs that the merge reads after it.
func (p *layerFetch) open(i int) (io.ReadCloser, error) {
	p.mu.Lock()
	dl := p.dls[i]
	p.dls[i] = nil
	p.started[i] = true
	for j := i - 1; j >= max(0, i-p.ahead); j-- {
		if !p.started[j] {
			p.started[j] = true
			p.dls[j] = p.fetch(p.blobs[j])
		}
	}
	p.mu.Unlock()
	if dl == nil {
		return p.blobs[i]()
	}
	return dl, nil
}

// close stops the downloads, and removes the blobs that the merge did not open.
// A download in a read of its blob ends when the read does.
func (p *layerFetch) close() {
	p.cancel()
	for _, dl := range p.dls {
		if dl != nil {
			_ = dl.Close()
		}
	}
}

// download is a blob that a goroutine writes to a temporary file. As a
// reader, it reads the file as far as the goroutine wrote it.
type download struct {
	f    *os.File
	left bool // the file is still in its directory
	stop context.CancelFunc

	mu            sync.Mutex
	cond          sync.Cond
	written, read int64
	err           error // io.EOF when the download is complete
	users         int   // the goroutine and the reader: the last one removes the file
}

func (p *layerFetch) fetch(open func() (io.ReadCloser, error)) *download {
	ctx, stop := context.WithCancel(p.ctx)
	dl := &download{stop: stop, users: 2}
	dl.cond.L = &dl.mu
	dl.f, dl.err = os.CreateTemp(p.dir, "layer-*")
	if dl.err != nil {
		stop()
		return dl
	}
	// Only the open file is used, so remove its name at once. Windows cannot do this.
	dl.left = os.Remove(dl.f.Name()) != nil
	go func() {
		defer stop()
		err := dl.run(ctx, open)
		dl.mu.Lock()
		dl.err = err
		dl.cond.Broadcast()
		dl.mu.Unlock()
		_ = dl.release()
	}()
	return dl
}

// run writes the blob to the file, and returns io.EOF at its end.
func (dl *download) run(ctx context.Context, open func() (io.ReadCloser, error)) (err error) {
	rc, err := open()
	if err != nil {
		return err
	}
	defer func() {
		// Close repeats the error of a failed read, so keep its error only after a complete read.
		if cerr := rc.Close(); err == io.EOF && cerr != nil {
			err = cerr
		}
	}()
	defer context.AfterFunc(ctx, func() {
		dl.mu.Lock()
		dl.cond.Broadcast()
		dl.mu.Unlock()
	})()
	buf := make([]byte, 1<<20)
	for {
		dl.mu.Lock()
		for dl.written-dl.read >= maxAhead && ctx.Err() == nil {
			dl.cond.Wait()
		}
		off := dl.written % maxAhead
		room := min(maxAhead-(dl.written-dl.read), maxAhead-off)
		dl.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := rc.Read(buf[:min(int64(len(buf)), room)])
		if _, werr := dl.f.WriteAt(buf[:n], off); werr != nil {
			return werr
		}
		dl.mu.Lock()
		dl.written += int64(n)
		dl.cond.Broadcast()
		dl.mu.Unlock()
		if err != nil {
			return err
		}
	}
}

func (dl *download) Read(p []byte) (int, error) {
	dl.mu.Lock()
	for dl.read == dl.written && dl.err == nil {
		dl.cond.Wait()
	}
	off, err := dl.read%maxAhead, dl.err
	n := min(int64(len(p)), dl.written-dl.read, maxAhead-off)
	dl.mu.Unlock()
	if n == 0 {
		return 0, err
	}
	m, err := dl.f.ReadAt(p[:n], off)
	dl.mu.Lock()
	dl.read += int64(m)
	dl.cond.Broadcast()
	dl.mu.Unlock()
	return m, err
}

// Close stops the download, and removes the file after the goroutine ends. It
// fails unless the reader read the whole blob, as only then is its digest checked.
func (dl *download) Close() error {
	dl.mu.Lock()
	err := dl.err
	switch {
	case err == nil || err == io.EOF && dl.read < dl.written:
		err = errors.New("blob closed before its end, so unverified")
	case err == io.EOF:
		err = nil
	}
	dl.mu.Unlock()
	dl.stop()
	return errors.Join(err, dl.release())
}

// release ends one use of the file, and removes it after the last one.
func (dl *download) release() error {
	dl.mu.Lock()
	dl.users--
	last := dl.users == 0
	dl.mu.Unlock()
	if !last || dl.f == nil {
		return nil
	}
	err := dl.f.Close()
	if dl.left {
		err = errors.Join(err, os.Remove(dl.f.Name()))
	}
	return err
}
