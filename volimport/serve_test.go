// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package volimport_test

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	client "unikraft.com/cloud/sdk/platform/volimport"

	"unikraft.com/x/volimport"
)

var auth = strings.Repeat("c", 32)

// start runs Serve on dir and returns a connection to the service and the
// result of Serve.
func start(t *testing.T, dir string) (conn net.Conn, done <-chan error) {
	t.Helper()
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	t.Cleanup(func() { root.Close() })
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	res := make(chan error, 1)
	go func() { res <- volimport.Serve(t.Context(), ln, root, auth, 5*time.Second) }()
	conn, err = net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	return conn, res
}

type entry struct {
	name       string
	mode       uint32
	ino, nlink uint32
	data       string
}

// header returns the newc header of e and its name, with no padding.
func header(e entry) []byte {
	return fmt.Appendf(nil, "070701%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%s\x00",
		e.ino, e.mode, os.Getuid(), os.Getgid(), e.nlink, 0, len(e.data), 0, 0, 0, 0, len(e.name)+1, 0, e.name)
}

// archive returns a newc archive of the entries.
func archive(entries ...entry) []byte {
	var b bytes.Buffer
	for _, e := range append(entries, entry{name: "TRAILER!!!"}) {
		for _, part := range [][]byte{header(e), []byte(e.data)} {
			b.Write(part)
			b.Write(make([]byte, -b.Len()&3))
		}
	}
	return b.Bytes()
}

func TestServeWritesAnFS(t *testing.T) {
	src := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(src, "dir"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "dir", "file"), []byte("hello"), 0o640))
	require.NoError(t, os.WriteFile(filepath.Join(src, "tool"), []byte("#!"), 0o755))
	require.NoError(t, os.Symlink("dir/file", filepath.Join(src, "link")))
	require.NoError(t, os.Chmod(filepath.Join(src, "tool"), 0o755|fs.ModeSetuid|fs.ModeSetgid))
	require.NoError(t, os.Chmod(filepath.Join(src, "dir"), 0o755|fs.ModeSticky))
	mtime := time.Unix(1_000_000, 0)
	for _, name := range []string{"tool", "dir"} {
		require.NoError(t, os.Chtimes(filepath.Join(src, name), mtime, mtime))
	}

	dst := t.TempDir()
	conn, done := start(t, dst)
	_, _, err := client.CopyFS(t.Context(), conn, auth, os.DirFS(src), false)
	require.NoError(t, err)
	require.NoError(t, <-done)

	for _, name := range []string{"tool", "dir"} {
		want, err := os.Stat(filepath.Join(src, name))
		require.NoError(t, err)
		got, err := os.Stat(filepath.Join(dst, name))
		require.NoError(t, err)
		require.Equal(t, want.Mode(), got.Mode(), name)
		require.Equal(t, mtime, got.ModTime(), name)
	}
	target, err := os.Readlink(filepath.Join(dst, "link"))
	require.NoError(t, err)
	require.Equal(t, "dir/file", target)
}

func TestServeKeepsHardLinksAndSpecialFiles(t *testing.T) {
	dst := t.TempDir()
	conn, done := start(t, dst)
	ar := archive(
		entry{name: "d", mode: unix.S_IFDIR | 0o755},
		// One inode with its data on the last name, one with it on the first.
		entry{name: "d/a", mode: unix.S_IFREG | 0o644, ino: 7, nlink: 2},
		entry{name: "d/b", mode: unix.S_IFREG | 0o644, ino: 7, nlink: 2, data: "last"},
		entry{name: "c", mode: unix.S_IFREG | 0o644, ino: 8, nlink: 2, data: "first"},
		entry{name: "e", mode: unix.S_IFREG | 0o644, ino: 8, nlink: 2},
		entry{name: "fifo", mode: unix.S_IFIFO | 0o640},
	)
	_, _, err := client.Copy(t.Context(), conn, auth, bytes.NewReader(ar), false, 0)
	require.NoError(t, err)
	require.NoError(t, <-done)

	for _, tt := range [][3]string{{"d/a", "d/b", "last"}, {"c", "e", "first"}} {
		a, err := os.Stat(filepath.Join(dst, tt[0]))
		require.NoError(t, err)
		b, err := os.Stat(filepath.Join(dst, tt[1]))
		require.NoError(t, err)
		require.True(t, os.SameFile(a, b), "%s and %s are not one file", tt[0], tt[1])
		data, err := os.ReadFile(filepath.Join(dst, tt[0]))
		require.NoError(t, err)
		require.Equal(t, tt[2], string(data))
	}
	fi, err := os.Stat(filepath.Join(dst, "fifo"))
	require.NoError(t, err)
	require.Equal(t, fs.ModeNamedPipe|0o640, fi.Mode())
}

