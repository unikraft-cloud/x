// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package compress

import (
	"bytes"
	"io"
	"testing"

	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

func compressed(t *testing.T, f Format, data []byte) []byte {
	t.Helper()

	var buf bytes.Buffer
	var w io.WriteCloser
	switch f {
	case Gzip:
		w = gzip.NewWriter(&buf)
	case Zstd:
		z, err := zstd.NewWriter(&buf)
		require.NoError(t, err)
		w = z
	default:
		return data
	}
	_, err := w.Write(data)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return buf.Bytes()
}

func TestDetect(t *testing.T) {
	for name, tc := range map[string]struct {
		head []byte
		want Format
	}{
		"empty":         {nil, None},
		"short":         {[]byte{0x1f}, None},
		"plain":         {[]byte("ustar"), None},
		"gzip":          {[]byte{0x1f, 0x8b, 0x08, 0x00}, Gzip},
		"gzip, 2 bytes": {[]byte{0x1f, 0x8b}, Gzip},
		"zstd":          {[]byte{0x28, 0xb5, 0x2f, 0xfd}, Zstd},
		"skippable":     {[]byte{0x5a, 0x2a, 0x4d, 0x18}, Zstd},
		"skippable, 3":  {[]byte{0x5a, 0x2a, 0x4d}, None},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.want, Detect(tc.head))
		})
	}
}

func TestMaybeDecompress(t *testing.T) {
	data := bytes.Repeat([]byte("some data "), 1000)
	skippable := append([]byte{0x50, 0x2a, 0x4d, 0x18, 3, 0, 0, 0, 'a', 'b', 'c'}, compressed(t, Zstd, data)...)

	for name, input := range map[string][]byte{
		"plain":     data,
		"gzip":      compressed(t, Gzip, data),
		"zstd":      compressed(t, Zstd, data),
		"skippable": skippable,
	} {
		t.Run(name, func(t *testing.T) {
			rc, err := MaybeDecompress(bytes.NewReader(input))
			require.NoError(t, err)
			got, err := io.ReadAll(rc)
			require.NoError(t, err)
			require.NoError(t, rc.Close())
			require.Equal(t, data, got)
		})
	}

	t.Run("shorter than the magic", func(t *testing.T) {
		rc, err := MaybeDecompress(bytes.NewReader([]byte("ab")))
		require.NoError(t, err)
		got, err := io.ReadAll(rc)
		require.NoError(t, err)
		require.Equal(t, "ab", string(got))
	})

	t.Run("bad gzip", func(t *testing.T) {
		_, err := MaybeDecompress(bytes.NewReader([]byte{0x1f, 0x8b, 0, 0}))
		require.ErrorContains(t, err, "gzip")
	})
}

func TestMaybeDecompressAt(t *testing.T) {
	data := bytes.Repeat([]byte("some data "), 1000)
	for name, input := range map[string][]byte{
		"plain": data,
		"gzip":  compressed(t, Gzip, data),
		"zstd":  compressed(t, Zstd, data),
	} {
		t.Run(name, func(t *testing.T) {
			r, err := MaybeDecompressAt(bytes.NewReader(input))
			require.NoError(t, err)
			got := make([]byte, len(data))
			_, err = r.ReadAt(got, 0)
			require.NoError(t, err)
			require.Equal(t, data, got)
		})
	}

	t.Run("plain is not copied", func(t *testing.T) {
		in := bytes.NewReader(data)
		r, err := MaybeDecompressAt(in)
		require.NoError(t, err)
		require.Same(t, in, r)
	})

	t.Run("shorter than the magic", func(t *testing.T) {
		r, err := MaybeDecompressAt(bytes.NewReader([]byte("ab")))
		require.NoError(t, err)
		got, err := io.ReadAll(r)
		require.NoError(t, err)
		require.Equal(t, "ab", string(got))
	})

	t.Run("corrupt", func(t *testing.T) {
		gz := compressed(t, Gzip, data)
		_, err := MaybeDecompressAt(bytes.NewReader(gz[:len(gz)/2]))
		require.Error(t, err)
	})
}

func TestMaxZstdWindow(t *testing.T) {
	// Without a content size, the frame keeps the window of the encoder.
	var buf bytes.Buffer
	z, err := zstd.NewWriter(&buf, zstd.WithWindowSize(2*MaxZstdWindow))
	require.NoError(t, err)
	_, err = io.Copy(z, io.LimitReader(zeros{}, 1<<20))
	require.NoError(t, err)
	require.NoError(t, z.Close())

	rc, err := MaybeDecompress(&buf)
	require.NoError(t, err)
	_, err = io.ReadAll(rc)
	require.ErrorIs(t, err, zstd.ErrWindowSizeExceeded)
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}
