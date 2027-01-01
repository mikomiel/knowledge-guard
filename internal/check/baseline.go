package check

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/mikomiel/lorecite/internal/doc"
	"github.com/mikomiel/lorecite/internal/index"
)

const (
	baselineVersion = 1
	maxBaseline     = 16 << 20
	// The largest document has 4 MiB, so it cannot have so many findings. Without this
	// limit, the sum of the counts in a hostile file could overflow.
	maxCount = 16 << 20
)

// Entry stands for equal findings of one document. It has no line and no message, so
// a moved line or a better message does not make a finding new.
type Entry struct {
	Rule    string `json:"rule"`
	Source  string `json:"source"`
	Path    string `json:"path"`
	Subject string `json:"subject"`
	// Digest is set when Path or Subject is not the text of the document, so that two
	// texts that are shown in the same way stay two findings.
	Digest string `json:"digest,omitempty"`
	Count  int    `json:"count"`
}

// entry returns the entry without a count.
func (f Finding) entry() Entry {
	return Entry{Rule: f.Rule, Source: f.Source, Path: f.Path, Subject: f.Subject, Digest: f.digest}
}

// digest stands for the path and the link as written, which the file must not show.
func digest(path, target string) string {
	sum := sha256.Sum256([]byte(path + "\x00" + target))
	return hex.EncodeToString(sum[:16])
}

// Baseline has the numbers of the known findings. The Count of each key is 0.
type Baseline map[Entry]int

// Comparison is the part of a Report that needs a baseline.
type Comparison struct {
	Known int `json:"known"` // findings that are not in Findings
	// Fixed has the entries that the report does not use up, with short subjects, and
	// NotFound is the number of findings in those without a visible document. They are
	// not named, because the document can be hidden now. Both are empty without a
	// verdict, because nobody can know then what is fixed.
	Fixed    []Entry `json:"fixed"`
	NotFound int     `json:"not_found"`
}

type baselineFile struct {
	Version  int     `json:"lorecite_baseline"`
	Findings []Entry `json:"findings"`
}

var errNoBaseline = errors.New("it is not a baseline of LoreCite")

// ReadBaseline reads a file of WriteBaseline.
func ReadBaseline(file string) (Baseline, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, baselineError(file, err)
	}
	defer f.Close() // It was only read.
	data, err := io.ReadAll(io.LimitReader(f, maxBaseline+1))
	if err != nil {
		return nil, baselineError(file, err)
	}
	b, err := parseBaseline(data)
	if err != nil {
		return nil, baselineError(file, err)
	}
	return b, nil
}

func parseBaseline(data []byte) (Baseline, error) {
	// Another version can have other keys, so the version comes first.
	var version struct {
		Number *int `json:"lorecite_baseline"`
	}
	if len(data) > maxBaseline || json.Unmarshal(data, &version) != nil || version.Number == nil {
		return nil, errNoBaseline
	}
	if *version.Number != baselineVersion {
		return nil, errors.New("its version is not supported")
	}
	var file baselineFile
	if json.Unmarshal(data, &file, json.RejectUnknownMembers(true)) != nil || file.Findings == nil {
		return nil, errNoBaseline
	}
	b := make(Baseline, len(file.Findings))
	for _, e := range file.Findings {
		count := e.Count
		e.Count = 0
		switch {
		case e.Rule == "" || e.Source == "" || e.Path == "": // A subject can be empty.
			return nil, errNoBaseline
		case count > maxCount:
			return nil, errNoBaseline
		case count < 1:
			return nil, errors.New("a count is below 1")
		case b[e] > 0:
			return nil, errors.New("it has the same finding twice")
		}
		b[e] = count
	}
	return b, nil
}

// Apply returns the report with only the new findings. Of equal findings, the first
// ones are known, up to the number in the baseline.
func (b Baseline) Apply(r Report) Report {
	left := maps.Clone(b)
	findings := r.Findings
	r.Findings, r.Comparison = nil, &Comparison{}
	for _, f := range findings {
		if e := f.entry(); left[e] > 0 {
			left[e]--
			r.Known++
		} else {
			r.Findings = append(r.Findings, f)
		}
	}
	if r.Unverified() == "" {
		for _, e := range left.entries() {
			if !r.Visible[[2]string{e.Source, e.Path}] {
				r.NotFound += e.Count
				continue
			}
			e.Subject, e.Digest = doc.Shorten(e.Subject), ""
			r.Fixed = append(r.Fixed, e)
		}
	}
	return r
}

// entries returns what is above 0, sorted.
func (b Baseline) entries() []Entry {
	var list []Entry
	for e, count := range b {
		if count > 0 {
			e.Count = count
			list = append(list, e)
		}
	}
	slices.SortFunc(list, func(x, y Entry) int {
		return cmp.Or(cmp.Compare(x.Source, y.Source), cmp.Compare(x.Path, y.Path),
			cmp.Compare(x.Rule, y.Rule), cmp.Compare(x.Subject, y.Subject), cmp.Compare(x.Digest, y.Digest))
	})
	return list
}

// WriteBaseline makes all findings of the report known. It replaces only a baseline, and
// after an error the old one is unchanged.
func WriteBaseline(ctx context.Context, file string, r Report) error {
	if reason := r.Unverified(); reason != "" {
		return errors.New(reason)
	}
	b := Baseline{}
	for _, f := range r.Findings {
		b[f.entry()]++
	}
	temporary, err := os.CreateTemp(filepath.Dir(file), filepath.Base(file)+".*.tmp")
	if err != nil {
		return baselineError(file, err)
	}
	defer os.Remove(temporary.Name()) // After the rename there is nothing to remove.
	err = json.MarshalWrite(&limitedWriter{temporary, maxBaseline - 1}, baselineFile{baselineVersion, b.entries()}, jsontext.WithIndent("  "))
	if errors.Is(err, errLargeBaseline) {
		err = errLargeBaseline // without the words of the encoder
	}
	if err == nil {
		_, err = temporary.WriteString("\n")
	}
	if err == nil {
		err = temporary.Sync()
	}
	if err = errors.Join(err, temporary.Close()); err == nil {
		err = index.Replace(ctx, temporary.Name(), file, checkOldBaseline)
	}
	if err != nil {
		return baselineError(file, err)
	}
	return nil
}

func checkOldBaseline(file string) error {
	info, err := os.Lstat(file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	case !info.Mode().IsRegular():
		return errors.New("it exists and is not a regular file")
	}
	_, err = ReadBaseline(file)
	if errors.Is(err, errNoBaseline) {
		return errors.New("it exists and is not a baseline")
	}
	return errors.Unwrap(err) // WriteBaseline names the file.
}

// baselineError names the file as the user wrote it. The errors of the system have the
// name of the temporary file or an absolute path.
func baselineError(file string, err error) error {
	if system, ok := errors.AsType[syscall.Errno](err); ok {
		err = system
	}
	return fmt.Errorf("the baseline %s: %w", file, err)
}

var errLargeBaseline = fmt.Errorf("it would be larger than %d MiB, so it was not written", maxBaseline>>20)

// limitedWriter fails for a file that ReadBaseline would refuse. Each finding repeats
// its path, so a small document can make a file of many GB.
type limitedWriter struct {
	io.Writer
	left int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if w.left -= len(p); w.left < 0 {
		return 0, errLargeBaseline
	}
	return w.Writer.Write(p)
}
