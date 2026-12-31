package search

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/mikomiel/knowledge-guard/internal/index"
	"github.com/mikomiel/knowledge-guard/internal/words"
)

const (
	ownersQuery = `
SELECT DISTINCT document FROM identifiers
WHERE identifier IN (SELECT value FROM json_each(?)) ORDER BY document`

	// Those with text come first.
	sectionsQuery = `
SELECT id FROM sections WHERE document = ? ORDER BY trim(text, char(32, 9, 10, 13)) = '', id`

	frequentQuery = `
SELECT term, sections FROM frequent WHERE term IN (SELECT value FROM json_each(?))`

	// There is no LIMIT: one long document can have more hits than any limit.
	// The rank of FTS5 is negative, also for very common words, because its idf
	// has a lower limit above 0. The last bits of the score differ between
	// processors, and a tie must stay a tie.
	hitsQuery = `
SELECT rowid, round(-bm25(terms, 2.0, 2.0, 1.0, 1.0), 9) AS score FROM terms
WHERE terms MATCH ?
	AND (rowid IN (SELECT id FROM sections WHERE document IN (SELECT value FROM json_each(?)))) = ?
ORDER BY score DESC, rowid`
)

type hit struct {
	section int64
	// lexical is 0 for a document that only its identifier found.
	lexical float64
	exact   bool
}

// findOwners returns the documents that own an identifier in the query.
func findOwners(ctx context.Context, file *index.Reader, query string) ([]int64, error) {
	candidates, err := json.Marshal(words.Candidates(query))
	if err != nil {
		return nil, err
	}
	return queryIDs(ctx, file, ownersQuery, string(candidates))
}

// matchQuery returns the FTS5 query for the parts that are searched, or "".
func matchQuery(ctx context.Context, file *index.Reader, parts []part) (string, error) {
	var terms []string
	for _, p := range parts {
		for _, term := range p {
			terms = append(terms, term.Word, term.Stem)
		}
	}
	list, err := json.Marshal(terms)
	if err != nil {
		return "", err
	}
	rows, err := file.QueryContext(ctx, frequentQuery, string(list))
	if err != nil {
		return "", fmt.Errorf("read the frequent words: %w", err)
	}
	defer rows.Close()
	frequent := map[string]int{}
	for rows.Next() {
		var term string
		var sections int
		if err := rows.Scan(&term, &sections); err != nil {
			return "", fmt.Errorf("read the frequent words: %w", err)
		}
		frequent[term] = sections
	}
	return matchExpression(rarest(parts, frequent)), rows.Err()
}

// eachHit gives the sections that match to add, best first, until add returns
// false. They are those of the owners or all others.
func eachHit(ctx context.Context, file *index.Reader, match string, owners []int64, exact bool, add func(hit) (bool, error)) error {
	if match == "" {
		return nil
	}
	list, err := json.Marshal(owners)
	if err != nil {
		return err
	}
	rows, err := file.QueryContext(ctx, hitsQuery, match, string(list), exact)
	if err != nil {
		return fmt.Errorf("search words: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		h := hit{exact: exact}
		if err := rows.Scan(&h.section, &h.lexical); err != nil {
			return fmt.Errorf("search words: %w", err)
		}
		if more, err := add(h); err != nil || !more {
			return err
		}
	}
	return rows.Err()
}

func queryIDs(ctx context.Context, file *index.Reader, query string, args ...any) ([]int64, error) {
	rows, err := file.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("read ids: %w", err)
	}
	defer rows.Close()
	var list []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("read ids: %w", err)
		}
		list = append(list, id)
	}
	return list, rows.Err()
}
