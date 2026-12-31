package index

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

var errHeld = errors.New("another program has the lock")

// Lock keeps other runs away from the index until the call of release. A run needs
// it before it reads a source and until it has written its record. Without it, a
// slow run could put back a document that a later run has hidden.
//
// It does not wait: it returns an error when another run has the lock, and also
// when the file system has no locks. The directory of the index must exist.
//
// The system lock counts and not the file, so it ends with the process, also after a
// kill. The file stays: after a removal, one run could lock the removed file and
// another run a new one. Nothing is ever written to it, so other users may read it:
// some file systems give each file such a mode.
func Lock(index string) (release func(), err error) {
	path := index + ".lock"
	file, err := openChecked(path)
	if errors.Is(err, fs.ErrExist) {
		file, err = openChecked(path) // Another run made it at this moment.
	}
	if err != nil {
		return nil, fmt.Errorf("open the lock, which index must be able to write: %w", err)
	}
	if err := lockFile(file); err != nil {
		file.Close() // Nothing was written.
		if errors.Is(err, errHeld) {
			return nil, fmt.Errorf("another run of index works on %s, so this run changed nothing. Try again when the other run has ended", index)
		}
		return nil, fmt.Errorf("lock %s, which needs a file system with locks: %w", path, err)
	}
	return func() {
		// Close alone is not enough: a child process has a copy of the open file for
		// a moment before it starts its program, and Windows can unlock later.
		unlockFile(file)
		file.Close()
	}, nil
}

// MakeDirectory makes the directory of the index when it is missing.
func MakeDirectory(index string) error {
	if err := os.MkdirAll(filepath.Dir(index), 0o700); err != nil {
		return fmt.Errorf("create the index directory: %w", err)
	}
	return nil
}
