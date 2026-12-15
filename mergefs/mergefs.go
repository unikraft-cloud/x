// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) 2026, Unikraft GmbH.
// Licensed under the BSD-3-Clause License (the "License").
// You may not use this file except in compliance with the License.

package mergefs

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"time"
)

// Layer opens the uncompressed tar stream of one layer. Merge calls it one
// time, when it starts to read the layer.
type Layer func() (io.ReadCloser, error)

// Option configures Merge.
type Option func(*options)

type options struct {
	spoolDir   string
	spoolFile  *os.File // for tests
	inMemory   bool
	maxSize    int64
	maxMeta    int64
	maxEntries int64
	maxRead    int64
	maxOutput  int64
}

var (
	// ErrTooLarge is the error of Merge when the file data is larger than WithMaxSize allows,
	// and of EROFS and CPIO when the output is larger than WithMaxOutputSize allows.
	ErrTooLarge = errors.New("rootfs is too large")
	// ErrMetaTooLarge is the error of Merge when the metadata is larger than WithMaxMetaSize allows.
	ErrMetaTooLarge = errors.New("metadata of the rootfs is too large")
	// ErrTooManyEntries is the error of Merge when the layers have more entries than WithMaxEntries allows.
	ErrTooManyEntries = errors.New("rootfs has too many entries")
	// ErrLayersTooLarge is the error of Merge when it reads more from the layers than WithMaxReadSize allows.
	ErrLayersTooLarge = errors.New("layers are too large")
)

// WithSpoolDir sets the directory of the temporary files of Merge: the spool
// and the scratch file. The default is os.TempDir().
func WithSpoolDir(dir string) Option { return func(o *options) { o.spoolDir = dir } }

// InMemory keeps the file data in memory and not in temporary files.
func InMemory() Option { return func(o *options) { o.inMemory = true } }

// WithMaxSize makes Merge fail with ErrTooLarge when it holds more than n
// bytes of file data at once, on disk or in memory.
func WithMaxSize(n int64) Option { return func(o *options) { o.maxSize = n } }

// WithMaxOutputSize makes EROFS and CPIO fail with ErrTooLarge when they would
// write more than n bytes to dst. Merge ignores it.
func WithMaxOutputSize(n int64) Option { return func(o *options) { o.maxOutput = n } }

// WithMaxMetaSize makes Merge fail with ErrMetaTooLarge when the names, xattrs
// and link targets of the entries, which stay in memory, add up to more than n
// bytes. For the memory of the xattrs, an entry with xattrs counts 384 bytes
// more, and each xattr 192 bytes more than its name and value.
func WithMaxMetaSize(n int64) Option { return func(o *options) { o.maxMeta = n } }

// WithMaxEntries makes Merge fail with ErrTooManyEntries when the layers hold
// more than n entries, counting the directories that their paths imply.
func WithMaxEntries(n int64) Option { return func(o *options) { o.maxEntries = n } }

// WithMaxReadSize makes Merge fail with ErrLayersTooLarge when it reads more
// than n bytes from the uncompressed layers, all of them together. The holes
// of a hidden sparse file that Merge keeps for a later hard link of the same
// layer count too.
func WithMaxReadSize(n int64) Option { return func(o *options) { o.maxRead = n } }

const (
	// readOverhead is what the layers may hold besides the file data that
	// WithLimits allows: headers, padding and data after each archive.
	readOverhead      = 64 << 20
	defaultMaxMeta    = 256 << 20
	defaultMaxEntries = 1_000_000
)

// WithLimits sets every limit for a rootfs of at most size bytes of file
// data: WithMaxSize(size), WithMaxReadSize of twice that plus 64 MiB,
// WithMaxMetaSize(256 MiB) and WithMaxEntries(1,000,000). An option after it
// overrides one of these.
func WithLimits(size int64) Option {
	return func(o *options) {
		o.maxSize = size
		o.maxRead = math.MaxInt64
		if size <= (math.MaxInt64-readOverhead)/2 {
			o.maxRead = 2*size + readOverhead
		}
		o.maxMeta = defaultMaxMeta
		o.maxEntries = defaultMaxEntries
	}
}

// Inode is the FileInfo.Sys() value of all entries. Hard links share one
// Inode, and its getters match the go-archivefs interfaces.
type Inode struct {
	Ino          uint64
	Nlink        uint32
	UID, GID     uint32
	Major, Minor uint32            // device numbers of char and block devices
	Xattrs       map[string]string // nil when there are no xattrs

	mode   fs.FileMode
	size   int64
	mtime  time.Time
	target string           // symlink target
	off    int64            // spool offset
	data   []byte           // data in memory
	rank   int64            // rank of the header that last set uid, gid and mtime
	xs     map[string]xattr // the kept xattr of each name
	xlist  int              // bytes of the names in xs, as listxattr counts them
	fwd    *Inode           // set when two pending inodes become one
	state  state
}

// GetIno implements archivefs.InodeInfo.
func (i *Inode) GetIno() uint64 { return i.Ino }

// GetNlink implements archivefs.InodeInfo.
func (i *Inode) GetNlink() uint64 { return uint64(i.Nlink) }

// GetUID implements archivefs.OwnerInfo.
func (i *Inode) GetUID() int { return int(i.UID) }

// GetGID implements archivefs.OwnerInfo.
func (i *Inode) GetGID() int { return int(i.GID) }

// GetDevMajor implements archivefs.DevInfo.
func (i *Inode) GetDevMajor() uint32 { return i.Major }

// GetDevMinor implements archivefs.DevInfo.
func (i *Inode) GetDevMinor() uint32 { return i.Minor }

// GetXattrs implements archivefs.XattrInfo.
func (i *Inode) GetXattrs() (map[string]string, error) { return i.Xattrs, nil }

// Merge takes the layers base layer first, reads each one time from the top
// layer down, and returns the merged tree. It writes to the spool only the
// data of the files that stay visible.
func Merge(ctx context.Context, layers []Layer, opts ...Option) (*FS, error) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	m, err := newMerger(layers, o)
	if err != nil {
		return nil, err
	}
	if err := m.run(ctx); err != nil {
		m.close()
		return nil, err
	}
	return &FS{root: m.root, spool: m.spoolF, own: m.ownSpool, left: m.spoolLeft}, nil
}
