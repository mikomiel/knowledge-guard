// Package read gives documents, the list of collections and the status from the index.
package read

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/mikomiel/lorecite/internal/doc"
	"github.com/mikomiel/lorecite/internal/index"
	"github.com/mikomiel/lorecite/internal/policy"
	"github.com/mikomiel/lorecite/internal/wikilink"
)

var (
	// ErrRequest reports a request that has no answer for any document or for
	// this one, for example an offset after the end.
	ErrRequest = errors.New("invalid request")
	// ErrMode reports a mode that does not exist. It is an ErrRequest.
	ErrMode = fmt.Errorf("%w: the mode is not outline, summary, section or full", ErrRequest)
	// ErrNoSection reports the mode section with nothing that names a section. It
	// is an ErrRequest.
	ErrNoSection = fmt.Errorf("%w: the mode section needs a section", ErrRequest)
	// ErrSection reports that a visible document has no section with the locator.
	ErrSection = errors.New("section not found")
)

const (
	modeOutline = "outline"
	modeSummary = "summary"
	modeSection = "section"
	modeFull    = "full"
)

const (
	maxText     = 8000 // characters
	maxSummary  = 600  // characters
	maxHeadings = 200
)

// Request asks for one document. Without a mode, it asks for the section. When
// there is no section, it asks for the outline, or for the full text of a
// document without headings.
type Request struct {
	Document string // a doc_id, a citation or a wikilink
	Mode     string
	Section  string // a locator; it wins over the one in Document
	Offset   int    // in characters, for an outline in headings
}

// Check reports what is wrong with a request whatever the document is. The error
// wraps ErrRequest.
func (request Request) Check() error {
	switch request.Mode {
	case "", modeOutline, modeSummary, modeSection, modeFull:
	default:
		return ErrMode
	}
	switch {
	case request.Offset < 0:
		return fmt.Errorf("%w: the offset is below 0", ErrRequest)
	case request.Offset > 0 && request.Mode == modeSummary:
		return fmt.Errorf("%w: a summary has no offset", ErrRequest)
	case request.Section != "" && request.Mode != "" && request.Mode != modeSection:
		return fmt.Errorf("%w: only the mode section has a section", ErrRequest)
	}
	return nil
}

// Answer is what the command line and MCP return. tests/contract describes it.
type Answer struct {
	DocID           string   `json:"doc_id"`
	Citation        string   `json:"citation"`
	Title           string   `json:"title"`
	Mode            string   `json:"mode"`
	IndexIncomplete bool     `json:"index_incomplete"`
	SecurityFlags   []string `json:"security_flags"`
	// PreambleChars is the size of the text before the first heading, only in the mode outline.
	PreambleChars int       `json:"preamble_chars,omitzero"`
	Outline       []Heading `json:"outline,omitzero"` // only in the mode outline
	Text          *string   `json:"text,omitzero"`    // in all other modes
	Truncated     bool      `json:"truncated"`
	NextOffset    int       `json:"next_offset,omitzero"`
}

type Heading struct {
	Level   int    `json:"level"`
	Title   string `json:"title"`
	Locator string `json:"locator"`
	Chars   int    `json:"chars"` // of the whole section
}

// Reader reads from one index file. It is safe for concurrent use.
type Reader struct {
	path, fingerprint string
	rules             policy.Rules
}

// New does not open the file. Each read uses the file that is there then.
func New(path, fingerprint string, rules policy.Rules) *Reader {
	return &Reader{path: path, fingerprint: fingerprint, rules: rules}
}

// Read answers one request. An error wraps policy.ErrNotFound, ErrLink,
// ErrSection, ErrRequest or index.ErrNotReady, or it is the error of ctx. Its text
// is for the operator only, but it holds nothing of the request.
func (r *Reader) Read(ctx context.Context, request Request) (Answer, error) {
	if err := request.Check(); err != nil {
		return Answer{}, err
	}
	answer, err := r.read(ctx, request)
	if ctx.Err() == nil && (errors.Is(err, policy.ErrNotFound) || errors.Is(err, ErrLink) || errors.Is(err, ErrSection) || errors.Is(err, ErrRequest)) {
		return Answer{}, err
	}
	return answer, notReady(ctx, err)
}

// notReady says that an error is about the index, unless ctx has ended.
func notReady(ctx context.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	}
	return fmt.Errorf("%w: %w", index.ErrNotReady, err)
}

