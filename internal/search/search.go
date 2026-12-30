// Package search answers a question from the index.
package search

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/mikomiel/knowledge-guard/internal/index"
	"github.com/mikomiel/knowledge-guard/internal/policy"
)

var (
	// ErrQuery reports a question that cannot be answered, for example a too long one.
	ErrQuery = errors.New("invalid query")
	// ErrIndex reports an index that is missing, damaged or made for another
	// configuration or program version. "knowledge-guard index" makes a new one.
	ErrIndex = errors.New("the index is not ready")
)

// Answer is what the command line and MCP return. tests/contract describes it.
type Answer struct {
	Query           string   `json:"query"`
	IndexIncomplete bool     `json:"index_incomplete"`
	Results         []Result `json:"results"`
}

type Result struct {
	DocID         string   `json:"doc_id"`
	Source        string   `json:"source"`
	Hierarchy     string   `json:"hierarchy"`
	DisplayText   string   `json:"display_text"`
	Score         float64  `json:"score"`
	DenseScore    *float64 `json:"dense_score"`
	LexicalScore  *float64 `json:"lexical_score"`
	MatchType     string   `json:"match_type"`
	ExactIDMatch  bool     `json:"exact_id_match"`
	Confidence    string   `json:"confidence"`
	SecurityFlags []string `json:"security_flags"`
}

// Searcher searches one index file. It is safe for concurrent use.
type Searcher struct {
	path, fingerprint string
	rules             *policy.Policy
}

// New does not open the file. Each search reads the file that is there then.
func New(path, fingerprint string, rules *policy.Policy) *Searcher {
	return &Searcher{path: path, fingerprint: fingerprint, rules: rules}
}

const (
	maxQuery    = 4096 // bytes
	maxResults  = 10
	maxSections = 2 // of one document
)

// Search returns the best sections for the query. An error wraps ErrQuery or
// ErrIndex, or it is the error of ctx. Its text is for the operator only.
func (s *Searcher) Search(ctx context.Context, query string) (Answer, error) {
	switch {
	case strings.TrimSpace(query) == "":
		return Answer{}, fmt.Errorf("%w: it is empty", ErrQuery)
	case len(query) > maxQuery:
		return Answer{}, fmt.Errorf("%w: %d bytes, the limit is %d", ErrQuery, len(query), maxQuery)
	case !utf8.ValidString(query):
		return Answer{}, fmt.Errorf("%w: it is not UTF-8", ErrQuery)
	}
	answer, err := s.search(ctx, query)
	if err != nil {
		if ctx.Err() != nil {
			return Answer{}, ctx.Err()
		}
		return Answer{}, fmt.Errorf("%w: %w", ErrIndex, err)
	}
	return answer, nil
}

func (s *Searcher) search(ctx context.Context, query string) (Answer, error) {
	file, err := index.Open(ctx, s.path, s.fingerprint)
	if err != nil {
		return Answer{}, err
	}
	defer file.Close() // The file is only read, so there is nothing to lose.

	answer := Answer{Query: query, IndexIncomplete: file.Incomplete, Results: []Result{}}
	parts := queryParts(query)
	owners, err := findOwners(ctx, file, query)
	if err != nil {
		return Answer{}, err
	}
	shown := map[int64]int{} // sections of each document
	full := map[int64]bool{} // sections of the documents that have no place left
	// add reports whether the answer has a place for more.
	add := func(h hit) (bool, error) {
		if full[h.section] {
			return true, nil
		}
		result, document, ok, err := s.result(ctx, file, h, parts)
		if err != nil || !ok {
			return true, err
		}
		answer.Results = append(answer.Results, result)
		if shown[document]++; shown[document] == maxSections {
			sections, err := queryIDs(ctx, file, sectionsQuery, document)
			if err != nil {
				return false, err
			}
			for _, section := range sections {
				full[section] = true
			}
		}
		return len(answer.Results) < maxResults, nil
	}

	if len(owners) > 0 {
		if err := eachHit(ctx, file, parts, owners, true, add); err != nil {
			return Answer{}, err
		}
		// The word search does not find each owner.
		for _, document := range owners {
			if shown[document] > 0 || len(answer.Results) == maxResults {
				continue
			}
			sections, err := queryIDs(ctx, file, sectionsQuery, document)
			if err != nil {
				return Answer{}, err
			}
			for _, section := range sections {
				if _, err := add(hit{section: section, exact: true}); err != nil {
					return Answer{}, err
				}
				if shown[document] > 0 {
					break
				}
			}
		}
	}
	if len(answer.Results) < maxResults {
		if err := eachHit(ctx, file, parts, owners, false, add); err != nil {
			return Answer{}, err
		}
	}
	// An identifier wins over every word, and the score has to say so.
	best := 0.0
	for _, r := range answer.Results {
		best = max(best, r.Score)
	}
	for i := range answer.Results {
		if answer.Results[i].ExactIDMatch {
			answer.Results[i].Score += best + 1
		}
	}
	return answer, nil
}