func TestServeReplacesWhatIsOnTheVolume(t *testing.T) {
	dst := t.TempDir()
	for _, ar := range [][]byte{
		archive(
			entry{name: "a", mode: unix.S_IFREG | 0o644, ino: 7, nlink: 2, data: "old"},
			entry{name: "b", mode: unix.S_IFREG | 0o644, ino: 7, nlink: 2},
			entry{name: "keep", mode: unix.S_IFREG | 0o644, data: "keep"},
			entry{name: "l1", mode: unix.S_IFLNK | 0o777, data: "keep"},
			entry{name: "l2", mode: unix.S_IFLNK | 0o777, data: "keep"},
		),
		archive(
			entry{name: "a", mode: unix.S_IFREG | 0o644, data: "1"},
			entry{name: "b", mode: unix.S_IFREG | 0o644, data: "2"},
			entry{name: "l1", mode: unix.S_IFLNK | 0o777, data: "a"},
			entry{name: "l2", mode: unix.S_IFREG | 0o644, data: "new"},
		),
	} {
		conn, done := start(t, dst)
		_, _, err := client.Copy(t.Context(), conn, auth, bytes.NewReader(ar), false, 0)
		require.NoError(t, err)
		require.NoError(t, <-done)
	}

	for name, want := range map[string]string{"a": "1", "keep": "keep", "l1": "1"} {
		data, err := os.ReadFile(filepath.Join(dst, name))
		require.NoError(t, err)
		require.Equal(t, want, string(data), name)
	}
}

func TestServeRefusesNamesThatLeaveTheRoot(t *testing.T) {
	outside := t.TempDir()
	tests := []struct {
		name    string
		entries []entry
		escaped func(dst string) string
	}{
		{
			name:    "dot dot",
			entries: []entry{{name: "../escaped", mode: unix.S_IFREG | 0o644}},
			escaped: func(dst string) string { return filepath.Join(dst, "..", "escaped") },
		},
		{
			name: "through a symlink",
			entries: []entry{
				{name: "out", mode: unix.S_IFLNK | 0o777, data: outside},
				{name: "out/escaped", mode: unix.S_IFREG | 0o644},
			},
			escaped: func(string) string { return filepath.Join(outside, "escaped") },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dst := t.TempDir()
			conn, done := start(t, dst)
			_, _, err := client.Copy(t.Context(), conn, auth, bytes.NewReader(archive(tt.entries...)), false, 0)
			require.ErrorContains(t, err, "escaped")
			require.NoError(t, conn.Close())
			require.Error(t, <-done)
			require.NoFileExists(t, tt.escaped(dst))
		})
	}
}

func TestServeRefusesAWrongCookie(t *testing.T) {
	conn, done := start(t, t.TempDir())
	_, _, err := client.Copy(t.Context(), conn, strings.ToUpper(auth), bytes.NewReader(archive()), false, 0)
	require.ErrorContains(t, err, "authentication failed: wrong auth cookie")
	require.ErrorContains(t, <-done, "wrong auth cookie")
}

func TestServeFailsOnABrokenStream(t *testing.T) {
	badOwner := header(entry{name: "f", mode: unix.S_IFREG | 0o644})
	copy(badOwner[22:], "FFFFFFFF")
	tests := []struct {
		name   string
		stream []byte
		err    string
	}{
		{
			name:   "peer closes inside a file",
			stream: append(header(entry{name: "f", mode: unix.S_IFREG | 0o644, data: strings.Repeat("x", 100)}), "xx"...),
			err:    "f: writing data: EOF",
		},
		{
			name:   "owner that does not fit an int",
			stream: badOwner,
			err:    "f: owner 4294967295:",
		},
		{
			name:   "entry with no file type",
			stream: header(entry{name: "f", mode: 0o644}),
			err:    "f: unsupported file type",
		},
		{
			name:   "empty link target",
			stream: header(entry{name: "l", mode: unix.S_IFLNK | 0o777}),
			err:    "link target size 0",
		},
		{
			name:   "name longer than a path",
			stream: header(entry{name: strings.Repeat("n", 5000), mode: unix.S_IFREG | 0o644}),
			err:    "name size 5001",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn, done := start(t, t.TempDir())
			_, err := conn.Write(append([]byte(auth), tt.stream...))
			require.NoError(t, err)
			require.NoError(t, conn.(*net.TCPConn).CloseWrite())
			_, err = io.ReadAll(conn)
			require.NoError(t, err)
			require.ErrorContains(t, <-done, tt.err)
		})
	}
}
