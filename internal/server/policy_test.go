package server_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mikomiel/knowledge-guard/internal/index"
	"github.com/mikomiel/knowledge-guard/internal/policy"
	"github.com/mikomiel/knowledge-guard/internal/read"
	"github.com/mikomiel/knowledge-guard/internal/search"
	"github.com/mikomiel/knowledge-guard/internal/source"
)

// scanner blocks, flags or fails by a word in the text.
type scanner struct{}

func (scanner) Scan(_ context.Context, d policy.Document) (policy.Verdict, error) {
	switch {
	case strings.Contains(d.Text, "scan-block"):
		return policy.VerdictBlock, nil
	case strings.Contains(d.Text, "scan-flag"):
		return policy.VerdictFlag, nil
	case strings.Contains(d.Text, "scan-unknown"):
		return 0, nil
	case strings.Contains(d.Text, "scan-fail"):
		return policy.VerdictPass, errors.New("the scanner is away")
	}
	return policy.VerdictPass, nil
}

// secret is a document that no answer may show. Each text that belongs to it has
// its name, and it shares other words, an alias and an id with visible documents.
type secret struct{ name, field, body string }

func (s secret) file() source.File {
	return source.File{Path: "secret/" + s.name + ".md", Text: []byte("---\nid: id." + s.name +
		"\naliases: [alias-" + s.name + ", Tides]\n" + s.field + "\n---\n# Title " + s.name + "\n\nTide table " + s.name +
		" harbour\n\n## Part " + s.name + "\n\n" + s.body + " ^block-" + s.name + "\n")}
}

// calls returns the calls that ask for the document, for each tool of the server.
func (s secret) calls() map[string][]any {
	get := []any{}
	for _, name := range []string{
		"id." + s.name, "secret/" + s.name + ".md", "vault:secret/" + s.name + ".md", "vault:secret/" + s.name + ".md#part-" + s.name,
		"[[" + s.name + "]]", "[[secret/" + s.name + "]]", "[[alias-" + s.name + "]]", "[[" + s.name + "#Part " + s.name + "]]", "[[" + s.name + "#^block-" + s.name + "]]",
	} {
		get = append(get, map[string]any{"document": name})
		for _, mode := range []string{"full", "outline", "summary"} {
			get = append(get, map[string]any{"document": name, "mode": mode})
		}
		get = append(get,
			map[string]any{"document": name, "mode": "section", "section": "part-" + s.name},
			map[string]any{"document": name, "mode": "section", "section": "none"},
			map[string]any{"document": name, "offset": 5})
	}
	// Names that the document shares with a visible one.
	get = append(get, map[string]any{"document": "doc.tides"}, map[string]any{"document": "[[Tides]]"})
	find := []any{map[string]any{"query": "doc.tides"}, map[string]any{"query": "Tides"}, map[string]any{"query": "tide table harbour"}}
	for _, query := range []string{s.name, "id." + s.name, "alias-" + s.name, "Title " + s.name, "Part " + s.name, "secret/" + s.name + ".md", "tide table harbour " + s.name} {
		find = append(find, map[string]any{"query": query})
	}
	return map[string][]any{"search_knowledge": find, "get_document": get, "list_collections": {nil}, "index_status": {nil}}
}

