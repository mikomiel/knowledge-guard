package index

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mikomiel/knowledge-guard/internal/policy"
	"github.com/mikomiel/knowledge-guard/internal/words"
)

// citation is the pattern of tests/contract/schema/search.schema.json.
var citation = regexp.MustCompile("^([a-z0-9][a-z0-9_-]*)(@[0-9a-f]{40})?:([^/#\\\\\\x00-\\x1f][^#\\\\\\x00-\\x1f]*)" +
	"(?:#([^\\x00-/:-`{-\\x7f]+(?:-[^\\x00-/:-`{-\\x7f]+)*))?$")

// Citation names a section, or the text before the first heading when locator
// is empty.
func Citation(source, commit, path, locator string) string {
	if commit != "" {
		source += "@" + commit
	}
	if locator != "" {
		path += "#" + locator
	}
	return source + ":" + path
}

// ParseCitation is the reverse of Citation without the commit.
func ParseCitation(s string) (source, path, locator string, ok bool) {
	parts := citation.FindStringSubmatch(s)
	if parts == nil || !fs.ValidPath(parts[3]) || parts[3] == "." {
		return "", "", "", false
	}
	return parts[1], parts[3], parts[4], true
}

// ValidCitation reports whether a client can read the citation.
func ValidCitation(s string) bool {
	_, _, _, ok := ParseCitation(s)
	return ok
}

// The default of FTS5 is 1 MiB. A larger buffer means fewer small parts to merge.
const hashSize = "INSERT INTO terms (terms, rank) VALUES ('hashsize', 8388608);"

type writer struct {
	rules  policy.Rules
	report Report
	// owners holds the citation of the document for each doc_id.
	owners map[string]string
	// known has the paths of the old index when the source may add no others.
	known map[string]bool
	// withheld has the ids of the documents that the source left out for this.
	withheld                             map[string]bool
	sources                              []Source
	document, identifier, section, terms *sql.Stmt
}

