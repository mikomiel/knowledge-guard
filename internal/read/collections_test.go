package read_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mikomiel/knowledge-guard/internal/index"
	"github.com/mikomiel/knowledge-guard/internal/policy"
	"github.com/mikomiel/knowledge-guard/internal/read"
	"github.com/mikomiel/knowledge-guard/internal/source"
)

// texts makes a source without a limit for a change. A file has the number of its text as its name.
func texts(name string, list ...string) index.Source {
	return index.Source{Name: name, Files: func(yield func(source.File, error) bool) {
		for i, text := range list {
			if !yield(source.File{Path: fmt.Sprintf("%d.md", i), Text: []byte(text)}, nil) {
				return
			}
		}
	}}
}

func audiences(t *testing.T, allowed ...string) *policy.Policy {
	t.Helper()
	p, err := policy.New(policy.Config{AllowAudiences: allowed}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func collections(t *testing.T, path string, rules policy.Rules) read.Collections {
	t.Helper()
	answer, err := read.New(path, fingerprint, rules).Collections(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return answer
}

// The index was built with wider rules, so only the decision at the time of the
// question can hide a document.
func TestCollections(t *testing.T) {
	t.Parallel()
	const open, crew, board = "a\n", "---\naudience: crew\n---\na\n", "---\naudience: board\n---\na\n"
	path := filepath.Join(t.TempDir(), "index.db")
	wide, none, onlyCrew := audiences(t, "crew", "board"), audiences(t), audiences(t, "crew")
	_, err := index.Build(t.Context(), path, fingerprint, time.Now(), policy.Rules{"vault": wide, "book": wide, "office": wide},
		[]index.Source{texts("vault", open, crew, open, board), texts("book", crew, crew), texts("office", crew, crew)})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name  string
		rules policy.Rules
		want  []read.Collection
	}{
		{"all", policy.Rules{"vault": wide, "book": wide, "office": wide}, []read.Collection{{"book", 2}, {"office", 2}, {"vault", 4}}},
		{"another policy for each source", policy.Rules{"vault": none, "book": onlyCrew, "office": none}, []read.Collection{{"book", 2}, {"vault", 2}}},
		{"the other way round", policy.Rules{"vault": onlyCrew, "book": none, "office": onlyCrew}, []read.Collection{{"office", 2}, {"vault", 3}}},
		{"no rules", nil, []read.Collection{}},
	} {
		if got, want := collections(t, path, test.rules), (read.Collections{Collections: test.want}); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", test.name, got, want)
		}
	}
}

// The numbers of the drift guard count withheld documents. They must stay secret.
func TestCollectionsOfABlockedSource(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "index.db")
	rules := policy.Rules{"vault": audiences(t), "gone": audiences(t)}
	build := func(sources ...index.Source) index.Report {
		report, err := index.Build(t.Context(), path, fingerprint, time.Now(), rules, sources)
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	build(texts("vault", "a", "a", "a"), texts("gone", "a"))
	report := build(texts("vault", "a", "a", "a", "a", "a"), texts("gone"))
	if want := []index.Change{{Source: "vault", Before: 3, Now: 5, Indexed: 3}, {Source: "gone", Before: 1}}; !reflect.DeepEqual(report.Blocked, want) {
		t.Fatalf("blocked %+v, want %+v", report.Blocked, want)
	}
	want := read.Collections{IndexIncomplete: true, Collections: []read.Collection{{"vault", 3}}}
	if got := collections(t, path, rules); !reflect.DeepEqual(got, want) {
		t.Errorf("growth: %+v, want %+v", got, want)
	}
	// Now the last accepted number is 3, and 2 of 4 documents have an old path.
	vault := texts("vault", "a", "a", "---\naudience: crew\n---\n", "a", "a")
	if report = build(vault, texts("gone")); report.Blocked[0] != (index.Change{Source: "vault", Before: 3, Now: 4, Indexed: 2}) {
		t.Fatalf("blocked %+v", report.Blocked)
	}
	want.Collections[0].Documents = 2
	if got := collections(t, path, rules); !reflect.DeepEqual(got, want) {
		t.Errorf("fewer documents: %+v, want %+v", got, want)
	}
	if status, err := read.New(path, fingerprint, rules).Status(t.Context()); err != nil || !status.IndexIncomplete {
		t.Errorf("status %+v, %v, want an incomplete index", status, err)
	}
}

func TestStatus(t *testing.T) {
	t.Parallel()
	start := time.Now().Truncate(time.Second)
	r, path := build(t, "", "a.md", "a\n")
	status, err := r.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339, status.BuiltAt)
	if err != nil || !strings.HasSuffix(status.BuiltAt, "Z") || at.Before(start) || at.After(time.Now()) || status.IndexIncomplete {
		t.Errorf("status = %+v, %v", status, err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Status(t.Context()); !errors.Is(err, index.ErrNotReady) {
		t.Errorf("status without an index: %v", err)
	}
	if _, err := r.Collections(t.Context()); !errors.Is(err, index.ErrNotReady) {
		t.Errorf("collections without an index: %v", err)
	}
}
