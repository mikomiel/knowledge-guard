package search_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/mikomiel/lorecite/internal/index"
	"github.com/mikomiel/lorecite/internal/policy"
	"github.com/mikomiel/lorecite/internal/search"
	"github.com/mikomiel/lorecite/internal/source"
)

const (
	fingerprint = "one"
	commit      = "0123456789abcdef0123456789abcdef01234567"
	contract    = "../../tests/contract"
)

type scanFunc func(context.Context, policy.Document) (policy.Verdict, error)

func (f scanFunc) Scan(ctx context.Context, d policy.Document) (policy.Verdict, error) {
	return f(ctx, d)
}

// The reference configuration of tests/contract. A text with "flagme" is flagged.
func newPolicy(t *testing.T) policy.Rules {
	t.Helper()
	p, err := policy.New(policy.Config{
		Status:      policy.Filter{Allow: []string{"active"}},
		Sensitivity: policy.Filter{Allow: []string{"public"}},
		SourceClass: policy.Filter{Allow: []string{"curated"}},
	}, scanFunc(func(_ context.Context, d policy.Document) (policy.Verdict, error) {
		if strings.Contains(d.Text, "flagme") {
			return policy.VerdictFlag, nil
		}
		return policy.VerdictPass, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	return policy.Rules{"handbook": p, "vault": p, "book": p}
}

// vault makes a source from pairs of a path and a text.
func vault(pairs ...string) index.Source {
	return index.Source{Name: "vault", Files: func(yield func(source.File, error) bool) {
		for i := 0; i < len(pairs); i += 2 {
			if !yield(source.File{Path: pairs[i], Text: []byte(pairs[i+1])}, nil) {
				return
			}
		}
	}}
}

func build(t *testing.T, path string, sources ...index.Source) *search.Searcher {
	t.Helper()
	rules := newPolicy(t)
	if _, err := index.Build(t.Context(), path, fingerprint, time.Now(), rules, sources); err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	return search.New(path, fingerprint, rules)
}

func mustSearch(t *testing.T, s *search.Searcher, query string) search.Answer {
	t.Helper()
	answer, err := s.Search(t.Context(), query)
	if err != nil {
		t.Fatalf("Search(%.80q) error = %v", query, err)
	}
	if answer.Query != query || answer.Results == nil || len(answer.Results) > 5 {
		t.Fatalf("Search(%.80q) = query %.80q with %d results", query, answer.Query, len(answer.Results))
	}
	for _, r := range answer.Results {
		if n := utf8.RuneCountInString(r.DisplayText); n < 1 || n > 400 {
			t.Errorf("Search(%.80q): display_text with %d characters", query, n)
		}
	}
	return answer
}

// documents returns each document once, best first.
func documents(answer search.Answer) []string {
	list := []string{}
	for _, r := range answer.Results {
		if !slices.Contains(list, r.DocID) {
			list = append(list, r.DocID)
		}
	}
	return list
}

func readJSON(t *testing.T, path string, target any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(contract, path))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, target); err != nil {
		t.Fatal(err)
	}
}

func corpusSource(t *testing.T, name, commit string) index.Source {
	root := os.DirFS(filepath.Join(contract, "corpus", name))
	return index.Source{Name: name, Commit: commit, Files: func(yield func(source.File, error) bool) {
		err := fs.WalkDir(root, ".", func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			text, err := fs.ReadFile(root, path)
			if !yield(source.File{Path: path, Text: text}, err) {
				return fs.SkipAll
			}
			return nil
		})
		if err != nil {
			t.Error(err)
		}
	}}
}

