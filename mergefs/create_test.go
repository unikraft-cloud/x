// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package mergefs

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/unikraft/go-archivefs"
	"github.com/unikraft/go-archivefs/cpio"
	"github.com/unikraft/go-archivefs/erofs"
)

// imageLayers is a small image with the types and the metadata that an image keeps.
func imageLayers() [][]ent {
	ping := reg("usr/bin/ping", "elf")
	ping.h.Mode = 0o4755
	ping.h.PAXRecords = map[string]string{
		"SCHILY.xattr.security.capability": "\x01\x00\x00\x02\x00\x20\x00\x00",
		"SCHILY.xattr.user.a%3Db":          "escaped",
	}
	owned := reg("home/u/f", "data")
	owned.h.Uid, owned.h.Gid = 1000, 1001
	root := dir(".")
	root.h.Mode, root.h.Uid, root.h.Gid = 0o750, 1, 2
	return [][]ent{
		{
			root, dir("usr"), dir("usr/bin"), ping, link("usr/bin/ping6", "usr/bin/ping"),
			dir("etc"), reg("etc/old", "old"), dir("home"), dir("home/u"), owned,
			{h: &tar.Header{Typeflag: tar.TypeChar, Name: "dev/null", Mode: 0o666, Devmajor: 1, Devminor: 3, ModTime: t0}},
			sym("bin", "usr/bin"), reg("big", strings.Repeat("b", 10000)),
		},
		{wh("etc/old"), reg("etc/new", "new")},
	}
}

// mergedImage returns the merged tree of imageLayers, to compare an image with it.
func mergedImage(t *testing.T) *FS {
	layers, _ := tarLayers(t, imageLayers())
	f, err := Merge(context.Background(), layers, InMemory())
	require.NoError(t, err)
	return f
}

// sameTree checks that got has the entries of want, the root included, with the same metadata, data and hard links.
func sameTree(t *testing.T, want, got fs.FS, xattrs bool) {
	t.Helper()
	inos := map[uint64]uint64{}
	n := 0
	require.NoError(t, fs.WalkDir(want, ".", func(name string, d fs.DirEntry, err error) error {
		require.NoError(t, err)
		n++
		w, err := d.Info()
		require.NoError(t, err)
		g, err := fs.Lstat(got, name)
		require.NoError(t, err, name)
		require.Equal(t, w.Mode(), g.Mode(), name)
		require.Equal(t, archivefs.GetUID(w.Sys()), archivefs.GetUID(g.Sys()), name)
		require.Equal(t, archivefs.GetGID(w.Sys()), archivefs.GetGID(g.Sys()), name)
		switch w.Mode().Type() {
		case 0:
			wd, err := fs.ReadFile(want, name)
			require.NoError(t, err)
			gd, err := fs.ReadFile(got, name)
			require.NoError(t, err, name)
			require.Equal(t, wd, gd, name)
		case fs.ModeSymlink:
			wt, err := fs.ReadLink(want, name)
			require.NoError(t, err)
			gt, err := fs.ReadLink(got, name)
			require.NoError(t, err, name)
			require.Equal(t, wt, gt, name)
		case fs.ModeDevice | fs.ModeCharDevice, fs.ModeDevice:
			require.Equal(t, archivefs.GetDevMajor(w.Sys()), archivefs.GetDevMajor(g.Sys()), name)
			require.Equal(t, archivefs.GetDevMinor(w.Sys()), archivefs.GetDevMinor(g.Sys()), name)
		}
		if !d.IsDir() {
			wi, gi := archivefs.GetIno(w.Sys()), archivefs.GetIno(g.Sys())
			if prev, ok := inos[wi]; ok {
				require.Equal(t, prev, gi, "%s must be a hard link", name)
			}
			inos[wi] = gi
		}
		if xattrs {
			wx, err := archivefs.GetXattrs(w.Sys())
			require.NoError(t, err)
			gx, err := archivefs.GetXattrs(g.Sys())
			require.NoError(t, err)
			require.Len(t, gx, len(wx), name)
			for k, v := range wx {
				require.Equal(t, v, gx[k], "%s: %s", name, k)
			}
		}
		return nil
	}))
	m := 0
	require.NoError(t, fs.WalkDir(got, ".", func(string, fs.DirEntry, error) error { m++; return nil }))
	require.Equal(t, n, m, "the number of entries")
}

