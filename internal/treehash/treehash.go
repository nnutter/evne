// Package treehash computes Git tree SHA-1 hashes for directories on disk.
package treehash

import (
	"bytes"
	"cmp"
	"crypto/sha1" //nolint:gosec // Git tree object hashes use SHA-1 by specification.
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
)

type treeEntry struct {
	name  string
	mode  string
	isDir bool
	hash  [sha1.Size]byte
}

// HashDir computes the hexadecimal Git tree SHA-1 hash of dir, matching the
// tree SHA Git produces for the same directory contents.
func HashDir(dir string) (string, error) {
	sum, _, err := hashDir(dir)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(sum[:]), nil
}

func hashDir(dir string) ([sha1.Size]byte, bool, error) {
	dirEntries, err := os.ReadDir(dir)
	if err != nil {
		return [sha1.Size]byte{}, false, fmt.Errorf("read directory %q: %w", dir, err)
	}

	entries := make([]treeEntry, 0, len(dirEntries))
	for _, de := range dirEntries {
		entry, ok, err := buildEntry(dir, de)
		if err != nil {
			return [sha1.Size]byte{}, false, err
		}
		if ok {
			entries = append(entries, entry)
		}
	}

	if len(entries) == 0 {
		return [sha1.Size]byte{}, false, nil
	}

	slices.SortFunc(entries, compareEntries)
	return encodeTree(entries), true, nil
}

func buildEntry(parent string, de os.DirEntry) (treeEntry, bool, error) {
	name := de.Name()
	if name == ".git" {
		return treeEntry{}, false, nil
	}
	fullPath := filepath.Join(parent, name)
	info, err := os.Lstat(fullPath)
	if err != nil {
		return treeEntry{}, false, fmt.Errorf("stat %q: %w", fullPath, err)
	}

	switch {
	case info.IsDir():
		return buildDirEntry(name, fullPath)
	case isSymlink(info.Mode()):
		return buildSymlinkEntry(name, fullPath)
	case info.Mode().IsRegular():
		return buildFileEntry(name, fullPath, info)
	default:
		return treeEntry{}, false, nil
	}
}

func buildDirEntry(name, fullPath string) (treeEntry, bool, error) {
	sum, nonEmpty, err := hashDir(fullPath)
	if err != nil {
		return treeEntry{}, false, err
	}
	if !nonEmpty {
		return treeEntry{}, false, nil
	}
	return treeEntry{name: name, mode: "40000", isDir: true, hash: sum}, true, nil
}

func buildSymlinkEntry(name, fullPath string) (treeEntry, bool, error) {
	sum, err := hashSymlink(fullPath)
	if err != nil {
		return treeEntry{}, false, err
	}
	return treeEntry{name: name, mode: "120000", hash: sum}, true, nil
}

func buildFileEntry(name, fullPath string, info os.FileInfo) (treeEntry, bool, error) {
	sum, err := hashFile(fullPath, info.Size())
	if err != nil {
		return treeEntry{}, false, err
	}
	mode := "100644"
	if isExecutable(info.Mode()) {
		mode = "100755"
	}
	return treeEntry{name: name, mode: mode, hash: sum}, true, nil
}

func isSymlink(m os.FileMode) bool {
	return m&os.ModeSymlink != 0
}

func isExecutable(m os.FileMode) bool {
	return m&0o111 != 0
}

func hashSymlink(path string) ([sha1.Size]byte, error) {
	target, err := os.Readlink(path)
	if err != nil {
		return [sha1.Size]byte{}, fmt.Errorf("read symlink %q: %w", path, err)
	}
	return hashBlobBytes([]byte(target)), nil
}

func hashFile(path string, size int64) ([sha1.Size]byte, error) {
	f, err := os.Open(path) //nolint:gosec // Path comes from walking the target skill directory.
	if err != nil {
		return [sha1.Size]byte{}, fmt.Errorf("open %q: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	h := sha1.New() //nolint:gosec // Git blob hashes use SHA-1 by specification.
	header := "blob " + strconv.FormatInt(size, 10) + "\x00"
	_, _ = io.WriteString(h, header)
	if _, err := io.Copy(h, f); err != nil {
		return [sha1.Size]byte{}, fmt.Errorf("hash %q: %w", path, err)
	}
	var sum [sha1.Size]byte
	h.Sum(sum[:0])
	return sum, nil
}

func hashBlobBytes(content []byte) [sha1.Size]byte {
	h := sha1.New() //nolint:gosec // Git blob hashes use SHA-1 by specification.
	header := "blob " + strconv.Itoa(len(content)) + "\x00"
	_, _ = io.WriteString(h, header)
	_, _ = h.Write(content)
	var sum [sha1.Size]byte
	h.Sum(sum[:0])
	return sum
}

func compareEntries(a, b treeEntry) int {
	return cmp.Compare(sortKey(a), sortKey(b))
}

// sortKey appends '/' to directory names to match Git's base_name_compare ordering.
func sortKey(e treeEntry) string {
	if e.isDir {
		return e.name + "/"
	}
	return e.name
}

func encodeTree(entries []treeEntry) [sha1.Size]byte {
	var body bytes.Buffer
	for _, e := range entries {
		body.WriteString(e.mode)
		body.WriteByte(' ')
		body.WriteString(e.name)
		body.WriteByte(0)
		body.Write(e.hash[:])
	}

	h := sha1.New() //nolint:gosec // Git tree hashes use SHA-1 by specification.
	header := "tree " + strconv.Itoa(body.Len()) + "\x00"
	_, _ = io.WriteString(h, header)
	_, _ = h.Write(body.Bytes())
	var sum [sha1.Size]byte
	h.Sum(sum[:0])
	return sum
}
