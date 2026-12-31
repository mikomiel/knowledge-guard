package read_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mikomiel/lorecite/internal/doc"
	"github.com/mikomiel/lorecite/internal/index"
	"github.com/mikomiel/lorecite/internal/policy"
	"github.com/mikomiel/lorecite/internal/read"
)

func TestWikilink(t *testing.T) {
	t.Parallel()
	// The index holds these documents, and only the policy of the reader hides them.
	hidden := func(id string) string {
		return "---\nid: '" + id + "'\nstatus: active\naliases: [Pay list, Twin]\n---\n# Pay\n\nx ^p1\n"
	}
	_, path := build(t, "",
		"hr/Night rota.md", hidden("[[Night rota]]"),
		"ops/Night rota.md", "---\nid: rota.night\naliases: [Roster, Twin, Same]\n---\nFirst ^top\n\n# Plan\n\n## Berth: one\n\nPara ^b-1\n\n# Other\n\n## Berth: one\n\nEnd 2^9\n\n^t2\n",
		"a/Same.md", "a\n", "b/Same.md", "b\n", "c/one.md", "---\naliases: [Both]\n---\n", "c/two.md", "---\naliases: [Both]\n---\n",
		".md", "", "Łódź.md", "l\n", "Z\u0301.md", "z\n", "old.md", "# A\r\rx ^cr \r\r# B\r", "literal.md", "---\nid: '[[Roster#None]]'\n---\n",
		"people/Salary.md", hidden("salary"), "Root.MD", "r\n", "crew/Root.md", "c\n",
		"Langs.md", "# C\n\n# C++\n\n# !!!\n\n# Section\n\n## D\n\n## D!\n\n# Tail ^h1\n",
		"levels.md", "# Go:\n\n## C\n\n## C++\n\n# Go\n\n## C#\n",
		"signs.md", "# 🌙\n\n## Night: shift\n\n# 🚀\n\n## Night: shift\n",
	)
	strict, err := policy.New(policy.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := read.New(path, fingerprint, policy.Rules{"vault": strict})
	for link, want := range map[string]string{
		"[[Night rota]]":                 "vault:ops/Night rota.md",
		"![[night rota.md|300]]":         "vault:ops/Night rota.md",
		"[[ops/Night rota]]":             "vault:ops/Night rota.md",
		"[[rota.night]]":                 "vault:ops/Night rota.md",
		"[[Roster]]":                     "vault:ops/Night rota.md",
		"[[Twin]]":                       "vault:ops/Night rota.md",
		"[[Night rota\\|text]]":          "vault:ops/Night rota.md",
		"[[Night rota#]]":                "vault:ops/Night rota.md",
		"[[Night rota#Berth: one|x]]":    "vault:ops/Night rota.md#berth-one",
		"[[Night rota#Other#Berth one]]": "vault:ops/Night rota.md#berth-one-2",
		"[[Night rota#^b-1]]":            "vault:ops/Night rota.md#berth-one",
		"[[Night rota#^t2]]":             "vault:ops/Night rota.md#berth-one-2",
		"[[old#^cr]]":                    "vault:old.md#a",
		" [[ Night rota # Plan ]] ":      "vault:ops/Night rota.md#plan",
		"[[Night rota# ^b-1 ]]":          "vault:ops/Night rota.md#berth-one",
		"[[Langs#c++]]":                  "vault:Langs.md#c-2", // The equal heading comes before the equal locator.
		"[[Langs#Section]]":              "vault:Langs.md#section-2",
		"[[Langs#!!!]]":                  "vault:Langs.md#section",
		"[[Langs#Section?]]":             "vault:Langs.md#section-2",
		"[[signs#🚀#Night shift]]":        "vault:signs.md#night-shift-2",
		"[[Langs#Section # D!]]":         "vault:Langs.md#d-2",
		"[[łódź]]":                       "vault:Łódź.md",
		"[[Ź]]":                          "vault:Z\u0301.md",
		"[[levels#Go#C++]]":              "vault:levels.md#c-2",
		"[[levels#Go#C?]]":               "vault:levels.md#c-3",
		"[[Langs#C?]]":                   "vault:Langs.md#c",
		"[[Langs#^h1]]":                  "vault:Langs.md#tail-h1",
		"[[/Root]]":                      "vault:Root.MD",
		"[[/crew/Root.md]]":              "vault:crew/Root.md",
		"[[a/Same]]":                     "vault:a/Same.md",
		"[[Ło\u0301dź]]":                 "vault:Łódź.md",
		"[[Roster#None]]":                "vault:literal.md", // A doc_id comes first.
	} {
		if got, err := r.Read(t.Context(), read.Request{Document: link}); err != nil || got.Citation != want {
			t.Errorf("%s: citation %q, error %v, want %q", link, got.Citation, err, want)
		}
	}
	for link, want := range map[string]error{
		"[[Same]]": read.ErrLink, "[[Root]]": read.ErrLink, "[[/Same]]": policy.ErrNotFound, "[[Both]]": read.ErrLink, "[[Night rota#None]]": read.ErrSection, "[[Night rota#^b]]": read.ErrSection,
		"[[Night rota#^9]]": read.ErrSection, "[[Langs#🚀]]": read.ErrSection, "[[Langs#Section#🚀]]": read.ErrSection,
		"[[Salary]]": policy.ErrNotFound, "[[Pay list]]": policy.ErrNotFound, "[[Salary#Pay]]": policy.ErrNotFound,
		"[[Salary#None]]": policy.ErrNotFound, "[[Salary#^p1]]": policy.ErrNotFound, "[[people/Salary]]": policy.ErrNotFound,
		"[[None]]": policy.ErrNotFound, "[[rota]]": policy.ErrNotFound, "[[#Plan]]": policy.ErrNotFound,
		"[[]]": policy.ErrNotFound, "[[Night rota|a]] [[b]]": policy.ErrNotFound, "Night rota": policy.ErrNotFound,
	} {
		if _, err := r.Read(t.Context(), read.Request{Document: link}); err != want {
			t.Errorf("%s: error %v, want %v", link, err, want)
		}
	}
	for request, want := range map[read.Request][2]string{
		{Document: "[[Night rota#^top]]"}:                   {"full", ""},
		{Document: "[[Night rota#^b-1]]", Section: "other"}: {"section", "#other"},
		{Document: "[[Night rota#Other]]", Mode: "section"}: {"section", "#other"},
		{Document: "[[Night rota#None]]", Mode: "summary"}:  {"summary", ""},
	} {
		if got := mustRead(t, r, request); got.Mode != want[0] || got.Citation != "vault:ops/Night rota.md"+want[1] {
			t.Errorf("%+v: mode %s of %s, want %q", request, got.Mode, got.Citation, want)
		}
	}
	if _, err := r.Read(t.Context(), read.Request{Document: "[[Night rota#^top]]", Mode: "section"}); !errors.Is(err, read.ErrRequest) {
		t.Errorf("a block before the first heading in the mode section: error %v, want %v", err, read.ErrRequest)
	}
}

// The reader is stricter than the build, for one source only.
func TestWikilinkUsesThePolicyOfTheSource(t *testing.T) {
	t.Parallel()
	const crew = "---\naudience: crew\n---\na\n"
	path := filepath.Join(t.TempDir(), "index.db")
	none, onlyCrew := audiences(t), audiences(t, "crew")
	if _, err := index.Build(t.Context(), path, fingerprint, time.Now(), policy.Rules{"vault": onlyCrew, "book": onlyCrew},
		[]index.Source{texts("vault", crew), texts("book", crew)}); err != nil {
		t.Fatal(err)
	}
	r := read.New(path, fingerprint, policy.Rules{"vault": onlyCrew, "book": none})
	if got := mustRead(t, r, read.Request{Document: "[[0]]"}); got.Citation != "vault:0.md" {
		t.Errorf("citation %q, want the visible document", got.Citation)
	}
	if _, err := r.Read(t.Context(), read.Request{Document: "[[0#None]]"}); err != read.ErrSection {
		t.Errorf("error %v, want %v", err, read.ErrSection)
	}
}

// The hierarchy has only the start of a long heading, but a link has all of it.
func TestWikilinkToALongHeading(t *testing.T) {
	t.Parallel()
	long, signs := strings.Repeat("Tide ", 300), strings.Repeat("🌙", 1100)
	r, _ := build(t, "", "a.md", "# "+long+"one\n\n## Part\n\n# "+long+"two: x\n\n## Part\n\n# "+long+"two: x\n\n## End\n\n# "+signs+"\n\n"+
		"# "+signs+"☀\n\n# "+long+"three hundred\n\n# "+long+"C\n\n# "+long+"C++\n\n# C "+long+"\n\n# C++ "+long+"\n\n"+
		"# ["+long+"four][r]\n\n[r]: https://example.com\n")
	one, two := doc.Locator(long+"one"), doc.Locator(long+"two: x")
	for link, want := range map[string]string{
		long + "one":               one,
		long + "TWO: x":            two,
		long + "two x":             two,
		long + "two: x#Part":       "part-2",
		long + "two: x#End":        "end",
		signs:                      "section",
		signs + "☀":                "section-2",
		long + "C":                 doc.Locator(long + "C"),
		long + "C++":               doc.Locator(long+"C") + "-2",
		"C " + long:                doc.Locator("C " + long),
		"C++ " + long:              doc.Locator("C "+long) + "-2",
		long + "four":              doc.Locator(long + "four"), // The address stands at another place.
		long[:997] + "...":         one,                        // The cut headings are equal, so the first one counts.
		long + "one#Part#None":     "",
		long + "one#" + long + "x": "",
		long + "three":             "", // This is only the start of a heading.
	} {
		got, err := r.Read(t.Context(), read.Request{Document: "[[a#" + link + "]]"})
		if want == "" {
			if err != read.ErrSection {
				t.Errorf("...%s: error %v, want %v", link[len(link)-10:], err, read.ErrSection)
			}
		} else if err != nil || got.Citation != "vault:a.md#"+want {
			t.Errorf("...%s: %d bytes of a citation, error %v, want #...%s", link[len(link)-10:], len(got.Citation), err, want[max(0, len(want)-10):])
		}
	}
}

// The work for a link must not be its length times the number of sections.
func TestLongWikilink(t *testing.T) {
	t.Parallel()
	r, _ := build(t, "", "big.md", strings.Repeat("# a\n\n", 2000))
	start := time.Now()
	if _, err := r.Read(t.Context(), read.Request{Document: "[[big#" + strings.Repeat("a-", 150_000) + "]]"}); err != read.ErrSection {
		t.Errorf("error %v, want %v", err, read.ErrSection)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("a long link took %v", took)
	}
}