func TestEROFS(t *testing.T) {
	t.Parallel()

	write := func() []byte {
		layers, _ := tarLayers(t, imageLayers())
		f, err := os.Create(filepath.Join(t.TempDir(), "img"))
		require.NoError(t, err)
		defer func() { require.NoError(t, f.Close()) }()
		require.NoError(t, EROFS(context.Background(), f, layers, WithSpoolDir(t.TempDir())))
		if fsck, err := exec.LookPath("fsck.erofs"); err == nil {
			out, err := exec.Command(fsck, f.Name()).CombinedOutput()
			require.NoError(t, err, string(out))
		}
		img, err := os.ReadFile(f.Name())
		require.NoError(t, err)
		return img
	}
	img := write()
	require.True(t, bytes.Equal(img, write()), "two images of the same layers must be the same")

	got, err := erofs.Open(bytes.NewReader(img))
	require.NoError(t, err)
	sameTree(t, mergedImage(t), got, true)

	fi, err := got.Lstat("usr/bin/ping")
	require.NoError(t, err)
	xattrs, err := archivefs.GetXattrs(fi.Sys())
	require.NoError(t, err)
	require.Equal(t, "escaped", xattrs["user.a=b"])
}

func TestCPIO(t *testing.T) {
	t.Parallel()

	write := func() []byte {
		layers, _ := tarLayers(t, imageLayers())
		var buf bytes.Buffer
		require.NoError(t, CPIO(context.Background(), &buf, layers, InMemory()))
		return buf.Bytes()
	}
	archive := write()
	require.Equal(t, archive, write(), "two archives of the same layers must be the same")

	got, err := cpio.OpenFS(bytes.NewReader(archive))
	require.NoError(t, err)
	sameTree(t, mergedImage(t), got, false)
}

func TestCreateMaxOutputSize(t *testing.T) {
	t.Parallel()

	// Each one-byte file takes a whole block of the EROFS image and a header of the CPIO archive.
	var files []ent
	for i := range 1000 {
		files = append(files, reg(fmt.Sprintf("f%d", i), "x"))
	}
	layers, _ := tarLayers(t, [][]ent{files})
	erofsImage := func(limit int64) error {
		f, err := os.Create(filepath.Join(t.TempDir(), "img"))
		require.NoError(t, err)
		defer func() { require.NoError(t, f.Close()) }()
		return EROFS(context.Background(), f, layers, InMemory(), WithMaxSize(1000), WithMaxOutputSize(limit))
	}
	cpioArchive := func(limit int64) error {
		return CPIO(context.Background(), &bytes.Buffer{}, layers, InMemory(), WithMaxSize(1000), WithMaxOutputSize(limit))
	}

	require.ErrorIs(t, erofsImage(64<<10), ErrTooLarge)
	require.NoError(t, erofsImage(64<<20))
	require.ErrorIs(t, cpioArchive(64<<10), ErrTooLarge)
	require.NoError(t, cpioArchive(64<<20))
}

func TestCreateCanceled(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	layers, _ := tarLayers(t, imageLayers())
	f, err := os.Create(filepath.Join(t.TempDir(), "img"))
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()
	require.ErrorIs(t, EROFS(ctx, f, layers, InMemory()), context.Canceled)
	require.ErrorIs(t, CPIO(ctx, &bytes.Buffer{}, layers, InMemory()), context.Canceled)
}

func TestCreateCanceledInFile(t *testing.T) {
	t.Parallel()

	// The context ends while the data of a large file is written.
	layers, _ := tarLayers(t, [][]ent{{reg("big", strings.Repeat("b", 4<<20))}})
	f, err := os.Create(filepath.Join(t.TempDir(), "img"))
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.ErrorIs(t, EROFS(ctx, &cancelWriter{WriterAt: f, cancel: cancel, n: 1 << 20}, layers, InMemory()), context.Canceled)

	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	require.ErrorIs(t, CPIO(ctx, &cancelWriter{Writer: &bytes.Buffer{}, cancel: cancel, n: 1 << 20}, layers, InMemory()), context.Canceled)
}

func TestCreateCanceledWithoutData(t *testing.T) {
	t.Parallel()

	// The context ends while an image of only directories is written.
	var dirs []ent
	for i := range 100 {
		dirs = append(dirs, dir(fmt.Sprintf("d%d", i)))
	}
	layers, _ := tarLayers(t, [][]ent{dirs})
	f, err := os.Create(filepath.Join(t.TempDir(), "img"))
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.ErrorIs(t, EROFS(ctx, &cancelWriter{WriterAt: f, cancel: cancel, n: 1}, layers, InMemory()), context.Canceled)

	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	require.ErrorIs(t, CPIO(ctx, &cancelWriter{Writer: &bytes.Buffer{}, cancel: cancel, n: 1}, layers, InMemory()), context.Canceled)
}

// cancelWriter cancels a context after n bytes are written to it.
type cancelWriter struct {
	io.Writer
	io.WriterAt
	cancel context.CancelFunc
	n      int
}

func (c *cancelWriter) count(n int) {
	c.n -= n
	if c.n <= 0 {
		c.cancel()
	}
}

func (c *cancelWriter) Write(p []byte) (int, error) {
	n, err := c.Writer.Write(p)
	c.count(n)
	return n, err
}

func (c *cancelWriter) WriteAt(p []byte, off int64) (int, error) {
	n, err := c.WriterAt.WriteAt(p, off)
	c.count(n)
	return n, err
}
