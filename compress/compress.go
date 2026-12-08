// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

// Package compress detects the compression of a stream from its first bytes,
// and decompresses it.
package compress

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zstd"
)

// Format is the compression of a stream.
type Format string

const (
	// None is a stream that is not compressed, or in a format that Detect
	// does not know.
	None Format = ""
	// Gzip is a gzip stream.
	Gzip Format = "gzip"
	// Zstd is a zstd stream, which may start with a skippable frame.
	Zstd Format = "zstd"
)

// MaxZstdWindow bounds the window that a zstd frame can ask for, so that a
// small stream cannot make the decoder allocate much memory. It is the
// largest window of zstd --long.
const MaxZstdWindow = 128 << 20

// MagicSize is the number of bytes that Detect needs.
const MagicSize = 4

const (
	gzipMagic = "\x1f\x8b"
	zstdMagic = "\x28\xb5\x2f\xfd"
	// zstdSkippableMagic is the magic of a skippable frame, with any value in
	// its low 4 bits.
	zstdSkippableMagic uint32 = 0x184d2a50
)

// Detect returns the format of a stream that starts with head, which needs
// at most MagicSize bytes.
func Detect(head []byte) Format {
	switch {
	case len(head) >= len(gzipMagic) && string(head[:len(gzipMagic)]) == gzipMagic:
		return Gzip
	case len(head) >= len(zstdMagic) && string(head[:len(zstdMagic)]) == zstdMagic:
		return Zstd
	case len(head) >= 4 && binary.LittleEndian.Uint32(head)&^0xf == zstdSkippableMagic:
		return Zstd
	}
	return None
}

// NewReader returns the decompressed stream of r, which is in format f.
func NewReader(f Format, r io.Reader) (io.ReadCloser, error) {
	switch f {
	case None:
		return io.NopCloser(r), nil
	case Gzip:
		g, err := gzip.NewReader(r)
		if err != nil {
			return nil, fmt.Errorf("reading gzip stream: %w", err)
		}
		return g, nil
	case Zstd:
		// One goroutine, so that a decode keeps to about one core.
		z, err := zstd.NewReader(r, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxWindow(MaxZstdWindow))
		if err != nil {
			return nil, fmt.Errorf("reading zstd stream: %w", err)
		}
		return z.IOReadCloser(), nil
	}
	return nil, fmt.Errorf("unknown compression %q", f)
}

// MaybeDecompress returns the decompressed stream of r if it is compressed in
// a format that Detect knows, or else the stream of r as it is.
func MaybeDecompress(r io.Reader) (io.ReadCloser, error) {
	br := bufio.NewReader(r)
	head, err := br.Peek(MagicSize)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return NewReader(Detect(head), br)
}

// ReaderAt is a stream that can also be read at any offset, such as a file.
type ReaderAt interface {
	io.Reader
	io.ReaderAt
}

// MaybeDecompressAt returns the decompressed content of r, read into memory,
// if it is compressed in a format that Detect knows, or else r as it is.
func MaybeDecompressAt(r ReaderAt) (ReaderAt, error) {
	var head [MagicSize]byte
	n, err := r.ReadAt(head[:], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	f := Detect(head[:n])
	if f == None {
		return r, nil
	}

	rc, err := NewReader(f, io.NewSectionReader(r, 0, math.MaxInt64))
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(data), nil
}
