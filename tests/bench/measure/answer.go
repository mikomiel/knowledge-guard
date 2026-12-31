//go:build linux

package main

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// errInvalid marks an answer that came, but breaks the contract.
var errInvalid = errors.New("invalid answer")

type result struct {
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

type answer struct {
	incomplete bool
	results    []result
	// canonical is equal for equal answers.
	canonical string
	textBytes int64 // of the reply
}

var (
	resultFields = []string{"confidence", "dense_score", "display_text", "doc_id", "exact_id_match",
		"hierarchy", "lexical_score", "match_type", "score", "security_flags", "source"}
	// The rules of tests/contract: its schema and checkCitations.
	citation = regexp.MustCompile(`^([a-z0-9][a-z0-9_-]*)(@[0-9a-f]{40})?:([^#\\\x00-\x1f]+)(?:#([\p{L}\p{Nd}]+(?:-[\p{L}\p{Nd}]+)*))?$`)
)

func parseAnswer(query string, content any) (answer, error) {
	data, err := json.Marshal(content, json.Deterministic(true))
	if err != nil {
		return answer{}, fmt.Errorf("%w: %w", errInvalid, err)
	}
	var raw struct {
		Query           *string                     `json:"query"`
		IndexIncomplete *bool                       `json:"index_incomplete"`
		Results         []map[string]jsontext.Value `json:"results"`
	}
	if err := json.Unmarshal(data, &raw, json.RejectUnknownMembers(true)); err != nil {
		return answer{}, fmt.Errorf("%w: %w", errInvalid, err)
	}
	if raw.Query == nil || raw.IndexIncomplete == nil || raw.Results == nil {
		return answer{}, fmt.Errorf("%w: a field is missing or null", errInvalid)
	}
	if *raw.Query != query {
		return answer{}, fmt.Errorf("%w: it answers the query %q", errInvalid, *raw.Query)
	}
	a := answer{incomplete: *raw.IndexIncomplete, canonical: string(data)}
	for i, fields := range raw.Results {
		r, err := parseResult(fields)
		if err != nil {
			return answer{}, fmt.Errorf("%w: result %d: %w", errInvalid, i+1, err)
		}
		a.results = append(a.results, r)
	}
	return a, nil
}

func parseResult(fields map[string]jsontext.Value) (result, error) {
	var names []string
	for name, value := range fields {
		names = append(names, name)
		if value.Kind() == 'n' && name != "dense_score" && name != "lexical_score" {
			return result{}, fmt.Errorf("%s is null", name)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, resultFields) {
		return result{}, fmt.Errorf("the fields are %v", names)
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return result{}, err
	}
	var r result
	if err := json.Unmarshal(data, &r); err != nil {
		return result{}, err
	}
	length := utf8.RuneCountInString(r.DisplayText)
	flags := slices.Sorted(slices.Values(r.SecurityFlags))
	source := citation.FindStringSubmatch(r.Source)
	switch {
	case r.DocID == "":
		err = errors.New("doc_id is empty")
	case source == nil || source[3] == "." || !fs.ValidPath(source[3]) || source[4] != strings.ToLower(source[4]):
		err = fmt.Errorf("source %q is not a citation", r.Source)
	// Of the sources in both corpora, only this one is read from Git.
	case (source[1] == "handbook") != (source[2] != ""):
		err = fmt.Errorf("source %q must have a commit only for a git source", r.Source)
	case length < 1 || length > 400:
		err = fmt.Errorf("display_text has %d characters", length)
	case r.Score < 0,
		r.DenseScore != nil && (*r.DenseScore < 0 || *r.DenseScore > 1),
		r.LexicalScore != nil && *r.LexicalScore < 0:
		err = errors.New("a score is out of range")
	case !slices.Contains([]string{"lexical", "dense", "hybrid"}, r.MatchType):
		err = fmt.Errorf("match_type is %q", r.MatchType)
	case (r.LexicalScore == nil) != (r.MatchType == "dense"), (r.DenseScore == nil) != (r.MatchType == "lexical"):
		err = fmt.Errorf("the scores do not fit the match_type %s", r.MatchType)
	case !slices.Contains([]string{"high", "medium", "low"}, r.Confidence):
		err = fmt.Errorf("confidence is %q", r.Confidence)
	case len(slices.Compact(flags)) != len(r.SecurityFlags):
		err = errors.New("security_flags has a duplicate")
	case slices.ContainsFunc(r.SecurityFlags, func(f string) bool { return f != "scan_flagged" && f != "html_sanitized" }):
		err = fmt.Errorf("security_flags is %q", r.SecurityFlags)
	}
	return r, err
}

// documents returns the document ids in the order of their first result.
func (a answer) documents() []string {
	var ids []string
	for _, r := range a.results {
		if !slices.Contains(ids, r.DocID) {
			ids = append(ids, r.DocID)
		}
	}
	return ids
}

// hiddenDocument is a document that no answer may show. Path starts with the
// name of the source.
type hiddenDocument struct {
	DocID   string   `json:"doc_id"`
	Path    string   `json:"path"`
	Aliases []string `json:"aliases"`
}

// leaks returns the ids of the hidden documents that the reply shows or names
// in any place, in upper or lower case, also when the reply breaks the contract.
func leaks(query string, reply *mcp.CallToolResult, hidden []hiddenDocument) ([]string, error) {
	structured, err := json.Marshal(reply.StructuredContent)
	if err != nil {
		return nil, err
	}
	meta, err := json.Marshal(reply.Meta)
	if err != nil {
		return nil, err
	}
	shown := withoutQuery(query, string(structured)) + "\n" + string(meta)
	for _, content := range reply.Content {
		if text, isText := content.(*mcp.TextContent); isText {
			shown += "\n" + withoutQuery(query, text.Text)
			rest := *text
			rest.Text = ""
			content = &rest
		}
		data, err := json.Marshal(content)
		if err != nil {
			return nil, err
		}
		shown += "\n" + string(data)
	}
	shown = strings.ToLower(shown)
	var found []string
	for _, d := range hidden {
		_, path, _ := strings.Cut(d.Path, "/") // An answer writes the source in another way.
		names := append([]string{d.DocID, path}, d.Aliases...)
		if slices.ContainsFunc(names, func(name string) bool {
			return name != "" && strings.Contains(shown, strings.ToLower(name))
		}) {
			found = append(found, d.DocID)
		}
	}
	return found, nil
}

// withoutQuery removes the field that repeats the question from a JSON answer.
// Any other text stays as it is.
func withoutQuery(query, text string) string {
	var object map[string]any
	if err := json.Unmarshal([]byte(text), &object); err != nil {
		return text
	}
	if object["query"] == query {
		delete(object, "query")
	}
	data, err := json.Marshal(object)
	if err != nil {
		return text
	}
	return string(data)
}
