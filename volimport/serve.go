// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

// Package volimport is the service side of a volume import. It receives the
// entries of a newc cpio archive over one connection and writes them to a
// directory.
package volimport

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	statusError  = -1
	statusTerm   = 0
	statusCont   = 1
	statusFSInfo = 2

	maxMsgLen = 1024
	maxPath   = 4096

	trailer = "TRAILER!!!"
)

// The fields of a newc header after the magic, 8 hex digits each.
const (
	fieldIno = iota
	fieldMode
	fieldUID
	fieldGID
	fieldNlink
	fieldMtime
	fieldSize
	fieldDevMajor
	fieldDevMinor
	fieldRdevMajor
	fieldRdevMinor
	fieldNameSize
	fieldCheck
	numFields
)

type header [numFields]uint32

// idleConn restarts the deadline on every read and write.
type idleConn struct {
	net.Conn
	idle time.Duration
}

func (c idleConn) Read(p []byte) (int, error) {
	if c.idle > 0 {
		if err := c.SetReadDeadline(time.Now().Add(c.idle)); err != nil {
			return 0, err
		}
	}
	return c.Conn.Read(p)
}

func (c idleConn) Write(p []byte) (int, error) {
	if c.idle > 0 {
		if err := c.SetWriteDeadline(time.Now().Add(c.idle)); err != nil {
			return 0, err
		}
	}
	return c.Conn.Write(p)
}

type session struct {
	conn  net.Conn
	r     *bufio.Reader
	root  *os.Root
	links map[[3]uint32]string
}

