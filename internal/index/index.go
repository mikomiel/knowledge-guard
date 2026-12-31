// Package index stores the sections of the visible documents in one SQLite file.
package index

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/mikomiel/lorecite/internal/doc"
	"github.com/mikomiel/lorecite/internal/policy"
	"github.com/mikomiel/lorecite/internal/source"
)

// Source is one source to index. Commit is empty for a source without Git. An
// error of Files ends the build. Build reads Files in a goroutine of its own,
// ahead of the writer. That goroutine has ended when Build returns. A file belongs
// to Build then: Files must not use its Text again. Build can call Files twice or
// more, when it writes the index again.
type Source struct {
	Name, Commit string
	Files        iter.Seq2[source.File, error]
	// Fields are the names in the front matter of the documents.
	Fields doc.Fields
	Limit  Limit
	// Obsidian means that the documents are notes of Obsidian.
	Obsidian bool
}

// Report is for local operator output only.
type Report struct {
	Sources             []SourceReport // in the order of the configuration
	Documents, Sections int
	Hidden              map[policy.Reason]int
	Skipped             []Skipped
	Blocked             []Change // The new index is in use, but incomplete.
	Build               uint32   // The number of this build, see Record.
	// Digests stand for the documents that the build read, by the name of the
	// source. Build does not know them: its caller makes the files.
	Digests map[string]string
}

// SourceReport counts the documents of a source that are in the index.
type SourceReport struct {
	Name, Commit string
	Documents    int
}

// Skipped is a document that could not be read, so the index is incomplete.
type Skipped struct {
	Source string `json:"source"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

const (
	// A build that was killed leaves its temporary file. A running build
	// changes its own file all the time, so an old one has no owner.
	abandonedAfter = 24 * time.Hour
	replaceTimeout = 5 * time.Second
)

// Build writes a new index file and then replaces the file at path with it.
// After an error the old file is unchanged. The fingerprint stands for the
// configuration: a search with another one refuses the index. The index keeps start
// as its time, so start must be before the choice of the first commit. Build takes no
// lock: its caller needs Lock when another build can run at the same time.
func Build(ctx context.Context, path, fingerprint string, start time.Time, rules policy.Rules, sources []Source) (Report, error) {
	if err := MakeDirectory(path); err != nil {
		return Report{}, err
	}
	dir, base := filepath.Dir(path), filepath.Base(path)
	if err := CheckOld(path); err != nil {
		return Report{}, err
	}
	if err := removeAbandoned(dir, base); err != nil {
		return Report{}, fmt.Errorf("remove an old temporary file: %w", err)
	}
	// CreateTemp makes a file that only its owner can read.
	file, err := os.CreateTemp(dir, base+".*.tmp")
	if err != nil {
		return Report{}, fmt.Errorf("create the new index: %w", err)
	}
	temporary := file.Name()
	defer os.Remove(temporary) // After the rename there is nothing to remove.
	if err := file.Close(); err != nil {
		return Report{}, fmt.Errorf("create the new index: %w", err)
	}

	report, err := writeGuarded(ctx, temporary, fingerprint, start, rules, sources, readOld(ctx, path))
	if err != nil {
		return Report{}, fmt.Errorf("build the index: %w", err)
	}
	if err := syncFile(temporary); err != nil {
		return Report{}, fmt.Errorf("sync the new index: %w", err)
	}
	if err := Replace(ctx, temporary, path, CheckOld); err != nil {
		return Report{}, fmt.Errorf("replace the index: %w", err)
	}
	return report, nil
}

// CheckOld refuses to replace a file that is not an index, also a database of
// another program, for example after a mistake in the configuration. It also refuses
// a file that this user cannot read. Build uses it, so its error means that a new
// build does not help.
func CheckOld(path string) error {
	_, err := readBuild(path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errEmpty) {
		return nil // Nothing is lost.
	}
	return err
}

var errEmpty = errors.New("the file is empty")

// readBuild returns the number of the build that made the index file.
func readBuild(path string) (uint32, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err // It names the file.
	}
	defer file.Close() // It was only read.
	const magic = "SQLite format 3\x00"
	// The places of user_version and application_id: https://www.sqlite.org/fileformat2.html
	const buildAt, idAt = 60, 68
	header := make([]byte, idAt+4)
	n, err := io.ReadFull(file, header)
	if n == 0 && err == io.EOF {
		return 0, fmt.Errorf("%s: %w", path, errEmpty)
	}
	if err != nil && err != io.ErrUnexpectedEOF {
		return 0, err // It says nothing about the content, so nobody should remove the file.
	}
	if err != nil || !bytes.HasPrefix(header, []byte(magic)) || binary.BigEndian.Uint32(header[idAt:]) != applicationID {
		return 0, fmt.Errorf("%s is not an index: choose another path, or remove the file when nothing needs it", path)
	}
	return binary.BigEndian.Uint32(header[buildAt:]), nil
}

func removeAbandoned(dir, base string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		number, isTemporary := strings.CutPrefix(entry.Name(), base+".")
		if isTemporary {
			number, isTemporary = strings.CutSuffix(number, ".tmp")
		}
		// CreateTemp puts only digits there. Other files belong to someone else.
		if !isTemporary || number == "" || strings.Trim(number, "0123456789") != "" {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || time.Since(info.ModTime()) < abandonedAfter {
			continue // An error means that another build removed or renamed it.
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func syncFile(path string) error {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close() // The error of Sync is the one that matters.
		return err
	}
	return file.Close()
}

// Replace renames the file. Windows refuses that while another program, such as a
// search, has the old file open, so it tries again there for a short time.
//
// The check refuses an old file that must stay. A build can take minutes, and a checkout
// can put another file there. So each rename has its own check. A file that comes between
// the check and the rename is still lost: no rename can check the file that it replaces.
func Replace(ctx context.Context, from, to string, check func(path string) error) error {
	deadline := time.Now().Add(replaceTimeout)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := check(to); err != nil {
			return err
		}
		err := os.Rename(from, to)
		if err == nil || runtime.GOOS != "windows" || time.Now().After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
		case <-time.After(20 * time.Millisecond):
		}
	}
}
