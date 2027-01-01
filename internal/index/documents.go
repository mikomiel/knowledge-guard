package index

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"slices"

	"github.com/mikomiel/lorecite/internal/doc"
	"github.com/mikomiel/lorecite/internal/policy"
	"github.com/mikomiel/lorecite/internal/source"
)

// Document is a document that the policy shows.
type Document struct {
	Source, Path, ID string
	File             doc.File
	Meta             policy.Metadata
	Flagged          bool
}

// Documents yields the visible documents of the sources, one after another. These
// are the documents that Build stores when no source is over its Limit, which
// Documents ignores. It calls unreadable for each document that Build would skip.
// It tells nothing about hidden documents. After an error it stops.
func Documents(ctx context.Context, rules policy.Rules, sources []Source, unreadable func(Skipped)) iter.Seq2[Document, error] {
	return func(yield func(Document, error) bool) {
		admitter := newAdmitter(rules, sources, func(policy.Reason) {})
		for _, s := range sources {
			for file, err := range s.Files {
				if err == nil {
					err = ctx.Err()
				}
				var p parsed
				var d admitted
				var problem string
				if err == nil {
					p = parse(s, file)
					d, problem, err = admitter.admit(ctx, s.Name, s.Commit, p)
				}
				if err != nil {
					// Without the path: the document can be a hidden one.
					yield(Document{}, fmt.Errorf("source %s: %w", s.Name, err))
					return
				}
				if problem != "" {
					unreadable(Skipped{s.Name, p.path, problem})
				}
				if d.id == "" {
					continue
				}
				admitter.owners[d.id] = d.citation
				if !yield(Document{s.Name, p.path, d.id, p.file, d.meta, d.flagged}, nil) {
					return
				}
			}
		}
	}
}

// parsed is a file before the policy check, so it can hold a hidden document.
type parsed struct {
	path string
	file doc.File
	// err says why the file cannot be read. When file still has a Document, its
	// metadata decides whether anybody may know of err.
	err error
}

func parse(s Source, file source.File) parsed {
	p := parsed{path: file.Path}
	if file.Problem != "" {
		p.err = errors.New(file.Problem)
	} else {
		p.file, p.err = s.Fields.ParseFile(file.Path, file.Text, s.Obsidian)
	}
	if p.err == nil {
		p.err = checkHeads(p.file.Document, len(file.Text))
	}
	return p
}

// Each section repeats the headings above it, so small files with long headings
// could fill the disk. The heads of a document can have smallHeads and headRatio
// times the size of its file, but not more than maxHeads. With smallHeads, a small
// file can still have 2000 sections below a title of 1000 letters.
const (
	smallHeads = 2 << 20
	headRatio  = 8
	maxHeads   = 16 << 20
)

// checkHeads counts the heads of all sections as JSON, because the index has the
// headings in this form: there, one "<" has 6 bytes.
func checkHeads(d *doc.Document, fileSize int) error {
	limit := min(smallHeads+headRatio*fileSize, maxHeads)
	size := 0
	for _, s := range d.Sections {
		head, err := json.Marshal(Head(d.Title, s.Hierarchy))
		if err != nil {
			return err
		}
		if size += len(head); size > limit {
			return fmt.Errorf("the index repeats the title and the headings above it for each section, and here they have more than %d bytes together, the limit for a file of this size", limit)
		}
	}
	return nil
}

// admitter decides which documents a reader may see. It is the only owner of this
// decision for Build and Documents.
type admitter struct {
	rules   policy.Rules
	sources []string // names
	// owners holds the citation of the document for each id. The caller adds the
	// documents that it takes.
	owners map[string]string
	hidden func(policy.Reason)
}

// admitted is a visible document. Its id is never empty.
type admitted struct {
	id, citation string
	meta         policy.Metadata
	flagged      bool
}

func newAdmitter(rules policy.Rules, sources []Source, hidden func(policy.Reason)) admitter {
	a := admitter{rules: rules, owners: map[string]string{}, hidden: hidden}
	for _, s := range sources {
		a.sources = append(a.sources, s.Name)
	}
	return a
}

// admit returns an empty admitted for a document that is hidden or has a problem.
// The problem says why the document cannot be read; an error ends the run.
func (a admitter) admit(ctx context.Context, source, commit string, p parsed) (_ admitted, problem string, err error) {
	d := p.file.Document
	if d == nil {
		return admitted{}, p.err.Error(), nil
	}
	rules := a.rules[source]
	meta := policy.Metadata{Audience: d.Audience, Status: d.Status, Sensitivity: d.Sensitivity, SourceClass: d.SourceClass}
	// A document that the policy hides is no problem of the index.
	if p.err != nil && rules.Visible(meta) {
		return admitted{}, p.err.Error(), nil
	}
	admission, scanErr := rules.Admit(ctx, meta, policy.Document{Source: source, Path: p.path, Text: string(p.file.Text)})
	if err := ctx.Err(); err != nil {
		return admitted{}, "", err // A canceled scan is not a problem of the document.
	}
	if scanErr != nil {
		return admitted{}, scanErr.Error(), nil
	}
	if !admission.Allowed {
		a.hidden(admission.Reason)
		return admitted{}, "", nil
	}

	cited := Citation(source, commit, p.path, "")
	// The sanitizer can change a path, and then the citation names another file.
	released, err := rules.Release(meta, admission.Flagged, cited)
	if err != nil {
		return admitted{}, "", err
	}
	if !ValidCitation(cited) || released.Text() != cited {
		return admitted{}, "the path cannot be cited", nil
	}
	id := cmp.Or(d.ID, source+"/"+p.path)
	// A reader takes both an id and a citation, so an id must not name another document.
	if name, _, _, ok := ParseCitation(id); ok && slices.Contains(a.sources, name) {
		return admitted{}, "the id has the form of a citation of the source " + name, nil
	}
	// An answer must name the id that the document has, and not a changed one.
	if released, err = rules.Release(meta, admission.Flagged, id); err != nil {
		return admitted{}, "", err
	}
	if released.Text() != id {
		return admitted{}, "the id has an active HTML tag", nil
	}
	if owner, exists := a.owners[id]; exists {
		return admitted{}, fmt.Sprintf("the document %s has the same id %q", owner, id), nil
	}
	return admitted{id, cited, meta, admission.Flagged}, "", nil
}