func (r *Reader) read(ctx context.Context, request Request) (Answer, error) {
	file, err := index.Open(ctx, r.path, r.fingerprint)
	if err != nil {
		return Answer{}, err
	}
	defer file.Close() // The file is only read, so there is nothing to lose.

	d, cited, err := find(ctx, file, request.Document)
	// Nothing about the document may be in an error before this decision. It comes
	// before the link, because a hidden document can have the text of a link as its id.
	if err == nil && !r.rules[d.source].Visible(d.meta) {
		err = policy.ErrNotFound
	}
	var l wikilink.Link
	if errors.Is(err, policy.ErrNotFound) {
		var ok bool
		// get has no current note, so a link without a name names nothing.
		if l, ok = wikilink.Parse(request.Document); ok && l.Name != "" {
			d, err = findLink(ctx, file, r.rules, l)
		}
	}
	if err != nil {
		return Answer{}, err
	}
	a := &answerer{rules: r.rules[d.source], document: d}
	section := cmp.Or(request.Section, cited)
	sections, err := readSections(ctx, file, d.id)
	if err != nil {
		return Answer{}, err
	}
	mode := request.Mode
	if section == "" && (l.Block != "" || len(l.Headings) > 0) && (mode == "" || mode == modeSection) {
		at := linkSection(l, sections, a.release)
		if at < 0 {
			return Answer{}, ErrSection
		}
		if section = sections[at].locator; section == "" {
			mode = cmp.Or(mode, modeFull) // The block stands before the first heading.
		}
	}
	if mode == "" {
		switch {
		case section != "":
			mode = modeSection
		case slices.ContainsFunc(sections, func(s part) bool { return s.level > 0 }):
			mode = modeOutline
		default:
			mode = modeFull
		}
	}
	at := -1
	if mode != modeSection {
		section = ""
	} else if section == "" {
		return Answer{}, ErrNoSection
	} else if at = slices.IndexFunc(sections, func(s part) bool { return s.locator == section }); at < 0 {
		return Answer{}, ErrSection
	}

	citation := index.Citation(d.source, d.commit, d.path, section)
	a.answer = Answer{
		DocID:           a.show(d.docID),
		Citation:        a.show(citation),
		Title:           a.show(d.title),
		Mode:            mode,
		IndexIncomplete: file.Incomplete,
	}
	if a.answer.DocID != d.docID || a.answer.Citation != citation {
		return Answer{}, policy.ErrNotFound // They would name another document.
	}
	switch mode {
	case modeOutline:
		err = a.outline(sections, request.Offset)
	case modeSummary:
		a.summary(d.blank + join(sections))
	case modeFull:
		err = a.text(d.blank+join(sections), request.Offset)
	case modeSection:
		err = a.text(join(withSubsections(sections, at)), request.Offset)
	}
	if err := cmp.Or(a.denied, err); err != nil {
		return Answer{}, err
	}
	slices.Sort(a.flags)
	a.answer.SecurityFlags = append([]string{}, slices.Compact(a.flags)...)
	return a.answer, nil
}

type document struct {
	id                                 int64
	docID, title, source, commit, path string
	meta                               policy.Metadata
	flagged                            bool
	blank                              string // white space before the first section
}

const documentQuery = `
SELECT id, doc_id, title, source, revision, path, metadata, flagged, blank FROM documents WHERE `

// find returns the document that the caller names and the locator of a citation.
func find(ctx context.Context, file *index.Reader, name string) (_ document, locator string, err error) {
	d, err := queryDocument(ctx, file, "doc_id = ?", name)
	if !errors.Is(err, policy.ErrNotFound) {
		return d, "", err
	}
	source, path, locator, ok := index.ParseCitation(name)
	if !ok {
		return document{}, "", policy.ErrNotFound
	}
	d, err = queryDocument(ctx, file, "source = ? AND path = ?", source, path)
	return d, locator, err
}

