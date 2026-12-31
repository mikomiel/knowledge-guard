package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// RealPath returns the path of a directory without links. It refuses a link that lies in a Git
// checkout: a commit could put it there and lead the program to other files.
// The user made the other links, for example one from the home directory.
func RealPath(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	const root = string(filepath.Separator)
	split := func(path string) []string {
		return strings.FieldsFunc(path, func(r rune) bool { return r < utf8.RuneSelf && os.IsPathSeparator(uint8(r)) })
	}
	volume := filepath.VolumeName(path)
	real, parts := volume+root, split(path[len(volume):])
	for links := 0; len(parts) > 0; {
		part := parts[0]
		parts = parts[1:]
		if part == "." || part == ".." { // Only the target of a link has these.
			real = filepath.Join(real, part)
			continue
		}
		next := filepath.Join(real, part)
		info, err := os.Lstat(next)
		if err != nil {
			return "", err
		}
		if info.IsDir() {
			real = next
			continue
		}
		// This can also be a Windows junction, which has no mode of its own.
		target, err := os.Readlink(next)
		if err != nil {
			return "", fmt.Errorf("%s is not a directory", next)
		}
		if inCheckout(real) {
			return "", fmt.Errorf("%s is a link in a Git checkout: write the path of the directory that you mean", next)
		}
		if links++; links > 100 {
			return "", fmt.Errorf("%s: too many links", next)
		}
		volume := filepath.VolumeName(target)
		if filepath.IsAbs(target) {
			real = volume + root
		}
		parts = slices.Concat(split(target[len(volume):]), parts)
	}
	return real, nil
}

func inCheckout(dir string) bool {
	for {
		// Any error but a missing file could hide a checkout.
		if _, err := os.Lstat(filepath.Join(dir, ".git")); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// realIndex is RealPath for the directory of the index. A build makes the part
// of it that is missing.
func realIndex(path string) (string, error) {
	dir := filepath.Dir(path)
	real, err := RealPath(dir)
	if errors.Is(err, fs.ErrNotExist) && dir != path {
		real, err = realIndex(dir)
	}
	if err != nil {
		return "", err
	}
	return filepath.Join(real, filepath.Base(path)), nil
}

// IndexFile returns the path of an existing index without links, with the same
// rules as Load. A server runs for a long time, and a checkout can put a link
// into the path after the start, so each search needs this check.
func IndexFile(path string) (string, error) {
	path, err := realIndex(path)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", path)
	}
	return path, nil
}

// indexesItself needs an index path without links. It compares directories and
// not names, because a name can have more than one spelling.
func indexesItself(source, index string) bool {
	root, err := os.Stat(source)
	if err != nil {
		return false // Without its directory, a source has no documents.
	}
	for dir := filepath.Dir(index); ; dir = filepath.Dir(dir) {
		if info, err := os.Stat(dir); err == nil && os.SameFile(info, root) {
			path, err := filepath.Rel(dir, index)
			return err == nil && IsDocument(filepath.ToSlash(path))
		}
		if dir == filepath.Dir(dir) {
			return false
		}
	}
}
