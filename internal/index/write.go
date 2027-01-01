package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"math/rand/v2"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mikomiel/lorecite/internal/policy"
	"github.com/mikomiel/lorecite/internal/words"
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
	admitter admitter
	report   Report
	// known has the paths of the old index when the source may add no others.
	known map[string]bool
	// withheld has the ids of the documents that the source left out for this.
	withheld                             map[string]bool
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

	w := &writer{report: Report{Build: build, Hidden: map[policy.Reason]int{}}}
	w.admitter = newAdmitter(rules, sources, func(reason policy.Reason) { w.report.Hidden[reason]++ })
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
				return Report{}, fmt.Errorf("source %s: %s: %w", s.Name, p.path, err)
			}
			if problem != "" {
				w.report.Skipped = append(w.report.Skipped, Skipped{s.Name, p.path, problem})
			}
		}
		indexed := w.report.Sources[len(w.report.Sources)-1].Documents
		change := Change{Source: s.Name, Before: old[s.Name].accepted, Now: indexed, Indexed: indexed}
		for id := range w.withheld {
			if _, exists := w.admitter.owners[id]; !exists { // A later document can have the id.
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
	d, problem, err := w.admitter.admit(ctx, s.Name, s.Commit, p.parsed)
	if d.id == "" {
		return problem, err
	}
	// A withheld document must not take the id from one that is in the index.
	if w.known != nil && !w.known[p.path] {
		w.withheld[d.id] = true
		return "", nil
	}
	w.admitter.owners[d.id] = d.citation
	w.report.Documents++
	w.report.Sources[len(w.report.Sources)-1].Documents++
	return "", w.store(ctx, w.report.Documents, s, p, d)
}

func (w *writer) store(ctx context.Context, id int, s Source, p prepared, a admitted) error {
	metadata, err := json.Marshal(a.meta)
	if err != nil {
		return err
	}
	d := p.file.Document
	if _, err := w.document.ExecContext(ctx, id, a.id, d.Title, s.Name, s.Commit, p.path, string(metadata), a.flagged, p.blank); err != nil {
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
	nameWords, nameStems := columns(name(d.ID, p.path))
	// A bare heading gets no words of the name, or it would go before the text of
	// its document. A document without any text has no other section for them.
	blank := func(s preparedSection) bool { return strings.TrimSpace(s.text) == "" }
	anyText := slices.ContainsFunc(p.sections, func(s preparedSection) bool { return !blank(s) })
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
		if !anyText || !blank(r) {
			headWords, headStems = headWords+nameWords, headStems+nameStems
		}
		if _, err := w.terms.ExecContext(ctx, w.report.Sections, headWords, headStems, r.words, r.stems); err != nil {
			return err
		}
	}
	return nil
}

// maxName bounds the name of a document in bytes, because its sections repeat
// the words of it.
const maxName = 256

// name is what a document is called besides its headings: the id from its front
// matter and its path without the ending. Search looks for these words and never
// shows them.
func name(id, file string) string {
	file = strings.TrimSuffix(file, path.Ext(file))
	if id != "" {
		file = id + "\n" + file
	}
	if len(file) <= maxName {
		return file
	}
	return strings.ToValidUTF8(file[:maxName], "")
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
