package catalog

import (
	"io/fs"
	"testing/fstest"
)

// Overlay is files with drafts laid over them, as an fs.FS for LoadDir: a draft replaces the
// file at its path, or adds one. Neither map is modified, nor are the bytes copied, so the
// result must only be read. testing/fstest's MapFS is a plain in-memory fs.FS: it imports no
// testing machinery.
func Overlay(files, drafts map[string][]byte) fs.FS {
	m := make(fstest.MapFS, len(files)+len(drafts))
	for p, b := range files {
		m[p] = &fstest.MapFile{Data: b, Mode: 0o444}
	}
	for p, b := range drafts {
		m[p] = &fstest.MapFile{Data: b, Mode: 0o444}
	}
	return m
}