func queryDocument(ctx context.Context, file *index.Reader, condition string, args ...any) (document, error) {
	d, err := scanDocument(file.QueryRowContext(ctx, documentQuery+condition, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return document{}, policy.ErrNotFound
	}
	return d, err
}

func scanDocument(row interface{ Scan(...any) error }) (document, error) {
	var d document
	var metadata string
	if err := row.Scan(&d.id, &d.docID, &d.title, &d.source, &d.commit, &d.path, &metadata, &d.flagged, &d.blank); err != nil {
		return document{}, fmt.Errorf("read a document: %w", err)
	}
	if err := json.Unmarshal([]byte(metadata), &d.meta); err != nil {
		return document{}, fmt.Errorf("read the metadata of a document: %w", err)
	}
	return d, nil
}

// part is a heading of the document with its own text. Before the first heading, level is 0
// and the locator is empty.
type part struct {
	level                         int
	title, locator, heading, text string
}

func readSections(ctx context.Context, file *index.Reader, document int64) ([]part, error) {
	// The whole hierarchy of each section would repeat long headings many times.
	rows, err := file.QueryContext(ctx, `SELECT level, coalesce(json_extract(hierarchy, '$[#-1]'), ''), locator, heading, text
		FROM sections WHERE document = ? ORDER BY id`, document)
	if err != nil {
		return nil, fmt.Errorf("read the sections: %w", err)
	}
	defer rows.Close()
	var list []part
	for rows.Next() {
		var s part
		if err := rows.Scan(&s.level, &s.title, &s.locator, &s.heading, &s.text); err != nil {
			return nil, fmt.Errorf("read the sections: %w", err)
		}
		list = append(list, s)
	}
	return list, rows.Err()
}

// hierarchies returns the titles of the parents and of the section itself for each
// section, as the index has them. The sections share the titles.
func hierarchies(sections []part) [][]string {
	list := make([][]string, len(sections))
	var open []part // the parents, the levels rise
	for i, s := range sections {
		if s.level == 0 {
			continue // the text before the first heading
		}
		for len(open) > 0 && open[len(open)-1].level >= s.level {
			open = open[:len(open)-1]
		}
		open = append(open, s)
		for _, parent := range open {
			list[i] = append(list[i], parent.title)
		}
	}
	return list
}

func withSubsections(sections []part, i int) []part {
	end := i + 1
	for end < len(sections) && sections[end].level > sections[i].level {
		end++
	}
	return sections[i:end]
}

func join(sections []part) string {
	var b strings.Builder
	for _, s := range sections {
		b.WriteString(s.heading)
		b.WriteString(s.text)
	}
	return b.String()
}

// answerer fills the answer about one document.
type answerer struct {
	rules    *policy.Policy
	document document
	answer   Answer
	flags    []string
	denied   error
}

// release passes text through the policy. The caller sees only its result.
func (a *answerer) release(text string) policy.Released {
	released, err := a.rules.Release(a.document.meta, a.document.flagged, text)
	if err != nil {
		a.denied = err
	}
	return released
}

// show releases text that is in the answer, so its flags are there too.
func (a *answerer) show(text string) string {
	released := a.release(text)
	a.flags = append(a.flags, released.SecurityFlags()...)
	return released.Text()
}

func (a *answerer) outline(sections []part, offset int) error {
	if len(sections) > 0 && sections[0].level == 0 {
		a.answer.PreambleChars = utf8.RuneCountInString(a.release(join(sections[:1])).Text())
		sections = sections[1:]
	}
	if err := checkOffset(offset, len(sections)); err != nil {
		return err
	}
	a.answer.Outline = []Heading{}
	size := 0
	for i := offset; i < len(sections); i++ {
		title, locator := a.release(sections[i].title), a.release(sections[i].locator)
		size += utf8.RuneCountInString(title.Text()) + utf8.RuneCountInString(locator.Text())
		// The first heading is always there, so that each part makes progress.
		if i-offset == maxHeadings || i > offset && size > maxText {
			a.answer.Truncated, a.answer.NextOffset = true, i
			break
		}
		a.flags = append(append(a.flags, title.SecurityFlags()...), locator.SecurityFlags()...)
		a.answer.Outline = append(a.answer.Outline, Heading{
			Level:   sections[i].level,
			Title:   title.Text(),
			Locator: locator.Text(),
			Chars:   utf8.RuneCountInString(a.release(join(withSubsections(sections, i))).Text()),
		})
	}
	return nil
}

func (a *answerer) summary(body string) {
	text := strings.TrimSpace(a.show(body))
	end := chunkEnd(text, 0, maxSummary, nil)
	a.answer.Truncated = end < len(text)
	text = strings.TrimSpace(text[:end])
	a.answer.Text = &text
}

// text gives one chunk of the source. The whole source goes through the policy
// before the cut, because the sanitizer does not see a tag that is cut.
func (a *answerer) text(source string, offset int) error {
	text := a.show(source)
	total := utf8.RuneCountInString(text)
	if err := checkOffset(offset, total); err != nil {
		return err
	}
	start := byteOffset(text, offset)
	var code []doc.Span
	if total-offset > maxText {
		code = doc.CodeSpans([]byte(text))
	}
	end := chunkEnd(text, start, maxText, code)
	chunk := text[start:end]
	a.answer.Text = &chunk
	if end < len(text) {
		a.answer.Truncated, a.answer.NextOffset = true, offset+utf8.RuneCountInString(chunk)
	}
	return nil
}

// An empty document has a first answer, but no other text has one at its end.
func checkOffset(offset, total int) error {
	if offset > 0 && offset >= total {
		return fmt.Errorf("%w: the offset is not before the end", ErrRequest)
	}
	return nil
}
