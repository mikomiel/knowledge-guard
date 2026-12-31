package index

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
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
	Format string `json:"format"` // It marks the file as a record.
	// Build is the number of the build that the values belong to. It is random, and
	// the header of the index file has it as user_version.
	Build uint32 `json:"build,omitzero"`
	// Hidden, Skipped and SkippedCount belong to the index in use. Hidden is nil
	// when they are not known.
	Hidden       map[policy.Reason]int `json:"hidden,omitzero"`
	Skipped      []Skipped             `json:"skipped"` // the first ones
	SkippedCount int                   `json:"skipped_count"`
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
// As with the index file, the check of the old file and the rename are two steps.
// So the directory must not belong to somebody who is not trusted.
func WriteRecord(index string, report Report, failure *Failure) error {
	record, err := ReadRecord(index)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err // Never replace the file of somebody else.
	}
	if failure == nil {
		record = Record{Build: report.Build, Hidden: report.Hidden, SkippedCount: len(report.Skipped)}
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
	// CreateTemp makes a file that only its owner can read. removeAbandoned knows the name.
	file, err := os.CreateTemp(filepath.Dir(index), filepath.Base(index)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name()) // After the rename there is nothing to remove.
	_, err = file.Write(data)
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), recordPath(index))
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
	written, err := file.Stat()
	if err != nil {
		return Record{}, err
	}
	data, err := io.ReadAll(io.LimitReader(file, maxRecord+1))
	if err != nil {
		return Record{}, err
	}
	var record Record
	if err := json.Unmarshal(data, &record); err != nil || record.Format != recordFormat || len(data) > maxRecord {
		return Record{}, fmt.Errorf("%s is not a record of a build: look at it, then move it or choose another path for the index", path)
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