// ask makes all calls and returns each answer by its tool and arguments. It fails
// for a tool of the server without a call, so a new tool needs one in secret.calls.
func ask(t *testing.T, build, rules policy.Rules, vault, office []source.File, secrets []secret) (map[string]string, index.Report) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "index.db")
	files := func(name string, list []source.File) index.Source {
		return index.Source{Name: name, Files: func(yield func(source.File, error) bool) {
			for _, file := range list {
				if !yield(file, nil) {
					return
				}
			}
		}}
	}
	sources := []index.Source{files("vault", vault)}
	if office != nil {
		sources = append(sources, files("office", office))
	}
	report, err := index.Build(t.Context(), path, "one", time.Unix(1_700_000_000, 0), build, sources)
	if err != nil {
		t.Fatal(err)
	}
	reader := read.New(path, "one", rules)
	client, _ := connectAll(t, search.New(path, "one", rules).Search, reader.Read, reader.Collections, reader.Status)
	list, err := client.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	answers := map[string]string{}
	for _, s := range secrets {
		calls := s.calls()
		for _, tool := range list.Tools {
			if len(calls[tool.Name]) == 0 {
				t.Fatalf("no call for the tool %s", tool.Name)
			}
			for _, arguments := range calls[tool.Name] {
				key, err := json.Marshal(arguments, json.Deterministic(true))
				if err != nil {
					t.Fatal(err)
				}
				result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: tool.Name, Arguments: arguments})
				if err != nil {
					t.Fatal(err)
				}
				answer, err := json.Marshal(result, json.Deterministic(true))
				if err != nil {
					t.Fatal(err)
				}
				answers[tool.Name+" "+string(key)] = string(answer)
			}
		}
	}
	return answers, report
}