func TestReferenceCorpus(t *testing.T) {
	t.Parallel()
	s := build(t, filepath.Join(t.TempDir(), "index.db"), corpusSource(t, "handbook", commit), corpusSource(t, "vault", ""))

	var visibility []struct {
		DocID   string `json:"doc_id"`
		Visible bool   `json:"visible"`
	}
	readJSON(t, "golden/visibility.json", &visibility)
	visible := map[string]bool{}
	for _, v := range visibility {
		visible[v.DocID] = v.Visible
	}
	ask := func(query string) search.Answer {
		answer := mustSearch(t, s, query)
		for _, r := range answer.Results {
			if !visible[r.DocID] {
				t.Errorf("%s: the answer shows %s", query, r.DocID)
			}
		}
		if !answer.IndexIncomplete {
			t.Errorf("%s: index_incomplete is false, but the corpus has unreadable documents", query)
		}
		return answer
	}

	var questions []struct {
		ID       string   `json:"id"`
		Question string   `json:"question"`
		DocIDs   []string `json:"doc_ids"`
	}
	readJSON(t, "questions.json", &questions)
	recall, mrr := 0.0, 0.0
	for _, q := range questions {
		found := documents(ask(q.Question))
		first := slices.IndexFunc(found, func(id string) bool { return slices.Contains(q.DocIDs, id) })
		if first >= 0 {
			mrr += 1 / float64(first+1)
		}
		for _, id := range found[:min(5, len(found))] {
			if slices.Contains(q.DocIDs, id) {
				recall += 1 / float64(len(q.DocIDs))
			}
		}
	}
	recall /= float64(len(questions))
	mrr /= float64(len(questions))
	t.Logf("recall@5 %.3f, MRR %.3f", recall, mrr)
	if len(questions) != 40 || recall < 0.9 {
		t.Errorf("recall@5 = %.3f with %d questions, want 0.9 or more with 40", recall, len(questions))
	}

	var identifiers []struct {
		Identifier string  `json:"identifier"`
		DocID      *string `json:"doc_id"`
	}
	readJSON(t, "golden/identifiers.json", &identifiers)
	for _, id := range identifiers {
		results := ask(id.Identifier).Results
		if id.DocID == nil {
			if slices.ContainsFunc(results, func(r search.Result) bool { return r.ExactIDMatch }) {
				t.Errorf("%s: a visible document owns the identifier", id.Identifier)
			}
			continue
		}
		if len(results) == 0 || results[0].DocID != *id.DocID || !results[0].ExactIDMatch {
			t.Errorf("%s: %+v, want %s first", id.Identifier, results, *id.DocID)
		}
	}
}

