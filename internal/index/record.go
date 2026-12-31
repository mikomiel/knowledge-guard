package index

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/mikomiel/knowledge-guard/internal/config"
	"github.com/mikomiel/knowledge-guard/internal/policy"
)

const (
	recordFormat     = "knowledge-guard build record"
	maxRecordSkipped = 100
	// A reason can hold a long id from a document. With these limits, a record is
	// always smaller than maxRecord, also when JSON escapes each byte.
	maxRecordText = 4096
	maxRecord     = 8 << 20
)

// Record is what the index file does not say about the last build. It names
// hidden and skipped documents, so it is for the operator only: no answer to a
// client may use it.
type Record struct {
	Format string `json:"format"` // It marks the file as a record, so it must be the first.
	// Build is the number of the build that the values belong to. It is random, and
	// the header of the index file has it as user_version.
	Build uint32 `json:"build,omitzero"`
	// Hidden, Skipped and SkippedCount belong to the index in use. Hidden is nil
	// when they are not known.
	Hidden       map[policy.Reason]int `json:"hidden,omitzero"`
	Skipped      []Skipped             `json:"skipped"` // the first ones
	SkippedCount int                   `json:"skipped_count"`
	// Digests are those of the report. They tell doctor if a source changed.
	Digests map[string]string `json:"digests,omitzero"`
	// Failure is nil when the last build replaced the index.
	Failure *Failure `json:"failure,omitzero"`
}

// Failure is a build that kept the old index.
type Failure struct {
	Time   time.Time `json:"time"`
	Reason string    `json:"reason"`
}

// WriteRecord stores the result of a build next to its index. With a failure, it
// ignores the report and keeps what the record says about the index in use. It
// makes no directory: that could be the missing directory of a source.
//
// A checkout can change the path at any time. So this function writes to the open
// file that it checked, and does not replace a file by its name.
func WriteRecord(index string, report Report, failure *Failure) (err error) {
	file, err := openRecord(index)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	record, err := readRecord(file, index)
	if err != nil {
		return err // Never change the file of somebody else.
	}
	if failure == nil {
		record = Record{Build: report.Build, Hidden: report.Hidden, SkippedCount: len(report.Skipped), Digests: report.Digests}
		for _, s := range report.Skipped[:min(len(report.Skipped), maxRecordSkipped)] {
			record.Skipped = append(record.Skipped, Skipped{s.Source, shorten(s.Path), shorten(s.Reason)})
		}
	} else {
		record.Failure = &Failure{failure.Time, shorten(failure.Reason)}
	}
	record.Format = recordFormat
	// The name of a file can have bytes that are not UTF-8.
	data, err := json.Marshal(record, jsontext.AllowInvalidUTF8(true))
	if err != nil {
		return err
	}
	// In this order, the file always starts with the mark of a record, also when the
	// program is killed here.
	if _, err := file.WriteAt(data, 0); err != nil {
		return err
	}
	return errors.Join(file.Truncate(int64(len(data))), file.Sync())
}

// openRecord opens the record to change it, and makes an empty one when it is missing.
//
// It opens the directory first and then checks the path. So one change of the path
// at any time cannot lead it to another directory.
func openRecord(index string) (*os.File, error) {
	dir, name := filepath.Split(recordPath(index))
	root, err := os.OpenRoot(filepath.Clean(dir))
	if err != nil {
		return nil, err
	}
	defer root.Close() // The open file does not need it.
	real, err := config.RealPath(root.Name())
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err != nil {
		return nil, err
	}
	if info, err := os.Lstat(real); err != nil || !os.SameFile(info, opened) {
		return nil, fmt.Errorf("%s changed at the same time", real)
	}
	flag := os.O_RDWR
	if _, err := root.Lstat(name); errors.Is(err, fs.ErrNotExist) {
		flag |= os.O_CREATE | os.O_EXCL // It does not follow a link.
	}
	file, err := root.OpenFile(name, flag, 0o600)
	if err != nil {
		return nil, err
	}
	opened, err = file.Stat()
	if info, e := root.Lstat(name); err != nil || e != nil || !info.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, errors.Join(fmt.Errorf("%s is not a regular file", recordPath(index)), file.Close())
	}
	// A checkout makes such a file. Another mode would not close it for a user who has it open.
	// On Windows, the mode says nothing. The directory protects the record there, as the index.
	if runtime.GOOS != "windows" && opened.Mode().Perm()&0o077 != 0 {
		return nil, errors.Join(fmt.Errorf("other users have access to %s: look at it, then remove it", recordPath(index)), file.Close())
	}
	return file, nil
}

// ReadRecord returns the record next to the index, without the parts that belong
// to another index. The error wraps fs.ErrNotExist when there is no record.
//
// Runs at the same time take no lock. The last record can then belong to a build
// whose index was replaced, or to a failed run that did not see the values of the
// new index. The values are not known then until the next good build, but the
// record never gives the values of another index.
func ReadRecord(index string) (Record, error) {
	path, err := config.IndexFile(recordPath(index)) // the same rules as for the index
	if err != nil {
		return Record{}, err
	}
	file, err := os.Open(path)
	if err != nil {
		return Record{}, err
	}
	defer file.Close() // It was only read.
	return readRecord(file, index)
}

func readRecord(file *os.File, index string) (Record, error) {
	written, err := file.Stat()
	if err != nil {
		return Record{}, err
	}
	data, err := io.ReadAll(io.LimitReader(file, maxRecord+1))
	if err != nil {
		return Record{}, err
	}
	if len(data) > maxRecord || len(data) > 0 && !bytes.HasPrefix(data, []byte(`{"format":"`+recordFormat+`"`)) {
		return Record{}, fmt.Errorf("%s is not a record of a build: look at it, then move it or choose another path for the index", recordPath(index))
	}
	var record Record
	if err := json.Unmarshal(data, &record); err != nil {
		return Record{Format: recordFormat}, nil // A run writes it now, or was killed.
	}
	if build, err := readBuild(index); err == nil && build == record.Build && build != 0 {
		return record, nil
	}
	built, err := os.Stat(index)
	if err == nil && built.ModTime().After(written.ModTime()) { // The build could not write its record.
		return Record{Format: recordFormat}, nil
	}
	return Record{Format: recordFormat, Failure: record.Failure}, nil
}

func recordPath(index string) string { return index + ".build.json" }

func shorten(text string) string { return text[:min(len(text), maxRecordText)] }