// Serve accepts one connection on ln, checks that it starts with auth and
// writes the entries it sends to root. It closes ln. An idle above zero is
// the longest that Serve waits for the peer, each time it waits.
func Serve(ctx context.Context, ln net.Listener, root *os.Root, auth string, idle time.Duration) error {
	if auth == "" {
		return errors.New("empty auth cookie")
	}
	if tl, ok := ln.(*net.TCPListener); ok && idle > 0 {
		if err := tl.SetDeadline(time.Now().Add(idle)); err != nil {
			return err
		}
	}
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	conn, err := ln.Accept()
	stop()
	ln.Close()
	if err != nil {
		return fmt.Errorf("accepting connection: %w", err)
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()

	s := &session{
		conn:  idleConn{conn, idle},
		root:  root,
		links: map[[3]uint32]string{},
	}
	s.r = bufio.NewReaderSize(s.conn, 64<<10)

	cookie := make([]byte, len(auth))
	if _, err := io.ReadFull(s.r, cookie); err != nil {
		return fmt.Errorf("reading auth cookie: %w", err)
	}
	if subtle.ConstantTimeCompare(cookie, []byte(auth)) != 1 {
		err := errors.New("wrong auth cookie")
		return errors.Join(err, s.sendError(err), s.sendFrame(statusTerm, nil))
	}
	if err := s.sendFSInfo(statusFSInfo); err != nil {
		return err
	}

	if err := s.extract(); err != nil {
		err = errors.Join(err, s.sendError(err), s.sendFSInfo(statusTerm))
		// The peer can still be sending entries. A close with unread data
		// resets the connection, and the peer then loses the error.
		_, _ = io.Copy(io.Discard, s.r)
		return err
	}
	if err := s.sendFSInfo(statusTerm); err != nil {
		return err
	}
	// The peer sends the cookie back when it has the result. Everything is
	// written at this point, thus a peer that does not is not an error.
	_, _ = io.ReadFull(s.r, cookie)
	return nil
}

func (s *session) sendFrame(status int32, msg []byte) error {
	b := binary.LittleEndian.AppendUint32(make([]byte, 0, 8+len(msg)), uint32(status))
	b = binary.LittleEndian.AppendUint32(b, uint32(len(msg)))
	_, err := s.conn.Write(append(b, msg...))
	return err
}

func (s *session) sendError(err error) error {
	msg := err.Error()
	// Clients drop the last byte of the message.
	return s.sendFrame(statusError, []byte(msg[:min(len(msg), maxMsgLen-1)]+"\n"))
}

func (s *session) sendFSInfo(status int32) error {
	var st unix.Statfs_t
	if err := unix.Statfs(s.root.Name(), &st); err != nil {
		return fmt.Errorf("statfs %s: %w", s.root.Name(), err)
	}
	b := binary.LittleEndian.AppendUint64(nil, st.Bfree*uint64(st.Bsize))
	b = binary.LittleEndian.AppendUint64(b, st.Blocks*uint64(st.Bsize))
	b = binary.LittleEndian.AppendUint64(b, uint64(st.Namelen))
	return s.sendFrame(status, b)
}

// readHeader reads the header and the name of the next entry. The stream has
// no padding after the name or after the data.
func (s *session) readHeader() (h header, name string, err error) {
	var raw [6 + 8*numFields]byte
	if _, err := io.ReadFull(s.r, raw[:]); err != nil {
		return h, "", fmt.Errorf("reading header: %w", err)
	}
	if magic := string(raw[:6]); magic != "070701" && magic != "070702" {
		return h, "", fmt.Errorf("entry has wrong magic %q", magic)
	}
	for i := range h {
		v, err := strconv.ParseUint(string(raw[6+8*i:14+8*i]), 16, 32)
		if err != nil {
			return h, "", fmt.Errorf("parsing header: %w", err)
		}
		h[i] = uint32(v)
	}
	if h[fieldNameSize] == 0 || h[fieldNameSize] > maxPath {
		return h, "", fmt.Errorf("name size %d is not in 1..%d", h[fieldNameSize], maxPath)
	}
	buf := make([]byte, h[fieldNameSize])
	if _, err := io.ReadFull(s.r, buf); err != nil {
		return h, "", fmt.Errorf("reading name: %w", err)
	}
	name, _, _ = strings.Cut(string(buf), "\x00")
	return h, name, nil
}

type dir struct {
	name string
	h    header
}

func (s *session) extract() error {
	var dirs []dir
	for {
		h, name, err := s.readHeader()
		if err != nil {
			return err
		}
		if name == trailer {
			break
		}
		if err := s.sendFrame(statusCont, nil); err != nil {
			return err
		}
		// Names are relative to the root, with or without a leading slash.
		// The root refuses the names that leave it.
		name = path.Clean(strings.TrimLeft(name, "/"))

		typ := h[fieldMode] & unix.S_IFMT
		switch typ {
		case unix.S_IFDIR:
		case unix.S_IFREG, unix.S_IFLNK, unix.S_IFCHR, unix.S_IFBLK, unix.S_IFIFO, unix.S_IFSOCK:
			if name == "." {
				break
			}
			// A write to a name that exists can reach another name of its
			// inode, or the target of a symlink.
			if err := s.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		default:
			return fmt.Errorf("%s: unsupported file type %#o", name, typ)
		}

		switch typ {
		case unix.S_IFREG:
			err = s.file(name, h)
		case unix.S_IFLNK:
			err = s.symlink(name, h)
		default:
			if _, err := io.CopyN(io.Discard, s.r, int64(h[fieldSize])); err != nil {
				return fmt.Errorf("%s: reading data: %w", name, err)
			}
			if name == "." {
				continue
			}
			if typ != unix.S_IFDIR {
				err = s.special(name, h)
			} else if err = s.root.Mkdir(name, 0o777); err == nil || errors.Is(err, fs.ErrExist) {
				// A directory gets its metadata after its children, because
				// they change its mtime and can need its write permission.
				dirs = append(dirs, dir{name, h})
				err = nil
			}
		}
		if err != nil {
			return err
		}
	}
	for _, d := range slices.Backward(dirs) {
		if err := s.setMeta(d.name, d.h); err != nil {
			return err
		}
	}
	return nil
}

func (s *session) file(name string, h header) error {
	key := [3]uint32{h[fieldDevMajor], h[fieldDevMinor], h[fieldIno]}
	first, linked := s.links[key]
	linked = linked && h[fieldNlink] > 1 && first != name
	switch {
	case linked:
		if err := s.root.Link(first, name); err != nil {
			return err
		}
	case h[fieldNlink] > 1:
		s.links[key] = name
	}
	// Archives carry the data of an inode on its first or on its last name,
	// thus a link with no data must not truncate the file.
	if !linked || h[fieldSize] > 0 {
		f, err := s.root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		_, err = io.CopyN(f, s.r, int64(h[fieldSize]))
		if err = errors.Join(err, f.Close()); err != nil {
			return fmt.Errorf("%s: writing data: %w", name, err)
		}
	}
	if err := s.setMeta(name, h); err != nil {
		return err
	}
	return s.sendFrame(statusCont, nil)
}

func (s *session) symlink(name string, h header) error {
	if h[fieldSize] == 0 || h[fieldSize] > maxPath {
		return fmt.Errorf("%s: link target size %d is not in 1..%d", name, h[fieldSize], maxPath)
	}
	target := make([]byte, h[fieldSize])
	if _, err := io.ReadFull(s.r, target); err != nil {
		return fmt.Errorf("%s: reading link target: %w", name, err)
	}
	if err := s.root.Symlink(string(target), name); err != nil {
		return err
	}
	if err := s.lchown(name, h); err != nil {
		return err
	}
	return s.sendFrame(statusCont, nil)
}

// special makes a device node, a fifo or a socket.
func (s *session) special(name string, h header) error {
	parent, err := s.root.Open(path.Dir(name))
	if err != nil {
		return err
	}
	defer parent.Close()
	dev := unix.Mkdev(h[fieldRdevMajor], h[fieldRdevMinor])
	err = unix.Mknodat(int(parent.Fd()), path.Base(name), h[fieldMode]&unix.S_IFMT, int(dev))
	if err != nil {
		return &fs.PathError{Op: "mknodat", Path: name, Err: err}
	}
	return s.setMeta(name, h)
}

// lchown refuses the ids that do not fit an int on a 32-bit platform. The
// highest of them means "no change" to the kernel.
func (s *session) lchown(name string, h header) error {
	uid, gid := h[fieldUID], h[fieldGID]
	if uid > math.MaxInt32 || gid > math.MaxInt32 {
		return fmt.Errorf("%s: owner %d:%d is out of range", name, uid, gid)
	}
	return s.root.Lchown(name, int(uid), int(gid))
}

// setMeta sets the owner first, because a change of owner clears the setuid
// and setgid bits.
func (s *session) setMeta(name string, h header) error {
	if err := s.lchown(name, h); err != nil {
		return err
	}
	mode := fs.FileMode(h[fieldMode] & 0o777)
	if h[fieldMode]&unix.S_ISUID != 0 {
		mode |= fs.ModeSetuid
	}
	if h[fieldMode]&unix.S_ISGID != 0 {
		mode |= fs.ModeSetgid
	}
	if h[fieldMode]&unix.S_ISVTX != 0 {
		mode |= fs.ModeSticky
	}
	if err := s.root.Chmod(name, mode); err != nil {
		return err
	}
	mtime := time.Unix(int64(h[fieldMtime]), 0)
	return s.root.Chtimes(name, mtime, mtime)
}