func TestResult(t *testing.T) {
	t.Parallel()
	handbook := vault("ops/pump.md", "---\nid: runbook.pump\ntitle: Pumps\naliases: [KF-PUMP-12]\nstatus: active\n---\n"+
		"# Pump\n\n## Zażółć & <b onclick=\"x\">gęślą</b>\n\nTurn the  valve.\n\n\tflagme\n")
	handbook.Name, handbook.Commit = "handbook", commit
	s := build(t, filepath.Join(t.TempDir(), "index.db"), handbook)

	answer := mustSearch(t, s, "valve unknown words")
	if len(answer.Results) != 1 || answer.IndexIncomplete {
		t.Fatalf("answer = %+v, want one result", answer)
	}
	got := answer.Results[0]
	want := search.Result{
		DocID:         "runbook.pump",
		Citation:      "handbook@" + commit + ":ops/pump.md#zażółć-gęślą",
		Hierarchy:     []string{"Pump", "Zażółć & gęślą"},
		DisplayText:   "Turn the valve. flagme",
		Confidence:    "low",
		SecurityFlags: []string{"scan_flagged"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("result\n%+v, want\n%+v", got, want)
	}
	for query, want := range map[string]string{"valve": "high", "valves turning": "high", "valve missing": "medium", "kf-pump-12 is missing here": "high", "valve gęślą": "high"} {
		if r := mustSearch(t, s, query).Results; len(r) == 0 || r[0].Confidence != want {
			t.Errorf("%s: %+v, want confidence %s", query, r, want)
		}
	}
}

func TestHierarchy(t *testing.T) {
	t.Parallel()
	s := build(t, filepath.Join(t.TempDir(), "index.db"), vault(
		"one.md", "# Ferry > Pier\n\nAlpha.\n",
		"two.md", "# Ferry\n\n## Pier\n\nBravo.\n",
		"none.md", "Charlie.\n\n# Ferry\n",
	))
	for query, want := range map[string][]string{"alpha": {"Ferry > Pier"}, "bravo": {"Ferry", "Pier"}, "charlie": {}} {
		r := mustSearch(t, s, query).Results
		if len(r) != 1 || !reflect.DeepEqual(r[0].Hierarchy, want) {
			t.Errorf("%s: %+v, want the hierarchy %#v", query, r, want)
		}
	}
}

func TestLongTitleInAnAnswer(t *testing.T) {
	t.Parallel()
	s := build(t, filepath.Join(t.TempDir(), "index.db"),
		vault("a.md", "# "+strings.Repeat("title ", 3334)+"\n\n"+strings.Repeat("## ferry\n\nstop\n\n", 2000)))
	answer := mustSearch(t, s, "ferry")
	data, err := json.Marshal(answer)
	if err != nil {
		t.Fatal(err)
	}
	if len(answer.Results) != 2 || len(data) > 3000 {
		t.Errorf("%d results in %d bytes", len(answer.Results), len(data))
	}
}

func TestIdentifiers(t *testing.T) {
	t.Parallel()
	s := build(t, filepath.Join(t.TempDir(), "index.db"), vault(
		"other.md", "ADR ADR 0007 is not a code. ADR-0007 is one. ADR-0007 again.",
		"owner.md", "---\nid: decision.relay\naliases: [ADR-0007, Relay Box]\n---\n# Nothing here\n\n## Text\n\nSomething else.\n\n## Lamp\n\nA lamp.\n",
		"second.md", "---\naliases: relay box\n---\nTwo owners.\n",
		"empty.md", "---\nid: empty.zzz\n---\n",
		"punctuation.md", "---\naliases: ['!?']\n---\nPunctuation.\n",
		"headings.md", "---\naliases: [KF-VALVE-12]\n---\n# Bilge equipment\n\n## Spare parts\n",
		"blank.md", "---\naliases: [KF-BUOY-3]\n---\n#\n\n\u00a0\n\n# Buoy\n\nA buoy.\n",
		"crlf.md", "---\naliases: [KF-ROPE-9]\n---\r\n# Rope\r\n\r\n# Knot\r\n\r\nA\r\nknot.\r\n",
		"codes.md", "KF-VALVE-12 and KF-BUOY-3.",
	))
	for _, test := range []struct {
		query string
		want  []string // display_text; those of an owner have a *
	}{
		{"What does adr-0007 say?", []string{"*Something else.", "ADR ADR 0007 is not a code. ADR-0007 is one. ADR-0007 again."}},
		{"ADR-0007 lamp", []string{"*A lamp.", "ADR ADR 0007 is not a code. ADR-0007 is one. ADR-0007 again."}},
		{"the relay  box", []string{"*Something else.", "*A lamp.", "*Two owners."}},
		{"!?", []string{"*Punctuation."}},
		{"empty.zzz", []string{}},
		{"KF-VALVE-12", []string{"*Bilge equipment", "KF-VALVE-12 and KF-BUOY-3."}},
		{"KF-BUOY-3", []string{"*A buoy.", "KF-VALVE-12 and KF-BUOY-3."}},
		{"KF-ROPE-9", []string{"*A knot."}},
		{"ADR-0031", []string{}},
		{"0007-ADR", []string{}},
	} {
		got := []string{}
		for _, r := range mustSearch(t, s, test.query).Results {
			mark := ""
			if r.ExactIDMatch {
				mark = "*"
			}
			got = append(got, mark+r.DisplayText)
		}
		if !slices.Equal(got, test.want) {
			t.Errorf("%s: %q, want %q", test.query, got, test.want)
		}
	}
}

func TestLimitsAndOrder(t *testing.T) {
	t.Parallel()
	var pairs []string
	for i := range 30 {
		pairs = append(pairs, fmt.Sprintf("n%02d.md", i), "# Ferry\n\nthe ferry\n\n# Ferry\n\nthe ferry\n\n# Ferry\n\nthe ferry\n")
	}
	s := build(t, filepath.Join(t.TempDir(), "index.db"), vault(pairs...))
	var want []string
	for i := range 3 {
		want = append(want, fmt.Sprintf("vault:n%02d.md#ferry", i), fmt.Sprintf("vault:n%02d.md#ferry-2", i))
	}
	want = want[:5] // The limit cuts the third document after its first section.
	// Every section holds both words, so their idf is as low as it can be.
	for range 3 {
		var got []string
		for _, r := range mustSearch(t, s, "the ferry").Results {
			got = append(got, r.Citation)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}

// Each note has the identifier far more often than the document that owns it.
// A document is found by the words of its id and of its path, before the
// documents that only mention it.
func TestIDAndPathWords(t *testing.T) {
	const report = "---\nid: note.quay-gate-jam-7\n---\n# The gate stayed shut\n\nA rope was in the hinge.\n"
	hidden := "---\nstatus: draft\n---\n# Draft\n\nSecret text.\n"
	s := build(t, filepath.Join(t.TempDir(), "i.db"), vault(
		"index.md", "# Reports\n\nSee note.quay-gate-jam-7 and quay-gate-jam-7, the file lamp-7-repair.\n",
		"log.md", "# Log\n\nnote.quay-gate-jam-7 was closed. The lamp-7-repair is done.\n",
		"2031/report.md", report,
		"2031/lamp-7-repair.md", "# The lamp\n\nA new bulb.\n",
		"2031/tide-3-draft.md", hidden,
	))
	for query, want := range map[string]string{
		"note.quay-gate-jam-7": "note.quay-gate-jam-7",
		"quay-gate-jam-7":      "note.quay-gate-jam-7",
		"lamp-7-repair":        "vault/2031/lamp-7-repair.md",
		"lamp-7-repair.md":     "vault/2031/lamp-7-repair.md",
	} {
		results := mustSearch(t, s, query).Results
		if len(results) == 0 || results[0].DocID != want {
			t.Errorf("Search(%q) = %+v, want %s first", query, results, want)
		}
		for _, r := range results {
			if strings.Contains(r.DisplayText, "2031") {
				t.Errorf("Search(%q) shows words of a path: %q", query, r.DisplayText)
			}
		}
	}
	if results := mustSearch(t, s, "tide-3-draft").Results; len(results) != 0 {
		t.Errorf("a hidden document was found by its path: %+v", results)
	}
}

func TestOwnerComesFirst(t *testing.T) {
	t.Parallel()
	pairs := []string{"owner.md", "---\naliases: [KF-PUMP-7]\n---\nSomething else.\n"}
	for i := range 8 {
		pairs = append(pairs, fmt.Sprintf("note%d.md", i), strings.Repeat("KF-PUMP-7 ", 20))
	}
	s := build(t, filepath.Join(t.TempDir(), "index.db"), vault(pairs...))
	got := mustSearch(t, s, "KF-PUMP-7").Results
	if len(got) != 5 || got[0].DocID != "vault/owner.md" || !got[0].ExactIDMatch || got[1].ExactIDMatch {
		t.Errorf("results %+v, want 5 with the owner first", got)
	}
}

// With two places for each, the first owners would leave none for the last.
func TestManyOwners(t *testing.T) {
	t.Parallel()
	var pairs []string
	for _, name := range []string{"A", "B", "C", "D", "E", "F"} {
		pairs = append(pairs, name+".md", fmt.Sprintf("---\naliases: [KF-%s]\n---\n## One\n\nKF-%[1]s\n\n## Two\n\nKF-%[1]s\n", name))
	}
	s := build(t, filepath.Join(t.TempDir(), "index.db"), vault(pairs...))
	for query, want := range map[string]int{
		"KF-A KF-B KF-C":                3,
		"KF-A KF-B KF-C KF-D":           4,
		"KF-A KF-B KF-C KF-D KF-E":      5,
		"KF-A KF-B KF-C KF-D KF-E KF-F": 5,
	} {
		answer := mustSearch(t, s, query)
		answer.Results = slices.DeleteFunc(answer.Results, func(r search.Result) bool { return !r.ExactIDMatch })
		got := documents(answer)
		if len(got) != want || want > 3 && len(answer.Results) != want {
			t.Errorf("Search(%q): %d sections of the owners %q, want %d owners", query, len(answer.Results), got, want)
		}
	}
}

func TestLongDocument(t *testing.T) {
	t.Parallel()
	pairs := []string{"big.md", "---\ntitle: Changelog\naliases: [KF-LOG]\n---\n" + strings.Repeat("## Version\n\nFerry release.\n\n", 1000)}
	for i := range 10 {
		pairs = append(pairs, fmt.Sprintf("note%d.md", i), "A note about the changelog of the ferry that is longer than a release.\n")
	}
	pairs = append(pairs, "second.md", "---\naliases: [KF-LOG]\n---\n# Intro\n\nNothing.\n\n# Second\n\nThis ferry changelog is longer.\n")
	s := build(t, filepath.Join(t.TempDir(), "index.db"), vault(pairs...))

	for _, query := range []string{"changelog", "ferry"} {
		if got := documents(mustSearch(t, s, query)); len(got) != 4 || got[0] != "vault/big.md" {
			t.Errorf("%s: documents %q, want the long one and 3 others", query, got)
		}
	}
	var got []string
	for _, r := range mustSearch(t, s, "KF-LOG changelog ferry").Results {
		if r.ExactIDMatch {
			got = append(got, r.Citation)
		}
	}
	if want := []string{"vault:big.md#version", "vault:big.md#version-2", "vault:second.md#second"}; !slices.Equal(got, want) {
		t.Errorf("sections of the owners %q, want %q", got, want)
	}
}

func TestQueryTerms(t *testing.T) {
	t.Parallel()
	s := build(t, filepath.Join(t.TempDir(), "index.db"), vault("a.md", "pump ADR-0031\n"))
	var query strings.Builder
	for i := range 63 {
		fmt.Fprintf(&query, "zz%d ", i)
	}
	for add, want := range map[string]int{"pump": 1, "zz63 pump": 0, "ADR-0007": 0, "ADR-0031 pump": 1} {
		if got := mustSearch(t, s, query.String()+add).Results; len(got) != want {
			t.Errorf("63 other words and %q: %d results, want %d", add, len(got), want)
		}
	}
	// The second dock takes no place, so the pump is the last of 64 words.
	if got := mustSearch(t, s, strings.TrimPrefix(query.String(), "zz0 ")+"dock dock-pump").Results; len(got) != 1 {
		t.Errorf("a repeated word: %d results, want 1", len(got))
	}
	// The 16 phrases have 32 words more, but those of single words come first.
	var codes strings.Builder
	for i := range 16 {
		fmt.Fprintf(&codes, "%c-dock%c ", 'b'+i, 'b'+i)
	}
	if got := mustSearch(t, s, codes.String()+"pump").Results; len(got) != 1 {
		t.Errorf("a word after 16 codes: %d results, want 1", len(got))
	}
}

func TestQuestionWords(t *testing.T) {
	t.Parallel()
	s := build(t, filepath.Join(t.TempDir(), "index.db"), vault(
		"anchor.md", "Zapasowa kotwica leży w skrzyni.",
		"polish.md", "Jak to na razie. Jak to na złość.",
		"jest.md", "Jest runs.",
		"config.md", "The config file.",
		"go.md", "Go builds.",
		"modules.md", "Modules.",
		"it.md", "IT desk.",
		"apart.md", "state agent guard",
		"exact.md", "The agent state guard.",
	))
	for _, test := range []struct {
		query string
		want  []string // documents, best first
	}{
		{"jak to na kotwica", []string{"anchor"}},
		{"jak na kotwica", []string{"polish", "anchor"}},
		{"jest config", []string{"jest", "config"}},
		{"how do I config jest", []string{"jest", "config"}},
		{"what do I do if the go modules", []string{"modules", "go"}},
		{"go modules", []string{"modules", "go"}},
		{"what is the IT for", []string{"it"}},
		{"jak to na", []string{"polish"}},
		{"agent_state_guard", []string{"exact", "apart"}},
	} {
		var want []string
		for _, name := range test.want {
			want = append(want, "vault/"+name+".md")
		}
		if got := documents(mustSearch(t, s, test.query)); !slices.Equal(got, want) {
			t.Errorf("%s: documents %q, want %q", test.query, got, want)
		}
	}
	// Neither the words that are left out nor the phrase of a code count.
	for _, query := range []string{"jak to na kotwica", "agent_state_guard"} {
		for _, r := range mustSearch(t, s, query).Results {
			if r.Confidence != "high" {
				t.Errorf("%s: %s has confidence %s, want high", query, r.DocID, r.Confidence)
			}
		}
	}
}

// The 59 words of the long document are each in more than 500 sections, in
// sum in more than a question may match. It leaves out the most frequent two.
func TestFrequentWords(t *testing.T) {
	t.Parallel()
	var list []string
	for i := range 57 {
		list = append(list, string([]byte{'b' + byte(i/8), 'p' + byte(i%8)}))
	}
	common := strings.Join(list, " ")
	pairs := []string{
		"big.md", strings.Repeat("# Log\n\n"+common+" gamma delta\n\n", 520),
		"rare.md", "# Lamp\n\nThe rowan lamp.\n",
		"stem.md", "One delto.\n", // It has the stem of delta.
		"two.md", "gamma delta\n",
		"one.md", "delta\n",
	}
	dir := t.TempDir()
	s := build(t, filepath.Join(dir, "one.db"), vault(pairs...))
	results := func(query string) []search.Result {
		results := mustSearch(t, s, query).Results
		for i := range results {
			results[i].Confidence = "" // It counts every word of the question.
		}
		return results
	}
	for query, first := range map[string]string{"delta gamma " + common + " rowan": "vault/rare.md", "delta gamma " + common + " delto": "vault/stem.md"} {
		got, want := results(query), results(strings.TrimPrefix(query, "delta gamma "))
		if len(got) == 0 || got[0].DocID != first || !reflect.DeepEqual(got, want) {
			t.Errorf("results %+v, want %s first and those without the two most frequent words %+v", got, first, want)
		}
	}
	// The hidden document would make the rare word the most frequent one.
	hidden := "---\naudience: board\n---\n" + strings.Repeat("# Log\n\nrowan delto\n\n", 2000)
	other := build(t, filepath.Join(dir, "two.db"), vault(append(pairs, "hidden.md", hidden)...))
	for _, query := range []string{"delta gamma " + common + " rowan", "delta gamma " + common + " delto", "rowan"} {
		if got, want := mustSearch(t, other, query), mustSearch(t, s, query); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: a hidden document changes the answer to\n%+v, want\n%+v", query, got, want)
		}
	}
}

// Each of the three words is in more than a third of what a question may match.
func TestThreeWordsAlwaysCount(t *testing.T) {
	t.Parallel()
	s := build(t, filepath.Join(t.TempDir(), "index.db"), vault(
		"big.md", strings.Repeat("# Log\n\nberth deck mast\n\n", 10_100), "one.md", "mast\n"))
	if got := documents(mustSearch(t, s, "berth deck mast")); !slices.Contains(got, "vault/one.md") {
		t.Errorf("documents %q, want the one with only the most frequent word", got)
	}
}

func TestHostileQueries(t *testing.T) {
	t.Parallel()
	s := build(t, filepath.Join(t.TempDir(), "index.db"), vault("a.md", "# Pump\n\nChange the pump near the berth.\n"))
	for _, query := range []string{
		`pump"`, `"pump`, `pump*`, `pump OR (`, `pump AND NOT`, `NEAR(pump berth, 2)`, `{head_words} : pump`, `text_words:pump`,
		`^pump + `, "pump\x00", "'; DROP TABLE sections; -- pump", `\"pump\"`, "pump " + strings.Repeat("1-", 2000), "pump %_",
		"pump " + strings.Repeat("a b2 ", 800),
	} {
		if got := documents(mustSearch(t, s, query)); !slices.Equal(got, []string{"vault/a.md"}) {
			t.Errorf("%.40q: %q, want the document", query, got)
		}
	}
	for _, query := range []string{strings.Repeat(`"(*^:{}-+`, 455), strings.Repeat("(", 4096), "\x00", "*", "zzyzxqv", "head_words", "OR"} {
		if got := mustSearch(t, s, query).Results; len(got) > 0 {
			t.Errorf("%.40q: %+v, want nothing", query, got)
		}
	}
	for _, query := range []string{"", " \t\n", strings.Repeat("a", 4097), "pump \xff"} {
		if _, err := s.Search(t.Context(), query); !errors.Is(err, search.ErrQuery) {
			t.Errorf("%.40q: error %v, want ErrQuery", query, err)
		}
	}
}

// A checkout can put a link into the path of the index while a server runs. The
// link leads to an index that passes all other checks.
func TestLinkAfterTheStart(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	move := func(from, to string) {
		t.Helper()
		if err := os.Rename(filepath.Join(root, from), filepath.Join(root, to)); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{"repository/.git", "repository/cache", "other"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	build(t, filepath.Join(root, "other", "index.db"), vault("a.md", "# Pump\n\nold secret\n"))
	s := build(t, filepath.Join(root, "repository", "cache", "index.db"), vault("a.md", "# Pump\n\nnew\n"))
	for _, test := range []struct{ path, target string }{
		{"repository/cache/index.db", "other/index.db"},
		{"repository/cache", "other"},
	} {
		if got := mustSearch(t, s, "pump").Results; len(got) != 1 {
			t.Fatalf("before the link to %s: %+v", test.target, got)
		}
		move(test.path, "kept")
		if err := os.Symlink(filepath.Join(root, test.target), filepath.Join(root, test.path)); err != nil {
			t.Fatal(err)
		}
		if answer, err := s.Search(t.Context(), "pump"); !errors.Is(err, index.ErrNotReady) {
			t.Errorf("%s is a link: answer %+v, error %v, want ErrNotReady", test.path, answer, err)
		}
		if err := os.Remove(filepath.Join(root, test.path)); err != nil {
			t.Fatal(err)
		}
		move("kept", test.path)
	}
}

func TestIndexErrors(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "index.db")
	s := build(t, path, vault("a.md", "# Pump\n\npump\n"))
	if _, err := search.New(path, "two", newPolicy(t)).Search(t.Context(), "pump"); !errors.Is(err, index.ErrNotReady) {
		t.Errorf("other configuration: error %v, want ErrNotReady", err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Search(canceled, "pump"); !errors.Is(err, context.Canceled) || errors.Is(err, index.ErrNotReady) {
		t.Errorf("canceled: error %v, want only context.Canceled", err)
	}
	// The policy decides again, also when the index holds the document.
	closed, err := policy.New(policy.Config{Status: policy.Filter{Required: true}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustSearch(t, search.New(path, fingerprint, policy.Rules{"vault": closed}), "pump").Results; len(got) > 0 {
		t.Errorf("a stricter policy shows %+v", got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Search(t.Context(), "pump"); !errors.Is(err, index.ErrNotReady) {
		t.Errorf("missing index: error %v, want ErrNotReady", err)
	}
}

func TestSnippet(t *testing.T) {
	t.Parallel()
	filler := strings.Repeat("Żółta łódź płynie wzdłuż nabrzeża. ", 40)
	s := build(t, filepath.Join(t.TempDir(), "index.db"), vault(
		"near.md", "kotwica "+filler+"Tutaj\n\n\tlatarnia i   kotwica stoją.\n"+filler+" latarnia",
		"word.md", strings.Repeat("ż", 500)+" boja",
		"long.md", "boja"+strings.Repeat("-ąę", 300),
		"end.md", strings.Repeat("krótkie słowa ", 20)+strings.Repeat("x", 180)+"-kadłub-"+strings.Repeat("y", 360),
		"start.md", strings.Repeat("x", 360)+"-kadłub-"+strings.Repeat("y", 180)+strings.Repeat(" krótkie słowa", 20),
		"full.md", "Zero słów. alfa yyyy "+strings.Repeat("filler ", 55)+"omega, i "+filler,
		"code.md", "# Kod KF-7\n\n"+filler+" kf inne 7 "+filler+"Kod KF-7 działa. "+filler,
	))

	got := mustSearch(t, s, "latarnia kotwica").Results[0].DisplayText
	if !strings.Contains(got, "nabrzeża. Tutaj latarnia i kotwica stoją. Żółta") || utf8.RuneCountInString(got) < 380 {
		t.Errorf("snippet %q does not show both words with the text around them", got)
	}
	for _, word := range strings.Fields(got) {
		if !strings.Contains(" "+filler+"Tutaj latarnia i kotwica stoją. ", " "+word+" ") {
			t.Errorf("snippet %q has a part of a word: %q", got, word)
		}
	}
	if got := mustSearch(t, s, "KF-7").Results[0].DisplayText; !strings.Contains(got, "Kod KF-7 działa.") {
		t.Errorf("snippet %q does not show the code", got)
	}
	for query, want := range map[string]int{"boja": 2, "kadłub": 2, "alfa omega": 1} {
		results := mustSearch(t, s, query).Results
		if len(results) != want {
			t.Errorf("%s: %d results, want %d", query, len(results), want)
		}
		for _, r := range results {
			for _, word := range strings.Fields(query) {
				if !strings.Contains(r.DisplayText, word) {
					t.Errorf("%s: snippet %q does not show %s", r.DocID, r.DisplayText, word)
				}
			}
		}
	}
}

func TestReleasedText(t *testing.T) {
	t.Parallel()
	filler := strings.Repeat("word ", 100)
	s := build(t, filepath.Join(t.TempDir(), "index.db"), vault(
		"script.md", "Berth one.\n\n<script>\nalert(1)\n</script>\n\nAfter.\n",
		"far.md", "Berth two. "+filler+"<img src=x onerror=alert(1)>",
		"quoted.md", filler+"<a title=\"berth <img onerror=1 src=x>\">three</a> "+filler,
		"space.md", "Berth <a\u00a0onclick=1> four.",
		"heading.md", "# \\<img onerror=1 src=x\n\n## Berth\n",
	))
	// An index of its own: one answer has no place for all of these documents.
	plain := build(t, filepath.Join(t.TempDir(), "index.db"), vault("plain.md", "# Berth\n", "tagged.md", "# \\<img onerror=1 src=x>\n\n## Berth\n"))
	rules := newPolicy(t)
	flags, headings := map[string][]string{}, map[string][]string{}
	for _, r := range append(mustSearch(t, s, "berth").Results, mustSearch(t, plain, "berth").Results...) {
		flags[r.DocID], headings[r.DocID] = r.SecurityFlags, r.Hierarchy
		for _, text := range append([]string{r.DisplayText}, r.Hierarchy...) {
			released, err := rules["vault"].Release(policy.Metadata{}, false, text)
			if err != nil || released.Text() != text {
				t.Errorf("%s: %q still has active HTML", r.DocID, text)
			}
		}
		if r.DocID == "vault/script.md" && r.DisplayText != "Berth one. &lt;script> alert(1) </script> After." {
			t.Errorf("display_text %q", r.DisplayText)
		}
		if r.DocID == "vault/plain.md" && r.DisplayText != "Berth" {
			t.Errorf("a section without text shows %q, want its heading", r.DisplayText)
		}
	}
	html := []string{"html_sanitized"}
	want := map[string][]string{
		"vault/script.md": html, "vault/far.md": html, "vault/quoted.md": html, "vault/tagged.md": html,
		"vault/heading.md": {}, "vault/space.md": {}, "vault/plain.md": {},
	}
	if !reflect.DeepEqual(flags, want) {
		t.Errorf("flags %v, want %v", flags, want)
	}
	// Each heading is cleaned alone. Only a join would make a tag of the first one.
	for id, want := range map[string]string{"vault/heading.md": "<img onerror=1 src=x", "vault/tagged.md": "&lt;img onerror=1 src=x>"} {
		if got := headings[id]; !slices.Equal(got, []string{want, "Berth"}) {
			t.Errorf("%s: hierarchy %q", id, got)
		}
	}
}

func TestSearchDuringReplacement(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "index.db")
	corpora := []index.Source{
		vault("a.md", "# Pump\n\nChange the pump.\n", "b.md", "# Berth\n\nThe pump of the berth.\n"),
		vault("c.md", "# Pump\n\nDo not change the pump.\n", "b.md", "# Berth\n\nNo pump at this berth.\n"),
	}
	s := build(t, path, corpora[1])
	other := mustSearch(t, s, "change the pump")
	want := mustSearch(t, build(t, path, corpora[0]), "change the pump")
	if len(want.Results) != 2 || len(other.Results) != 2 || reflect.DeepEqual(want, other) {
		t.Fatalf("the answers are not different: %+v and %+v", want, other)
	}

	done := make(chan struct{})
	var readers sync.WaitGroup
	for range 10 {
		readers.Go(func() {
			for {
				got, err := s.Search(t.Context(), "change the pump")
				if err != nil || !reflect.DeepEqual(got, want) && !reflect.DeepEqual(got, other) {
					t.Errorf("Search() = %+v, %v, want %+v or %+v", got, err, want, other)
					return
				}
				select {
				case <-done:
					return
				default:
				}
			}
		})
	}
	for i := range 20 {
		if _, err := index.Build(t.Context(), path, fingerprint, time.Now(), newPolicy(t), corpora[1-i%2:2-i%2]); err != nil {
			t.Errorf("Build() error = %v", err)
		}
	}
	close(done)
	readers.Wait()
}