// Every answer about a hidden document must be equal to the answer of an index
// that never had it. Only the flag index_incomplete may tell of an unreadable
// document, so the other index then has one too.
func TestHiddenDocumentsChangeNoAnswer(t *testing.T) {
	t.Parallel()
	byPolicy := []secret{
		{"board", "audience: [crew, board]", ""},
		{"draft", "status: draft", ""},
		{"private", "sensitivity: private", ""},
		{"foreign", "source_class: foreign", ""},
		{"blocked", "", "scan-block"},
	}
	unreadable := []secret{
		{"broken", "title: \"no end", ""},
		{"failed", "", "scan-fail"},
		{"unknown", "", "scan-unknown"},
		{"encoding", "", "\xff"},
	}
	visible := []source.File{
		{Path: "tides.md", Text: []byte("---\nid: doc.tides\naliases: [Tides]\naudience: crew\nstatus: active\n---\n# Tides\n\nTide table harbour\n\n## Part tides\n\nHigh water\n")},
		{Path: "flag.md", Text: []byte("# Flagged\n\nscan-flag buoy\n")},
	}
	files := func(first []source.File, secrets []secret) []source.File {
		list := slices.Clone(first)
		for _, s := range secrets {
			list = append(list, s.file())
		}
		// The visible documents come last, so a hidden one could take their names.
		return append(list, visible...)
	}
	rule := func(vault, office policy.Config, scan policy.Scanner) policy.Rules {
		rules := policy.Rules{}
		for name, config := range map[string]policy.Config{"vault": vault, "office": office} {
			p, err := policy.New(config, scan)
			if err != nil {
				t.Fatal(err)
			}
			rules[name] = p
		}
		return rules
	}
	allow := func(audience ...string) policy.Config {
		return policy.Config{
			AllowAudiences: audience, Status: policy.Filter{Allow: []string{"active", "draft"}},
			Sensitivity: policy.Filter{Allow: []string{"private"}}, SourceClass: policy.Filter{Allow: []string{"foreign"}},
		}
	}
	// The policy of each source allows what the policy of the other source hides.
	strict := rule(policy.Config{AllowAudiences: []string{"crew"}, Status: policy.Filter{Allow: []string{"active"}}}, allow("board"), scanner{})
	office := []source.File{secret{"office", "audience: crew", ""}.file()}
	sameID := source.File{Path: "a.md", Text: []byte("---\nid: doc.tides\naudience: board\n---\nTide secret\n")}

	for _, tc := range []struct {
		name          string
		secrets       []secret
		first, other  []source.File
		hidden, wrong int
	}{
		{"hidden", byPolicy, []source.File{sameID}, nil, len(byPolicy) + 2, 0},
		{"unreadable", unreadable, []source.File{{Path: "secret/large.md", Problem: "too large"}}, []source.File{{Path: "x.md", Problem: "too large"}}, 1, len(unreadable) + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, report := ask(t, strict, strict, files(tc.first, tc.secrets), office, tc.secrets)
			hidden := 0
			for _, count := range report.Hidden {
				hidden += count
			}
			if hidden != tc.hidden || len(report.Skipped) != tc.wrong || report.Documents != len(visible) {
				t.Fatalf("%d hidden, %d skipped, %d in the index, want %d, %d, %d", hidden, len(report.Skipped), report.Documents, tc.hidden, tc.wrong, len(visible))
			}
			want, _ := ask(t, strict, strict, files(tc.other, nil), nil, tc.secrets)
			for call, answer := range got {
				if answer != want[call] {
					t.Errorf("%s:\n got %s\nwant %s", call, answer, want[call])
				}
			}
			status, incomplete := got["index_status null"], tc.wrong > 0
			if !strings.Contains(status, fmt.Sprintf(`"index_incomplete":%t`, incomplete)) {
				t.Errorf("index_incomplete is not %t in %s", incomplete, status)
			}
		})
	}

	wide := rule(allow("crew", "board"), allow("crew", "board"), nil)
	// The index holds the documents, so only the policy of the reader hides them.
	t.Run("in the index", func(t *testing.T) {
		t.Parallel()
		secrets := byPolicy[:4]
		got, report := ask(t, wide, strict, files(nil, secrets), office, secrets)
		if want := len(visible) + len(secrets) + 1; report.Documents != want {
			t.Fatalf("%d documents in the index, want %d", report.Documents, want)
		}
		want, _ := ask(t, strict, strict, files(nil, nil), nil, secrets)
		for call, answer := range got {
			if strings.HasPrefix(call, "search") {
				// The ranking counts every document of the index. A search refuses the index
				// of another policy, so this is only about the documents in the results.
				if strings.Contains(answer, "vault:secret/") || strings.Contains(answer, "office:") {
					t.Errorf("%s: a hidden document in %s", call, answer)
				}
			} else if answer != want[call] {
				t.Errorf("%s:\n got %s\nwant %s", call, answer, want[call])
			}
		}
	})

	// The same calls do find the documents when the policy allows them.
	t.Run("allowed", func(t *testing.T) {
		t.Parallel()
		got, _ := ask(t, wide, wide, files(nil, byPolicy), office, byPolicy)
		for call, answer := range got {
			// These calls are wrong for a visible document too: a bare path is no name.
			wrong := strings.Contains(call, `"offset"`) || strings.Contains(call, `"none"`) || strings.HasPrefix(call, `get_document {"document":"secret/`)
			if !wrong && (strings.Contains(answer, `"isError":true`) || strings.Contains(answer, `\"results\":[]`)) {
				t.Errorf("%s: %s", call, answer)
			}
		}
		if answer := got["list_collections null"]; !strings.Contains(answer, "office") {
			t.Errorf("no source office in %s", answer)
		}
	})
}

func TestFlaggedDocument(t *testing.T) {
	t.Parallel()
	p, err := policy.New(policy.Config{}, scanner{})
	if err != nil {
		t.Fatal(err)
	}
	rules := policy.Rules{"vault": p, "office": p}
	flagged := []source.File{{Path: "flag.md", Text: []byte("---\nid: id.flag\naliases: [alias-flag]\n---\n# Title flag\n\nflag\n\n## Part flag\n\nscan-flag ^block-flag\n")}}
	got, _ := ask(t, rules, rules, flagged, nil, []secret{{name: "flag"}})
	found := 0
	for call, answer := range got {
		if strings.Contains(answer, "vault:flag.md") {
			found++
			if !strings.Contains(answer, policy.FlagScanFlagged) {
				t.Errorf("%s: no flag in %s", call, answer)
			}
		}
	}
	if found < 10 {
		t.Errorf("only %d answers show the document", found)
	}
}
