package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/mikomiel/lorecite/internal/config"
	"github.com/mikomiel/lorecite/internal/words"
	_ "modernc.org/sqlite" // the driver "sqlite"
)

// layout is the version of the tables below and of the text and the metadata in
// them. Raise it with every change of these, also when internal/doc reads a file
// in another way: Open refuses an index with another layout. readOld does not, so
// sources.name, sources.accepted, documents.source and documents.path must keep
// their meaning, or get another name.
const layout = 9

// ErrNotReady reports an index that is missing, damaged or made for another
// configuration or program version, or that cannot be read.
var ErrNotReady = errors.New("the index is not ready")

// ErrConfiguration reports an index with another fingerprint.
var ErrConfiguration = errors.New("the index was made with another configuration")

// SQLite writes application_id into the header of the file. It says that the
// file is an index of this program, whatever its layout is.
const applicationID = 0x4c434958 // "LCIX"

// The rowid of terms is sections.id. The table terms has no content, so it holds
// the positions of the words but no second copy of the text. Its columns have
// the terms of internal/words with a space between them. head is the title of
// the document and the headings above the text.
//
// The body of a document is blank and then heading and text of its sections in
// the order of their ids, byte for byte. The text before the first heading is a
// section with level 0. When it has only white space, it is no section but blank.
//
// The next build compares with sources.accepted, and found is the number of this
// build. They differ only for a blocked source. Both can count documents that are
// hidden or withheld now, so no answer to a client may show them.
//
// meta.built is the start of the build in Unix seconds, before the choice of the
// first commit. Every build that replaces the file must write a new one, also when
// it blocks a source or finds no change: with an old one, the time would show a
// client that a hidden document changed.
const schema = `
CREATE TABLE meta (layout INTEGER, words TEXT, fingerprint TEXT, incomplete INTEGER, built INTEGER);
CREATE TABLE sources (name TEXT PRIMARY KEY, accepted INTEGER, found INTEGER) WITHOUT ROWID;
CREATE TABLE documents (
	id INTEGER PRIMARY KEY, doc_id TEXT, title TEXT, source TEXT, revision TEXT, path TEXT,
	metadata TEXT, -- policy.Metadata as JSON
	flagged INTEGER, blank TEXT
);
CREATE TABLE identifiers (
	identifier TEXT, document INTEGER, PRIMARY KEY (identifier, document)
) WITHOUT ROWID;
CREATE TABLE sections (
	id INTEGER PRIMARY KEY, document INTEGER,
	level INTEGER, hierarchy TEXT, -- JSON array
	locator TEXT, heading TEXT, text TEXT
);
CREATE INDEX sections_document ON sections (document);
CREATE VIRTUAL TABLE terms USING fts5 (
	head_words, head_stems, text_words, text_stems,
	content = '', tokenize = 'unicode61 remove_diacritics 0'
);
-- The terms that many sections have in any column of terms.
CREATE TABLE frequent (term TEXT PRIMARY KEY, sections INTEGER) WITHOUT ROWID;`

// frequentQuery fills the table frequent at the end of a build. A term with
// fewer sections costs a search too little to be counted.
const frequentQuery = `
CREATE VIRTUAL TABLE temp.vocabulary USING fts5vocab(main, terms, 'row');
INSERT INTO frequent SELECT term, doc FROM temp.vocabulary WHERE doc >= 500;
DROP TABLE temp.vocabulary;`

// Reader is one open index file. Its queries read the tables in schema.
type Reader struct {
	*sql.Conn
	// Incomplete means that the build could not read a document or blocked a source.
	Incomplete bool
	// Built is the start of the build in UTC. A later change of a document may not
	// be in the index.
	Built time.Time
	db    *sql.DB
}

// Open opens the index file at path for one answer. Every error is about the
// index: it is missing, damaged, or made with another fingerprint or program.
func Open(ctx context.Context, path, fingerprint string) (*Reader, error) {
	r, err := openFile(ctx, path)
	if err != nil {
		return nil, err
	}
	if err := r.check(ctx, fingerprint); err != nil {
		return nil, errors.Join(err, r.Close())
	}
	return r, nil
}

func openFile(ctx context.Context, path string) (*Reader, error) {
	// It also reports a missing file. The error of SQLite does not name it.
	path, err := config.IndexFile(path)
	if err != nil {
		return nil, err
	}
	// The errors of SQLite do not say why a file cannot be opened.
	if _, err := readBuild(path); err != nil {
		return nil, err
	}
	// Nobody changes a finished file, so SQLite needs no locks. Sorting stays in
	// memory, because a reader writes no files.
	db, err := open(path, "mode=ro&immutable=1&_pragma=temp_store(MEMORY)")
	if err != nil {
		return nil, err
	}
	// One connection stays on one file, also when a build replaces it.
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	r := &Reader{Conn: conn, db: db}
	if err := r.checkTables(ctx); err != nil {
		return nil, errors.Join(err, r.Close())
	}
	return r, nil
}

// checkTables refuses a view in place of a table, because a query on it may never
// end. The schema has only tables and indexes. SQLite also takes a view whose type
// is written as VIEW or as a BLOB, so the query does not look for the name view.
func (r *Reader) checkTables(ctx context.Context) error {
	var found bool
	err := r.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM sqlite_schema WHERE type NOT IN ('table', 'index'))").Scan(&found)
	if err == nil && found {
		err = errors.New("the index is damaged: it has a view, a trigger or an unknown object")
	}
	return err
}

func (r *Reader) Close() error {
	return errors.Join(r.Conn.Close(), r.db.Close())
}

func (r *Reader) check(ctx context.Context, fingerprint string) error {
	var gotLayout int
	if err := r.QueryRowContext(ctx, "SELECT layout FROM meta").Scan(&gotLayout); err != nil {
		return err
	}
	if gotLayout != layout {
		return fmt.Errorf("the index has layout %d, this program needs %d", gotLayout, layout)
	}
	var gotWords, gotFingerprint string
	var built int64
	err := r.QueryRowContext(ctx, "SELECT words, fingerprint, incomplete, built FROM meta").
		Scan(&gotWords, &gotFingerprint, &r.Incomplete, &built)
	switch {
	case err != nil:
		return err
	case gotWords != words.Version:
		return fmt.Errorf("the index has word rules %s, this program needs %s", gotWords, words.Version)
	case gotFingerprint != fingerprint:
		return ErrConfiguration
	}
	r.Built = time.Unix(built, 0).UTC()
	return nil
}

func open(path, parameters string) (*sql.DB, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path // C:/index.db
	}
	name := url.URL{Scheme: "file", Path: path, RawQuery: parameters + "&_pragma=mmap_size(0)&_pragma=cache_size(-2000)"}
	return sql.Open("sqlite", name.String())
}
