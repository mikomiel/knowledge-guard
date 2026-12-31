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

	"github.com/mikomiel/knowledge-guard/internal/doc"
	"github.com/mikomiel/knowledge-guard/internal/policy"
	"github.com/mikomiel/knowledge-guard/internal/source"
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
}

// Report is for local operator output only.
type Report struct {
	Sources             []SourceReport // in the order of the configuration
	Documents, Sections int
	Hidden              map[policy.Reason]int
	Skipped             []Skipped
	Blocked             []Change // The new index is in use, but incomplete.
	// Modified is the modification time of the new index file. The record of the
	// build uses it to know its index again.
	Modified time.Time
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
// as its time, so start must be before the choice of the first commit.
func Build(ctx context.Context, path, fingerprint string, start time.Time, rules policy.Rules, sources []Source) (Report, error) {
	dir, base := filepath.Split(path)
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Report{}, fmt.Errorf("create the index directory: %w", err)
	}
	if err := checkOld(path); err != nil {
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
	// Many systems give all files that are written within some milliseconds the same
	// time. This one is exact, so builds at the same time get different ones.
	if err := os.Chtimes(temporary, time.Time{}, time.Now()); err != nil {
		return Report{}, fmt.Errorf("set the time of the new index: %w", err)
	}
	if err := syncFile(temporary); err != nil {
		return Report{}, fmt.Errorf("sync the new index: %w", err)
	}
	// Another build can replace the file at path at any time, so look before.
	info, err := os.Stat(temporary)
	if err != nil {
		return Report{}, fmt.Errorf("read the time of the new index: %w", err)
	}
	report.Modified = info.ModTime().UTC()
	if err := replace(ctx, temporary, path); err != nil {
		return Report{}, fmt.Errorf("replace the index: %w", err)
	}
	return report, nil
}

// checkOld refuses to replace a file that is not an index, also a database of
// another program, for example after a mistake in the configuration.
func checkOld(path string) error {
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open the old index: %w", err)
	}
	defer file.Close() // It was only read.
	const magic = "SQLite format 3\x00"
	const idAt = 68 // https://www.sqlite.org/fileformat2.html
	header := make([]byte, idAt+4)
	n, err := io.ReadFull(file, header)
	if n == 0 && err == io.EOF {
		return nil // Nothing is lost.
	}
	if err != nil || !bytes.HasPrefix(header, []byte(magic)) || binary.BigEndian.Uint32(header[idAt:]) != applicationID {
		return fmt.Errorf("%s is not an index: remove the file or choose another path", path)
	}
	return nil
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

// replace renames the file. Windows refuses that while a search has the old
// file open, so it tries again there for a short time.
func replace(ctx context.Context, from, to string) error {
	deadline := time.Now().Add(replaceTimeout)
	for {
		if err := ctx.Err(); err != nil {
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