func write(ctx context.Context, file, fingerprint string, start time.Time, rules policy.Rules, sources []Source, old map[string]oldSource, withhold map[string]bool) (_ Report, err error) {
	// The file is thrown away after an error, so it needs no journal.
	db, err := open(file, "mode=rw&_pragma=journal_mode(OFF)&_pragma=synchronous(OFF)")
	if err != nil {
		return Report{}, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Report{}, err
	}
	defer tx.Rollback() // It does nothing after the commit.
	// SQLite takes a signed number, and a file without one has 0.
	build := 1 + rand.Uint32N(math.MaxInt32)
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA application_id = %d; PRAGMA user_version = %d;", applicationID, build)+schema+hashSize); err != nil {
		return Report{}, err
	}

	w := &writer{rules: rules, report: Report{Build: build, Hidden: map[policy.Reason]int{}}, owners: map[string]string{}, sources: sources}
	for _, statement := range []struct {
		target **sql.Stmt
		text   string
	}{
		{&w.document, "INSERT INTO documents VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)"},
		{&w.identifier, "INSERT INTO identifiers VALUES (?, ?)"},
		{&w.section, "INSERT INTO sections VALUES (?, ?, ?, ?, ?, ?, ?)"},
		{&w.terms, "INSERT INTO terms (rowid, head_words, head_stems, text_words, text_stems) VALUES (?, ?, ?, ?, ?)"},
	} {
		if *statement.target, err = tx.PrepareContext(ctx, statement.text); err != nil {
			return Report{}, err
		}
	}
	for _, s := range sources {
		w.report.Sources = append(w.report.Sources, SourceReport{Name: s.Name, Commit: s.Commit})
		w.known, w.withheld = nil, map[string]bool{}
		if withhold[s.Name] {
			w.known = old[s.Name].paths
		}
		for p, err := range prepareAll(s) {
			if err == nil {
				err = ctx.Err()
			}
			if err != nil {
				return Report{}, fmt.Errorf("source %s: %w", s.Name, err)
			}
			problem, err := w.add(ctx, s, p)
			if err != nil {
				return Report{}, fmt.Errorf("source %s: %s: %w", s.Name, p.file.Path, err)
			}
			if problem != "" {
				w.report.Skipped = append(w.report.Skipped, Skipped{s.Name, p.file.Path, problem})
			}
		}
		indexed := w.report.Sources[len(w.report.Sources)-1].Documents
		change := Change{Source: s.Name, Before: old[s.Name].accepted, Now: indexed, Indexed: indexed}
		for id := range w.withheld {
			if _, exists := w.owners[id]; !exists { // A later document can have the id.
				change.Now++
			}
		}
		accepted := change.Now
		if len(w.withheld) > 0 || s.Limit.exceeded(change.Before, change.Now) {
			w.report.Blocked = append(w.report.Blocked, change)
			accepted = change.Before // A second run must not accept the change.
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO sources VALUES (?, ?, ?)", s.Name, accepted, change.Now); err != nil {
			return Report{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO meta VALUES (?, ?, ?, ?, ?)",
		layout, words.Version, fingerprint, len(w.report.Skipped)+len(w.report.Blocked) > 0, start.Unix()); err != nil {
		return Report{}, err
	}
	if _, err := tx.ExecContext(ctx, frequentQuery); err != nil {
		return Report{}, fmt.Errorf("count the frequent words: %w", err)
	}
	return w.report, tx.Commit()
}

// add stores one document when the policy allows it. The problem says why the
// document cannot be read; an error ends the build.
func (w *writer) add(ctx context.Context, s Source, p prepared) (problem string, err error) {
	if p.problem != "" {
		return p.problem, nil
	}
	rules := w.rules[s.Name]
	file, d, parseErr := p.file, p.document, p.err
	meta := policy.Metadata{Invalid: parseErr != nil}
	if parseErr == nil {
		meta = policy.Metadata{Audience: d.Audience, Status: d.Status, Sensitivity: d.Sensitivity, SourceClass: d.SourceClass}
	}
	// A document that the policy hides is no problem of the index.
	if p.unclear != nil && rules.Visible(meta) {
		return p.unclear.Error(), nil
	}
	admission, scanErr := rules.Admit(ctx, meta, policy.Document{Source: s.Name, Path: file.Path, Text: string(file.Text)})
	if err := ctx.Err(); err != nil {
		return "", err // A canceled scan is not a problem of the document.
	}
	if err := cmp.Or(parseErr, scanErr); err != nil {
		return err.Error(), nil
	}
	if !admission.Allowed {
		w.report.Hidden[admission.Reason]++
		return "", nil
	}

	cited := Citation(s.Name, s.Commit, file.Path, "")
	// The sanitizer can change a path, and then the citation names another file.
	released, err := rules.Release(meta, admission.Flagged, cited)
	if err != nil {
		return "", err
	}
	if !ValidCitation(cited) || released.Text() != cited {
		return "the path cannot be cited", nil
	}
	docID := cmp.Or(d.ID, s.Name+"/"+file.Path)
	// A reader takes both an id and a citation, so an id must not name another document.
	if name, _, _, ok := ParseCitation(docID); ok && slices.ContainsFunc(w.sources, func(s Source) bool { return s.Name == name }) {
		return "the id has the form of a citation of the source " + name, nil
	}
	// An answer must name the id that the document has, and not a changed one.
	if released, err = rules.Release(meta, admission.Flagged, docID); err != nil {
		return "", err
	}
	if released.Text() != docID {
		return "the id has an active HTML tag", nil
	}
	if owner, exists := w.owners[docID]; exists {
		return fmt.Sprintf("the document %s has the same id %q", owner, docID), nil
	}
	// A withheld document must not take the id from one that is in the index.
	if w.known != nil && !w.known[file.Path] {
		w.withheld[docID] = true
		return "", nil
	}
	w.owners[docID] = cited
	w.report.Documents++
	w.report.Sources[len(w.report.Sources)-1].Documents++
	return "", w.store(ctx, w.report.Documents, docID, s, p, meta, admission.Flagged)
}

func (w *writer) store(ctx context.Context, id int, docID string, s Source, p prepared, meta policy.Metadata, flagged bool) error {
	metadata, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	d := p.document
	if _, err := w.document.ExecContext(ctx, id, docID, d.Title, s.Name, s.Commit, p.file.Path, string(metadata), flagged, p.blank); err != nil {
		return err
	}
	identifiers := []string{words.Identifier(d.ID)}
	for _, alias := range d.Aliases {
		identifiers = append(identifiers, words.Identifier(alias))
	}
	slices.Sort(identifiers)
	for _, identifier := range slices.Compact(identifiers) {
		if identifier == "" {
			continue
		}
		if _, err := w.identifier.ExecContext(ctx, identifier, id); err != nil {
			return err
		}
	}
	for _, r := range p.sections {
		w.report.Sections++
		list, err := json.Marshal(r.section.Hierarchy)
		if err != nil {
			return err
		}
		if _, err := w.section.ExecContext(ctx, w.report.Sections, id, r.section.Level, string(list), r.section.Locator, r.heading, r.text); err != nil {
			return err
		}
		headWords, headStems := columns(Head(d.Title, r.section.Hierarchy))
		if _, err := w.terms.ExecContext(ctx, w.report.Sections, headWords, headStems, r.words, r.stems); err != nil {
			return err
		}
	}
	return nil
}

// Head is the title of the document and the headings of a section, each once.
func Head(title string, hierarchy []string) string {
	if !slices.Contains(hierarchy, title) {
		hierarchy = slices.Concat([]string{title}, hierarchy)
	}
	return strings.Join(hierarchy, "\n")
}

func columns(text string) (allWords, allStems string) {
	var w, s strings.Builder
	for _, term := range words.Terms(text) {
		w.WriteString(term.Word)
		w.WriteByte(' ')
		s.WriteString(term.Stem)
		s.WriteByte(' ')
	}
	return w.String(), s.String()
}

var (
	atxHeading = regexp.MustCompile(`^ {0,3}#{1,6}([ \t\r\n]|$)`)
	lineEnd    = regexp.MustCompile(`\r\n?|\n|$`)
	underline  = regexp.MustCompile(`[\r\n] {0,3}(=+|-+)[ \t]*(\r\n?|\n|$)`)
)

// headingEnd returns the end of the heading at the start of the source of a
// section: one line that starts with "#", or the lines down to the underline.
func headingEnd(source string) int {
	if !atxHeading.MatchString(source) {
		if at := underline.FindStringIndex(source); at != nil {
			return at[1]
		}
	}
	return lineEnd.FindStringIndex(source)[1]
}
