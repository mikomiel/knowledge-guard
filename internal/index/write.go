package index

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/mikomiel/knowledge-guard/internal/doc"
	"github.com/mikomiel/knowledge-guard/internal/policy"
	"github.com/mikomiel/knowledge-guard/internal/source"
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

type writer struct {
	rules  policy.Rules
	report Report
	// owners holds the citation of the document for each doc_id.
	owners                               map[string]string
	sources                              []Source
	document, identifier, section, terms *sql.Stmt
}

func write(ctx context.Context, file, fingerprint string, rules policy.Rules, sources []Source) (_ Report, err error) {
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
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA application_id = %d;", applicationID)+schema); err != nil {
		return Report{}, err
	}

	w := &writer{rules: rules, report: Report{Hidden: map[policy.Reason]int{}}, owners: map[string]string{}, sources: sources}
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
		for file, err := range s.Files {
			if err == nil {
				err = ctx.Err()
			}
			if err != nil {
				return Report{}, fmt.Errorf("source %s: %w", s.Name, err)
			}
			problem, err := w.add(ctx, s, file)
			if err != nil {
				return Report{}, fmt.Errorf("source %s: %s: %w", s.Name, file.Path, err)
			}
			if problem != "" {
				w.report.Skipped = append(w.report.Skipped, Skipped{s.Name, file.Path, problem})
			}
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO meta VALUES (?, ?, ?, ?)",
		layout, words.Version, fingerprint, len(w.report.Skipped) > 0); err != nil {
		return Report{}, err
	}
	if _, err := tx.ExecContext(ctx, frequentQuery); err != nil {
		return Report{}, fmt.Errorf("count the frequent words: %w", err)
	}
	return w.report, tx.Commit()
}

// add stores one document when the policy allows it. The problem says why the
// document cannot be read; an error ends the build.
func (w *writer) add(ctx context.Context, s Source, file source.File) (problem string, err error) {
	if file.Problem != "" {
		return file.Problem, nil
	}
	rules := w.rules[s.Name]
	parse := s.Fields.ParseMarkdown
	switch strings.ToLower(path.Ext(file.Path)) {
	case ".md", ".markdown", ".mdx":
	case ".txt":
		parse = s.Fields.ParseText
	default:
		return "unknown type of file", nil
	}
	d, parseErr := parse(file.Text)
	meta := policy.Metadata{Invalid: parseErr != nil}
	if parseErr == nil {
		meta = policy.Metadata{Audience: d.Audience, Status: d.Status, Sensitivity: d.Sensitivity, SourceClass: d.SourceClass}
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
	w.owners[docID] = cited
	w.report.Documents++
	return "", w.store(ctx, w.report.Documents, docID, s, file, d, meta, admission.Flagged)
}

func (w *writer) store(ctx context.Context, id int, docID string, s Source, file source.File, d *doc.Document, meta policy.Metadata, flagged bool) error {
	metadata, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	preamble := file.Text[d.BodyStart:]
	if len(d.Sections) > 0 {
		preamble = file.Text[d.BodyStart:d.Sections[0].Start]
	}
	blank := ""
	if len(bytes.TrimSpace(preamble)) == 0 {
		blank, preamble = string(preamble), nil
	}
	if _, err := w.document.ExecContext(ctx, id, docID, d.Title, s.Name, s.Commit, file.Path, string(metadata), flagged, blank); err != nil {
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

	if len(preamble) > 0 {
		if err := w.addSection(ctx, id, d.Title, doc.Section{Hierarchy: []string{}}, "", string(preamble)); err != nil {
			return err
		}
	}
	for _, section := range d.Sections {
		source := string(file.Text[section.Start:section.OwnEnd])
		end := headingEnd(source)
		if err := w.addSection(ctx, id, d.Title, section, source[:end], source[end:]); err != nil {
			return err
		}
	}
	return nil
}

func (w *writer) addSection(ctx context.Context, document int, title string, section doc.Section, heading, text string) error {
	w.report.Sections++
	id := w.report.Sections
	list, err := json.Marshal(section.Hierarchy)
	if err != nil {
		return err
	}
	if _, err := w.section.ExecContext(ctx, id, document, section.Level, string(list), section.Locator, heading, text); err != nil {
		return err
	}
	headWords, headStems := columns(Head(title, section.Hierarchy))
	textWords, textStems := columns(text)
	_, err = w.terms.ExecContext(ctx, id, headWords, headStems, textWords, textStems)
	return err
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
