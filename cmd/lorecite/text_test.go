package main

import (
	"encoding/json/v2"
	"runtime"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/mikomiel/lorecite/internal/read"
	"github.com/mikomiel/lorecite/internal/search"
)

func TestPlain(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ text, want string }{
		{"a\r\nb\rc\td\n", "a\nb\nc\td\n"},
		{"\x1b[2J\a\x00\x7f", "\ufffd[2J\ufffd\ufffd\ufffd"},
		{"a\u009bb\x9bc", "a\ufffdb\ufffdc"},
		{"\u202ea\u2066b\u2028", "\ufffda\ufffdb\ufffd"},
		{"\U0001F469\u200d\U0001F680 zażółć שלום", "\U0001F469\u200d\U0001F680 zażółć שלום"},
		{"<script\u2028x>", "<script\ufffdx>"},
	} {
		if got := plain(tc.text); got != tc.want {
			t.Errorf("plain(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
	if got := oneLine("a\r\nb\tc\u2029"); got != "a b c\ufffd" {
		t.Errorf("oneLine = %q", got)
	}
}

func TestLabel(t *testing.T) {
	t.Parallel()
	for _, character := range []string{"a", "ł", "\U0001F680"} {
		whole := strings.Repeat(character, maxLabel)
		if got := label(whole); got != whole {
			t.Errorf("label of %d characters = %q", maxLabel, got)
		}
		for _, more := range []int{1, 2, maxLabel} {
			if got := label(whole + strings.Repeat(character, more)); got != whole+"..." {
				t.Errorf("label of %d characters = %q", maxLabel+more, got)
			}
		}
	}
}

func TestArgument(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ citation, unix, windows string }{
		{"notes:a b.md", "'notes:a b.md'", `"notes:a b.md"`},
		{"notes:a b$(id).md", "'notes:a b$(id).md'", "CITATION"},
		{"notes:it's.md", `'notes:it'\''s.md'`, `"notes:it's.md"`},
		{`notes:a".md`, `'notes:a".md'`, "CITATION"},
		{"notes:100%.md", "'notes:100%.md'", "CITATION"},
		{"notes:a`b.md", "'notes:a`b.md'", "CITATION"},
		{"notes:a\u201cb.md", "'notes:a\u201cb.md'", "CITATION"},
		{"notes:a\u201db.md", "'notes:a\u201db.md'", "CITATION"},
		{"notes:a\u201eb.md", "'notes:a\u201eb.md'", "CITATION"},
		{"notes:a\u202eb.md", "CITATION", "CITATION"},
	} {
		if got := argument(tc.citation, "CITATION", false); got != tc.unix {
			t.Errorf("argument(%q, false) = %q, want %q", tc.citation, got, tc.unix)
		}
		if got := argument(tc.citation, "CITATION", true); got != tc.windows {
			t.Errorf("argument(%q, true) = %q, want %q", tc.citation, got, tc.windows)
		}
	}
}

func TestProgramName(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ written, unix, windows, installed string }{
		{"lorecite", "lorecite", "lorecite", "lorecite"},
		{"./lorecite", "./lorecite", "./lorecite", "./lorecite"},
		{"/tools/lore-cite_1.0/lorecite", "/tools/lore-cite_1.0/lorecite", "/tools/lore-cite_1.0/lorecite", "/tools/lore-cite_1.0/lorecite"},
		{`C:\bin\lorecite.exe`, `'C:\bin\lorecite.exe'`, `C:\bin\lorecite.exe`, `C:\bin\lorecite.exe`},
		{"/my programs/lorecite", "'/my programs/lorecite'", "PROGRAM", "lorecite"},
		{"/$HOME/it's/lorecite", `'/$HOME/it'\''s/lorecite'`, "PROGRAM", "lorecite"},
		{"/żółw/lorecite", "'/żółw/lorecite'", "PROGRAM", "lorecite"},
		{"/a\nb/lorecite", "PROGRAM", "PROGRAM", "lorecite"},
		{"", "PROGRAM", "PROGRAM", "lorecite"},
	} {
		for _, system := range []struct {
			windows, inPath bool
			want            string
		}{{false, false, tc.unix}, {true, false, tc.windows}, {true, true, tc.installed}} {
			got := programName(tc.written, system.windows, func() bool { return system.inPath })
			if got != system.want {
				t.Errorf("programName(%q, %t, %t) = %q, want %q", tc.written, system.windows, system.inPath, got, system.want)
			}
		}
	}
}

func TestAnswerText(t *testing.T) {
	t.Parallel()
	const file = "my notes.yaml"
	next := func(command string) string { return "next: " + commandLine(file, command) + "\n" }
	get := func(flags, citation string) string {
		return next("get " + flags + argument(citation, "CITATION", runtime.GOOS == "windows"))
	}
	text := func(s string) *string { return &s }
	outline := []read.Heading{{Level: 1, Title: "One", Locator: "one", Chars: 30}, {Level: 2, Locator: "section", Chars: 9}}

	for _, tc := range []struct {
		name   string
		answer any
		want   string
	}{
		{"results", search.Answer{Results: []search.Result{
			{Citation: "notes:a.md#two", Hierarchy: []string{"One", "Two"}, DisplayText: "The\nferry.", Confidence: "high", ExactIDMatch: true},
			{Citation: "notes:b.md", Hierarchy: []string{}, DisplayText: "A tide.", Confidence: "low", SecurityFlags: []string{"html_sanitized", "scan_flagged"}},
		}}, "1. notes:a.md#two\n   One > Two\n   The ferry.\n   confidence: high, exact identifier\n\n" +
			"2. notes:b.md\n   A tide.\n   confidence: low\n   security flags: html_sanitized, scan_flagged\n\n" +
			"results: 2\n" + get("", "notes:a.md#two")},
		{"first result without a section", search.Answer{Results: []search.Result{{Citation: "notes:b.md", DisplayText: "A tide.", Confidence: "low"}}},
			"1. notes:b.md\n   A tide.\n   confidence: low\n\nresults: 1\n" + get("--mode full ", "notes:b.md")},
		{"no result", search.Answer{}, "results: 0\n"},
		{"no result, incomplete", search.Answer{IndexIncomplete: true}, "results: 0\nindex: incomplete\n" + next("doctor")},
		{"section", read.Answer{Citation: "notes:a.md#two", Title: "One", Mode: "section", Text: text("## Two\r\n\r\nThe ferry.\n\n")},
			"citation: notes:a.md#two\ntitle: One\nmode: section\n\n  ## Two\n\n  The ferry.\n"},
		{"next part of a section", read.Answer{Citation: "notes:a.md#two", Mode: "section", Text: text("a"), Truncated: true, NextOffset: 8000},
			"citation: notes:a.md#two\nmode: section\n\n  a\n\n" + get("--mode section --offset 8000 ", "notes:a.md#two")},
		{"next part of a text", read.Answer{Citation: "notes:a.md", Mode: "full", SecurityFlags: []string{"scan_flagged"}, Text: text("a"), Truncated: true, NextOffset: 7},
			"citation: notes:a.md\nmode: full\nsecurity flags: scan_flagged\n\n  a\n\n" + get("--mode full --offset 7 ", "notes:a.md")},
		{"cut summary", read.Answer{Citation: "notes:a.md", Mode: "summary", Text: text("a"), Truncated: true},
			"citation: notes:a.md\nmode: summary\n\n  a\n\n" + get("--mode full ", "notes:a.md")},
		{"empty text", read.Answer{Citation: "notes:a.md", Mode: "full", Text: text("")}, "citation: notes:a.md\nmode: full\n"},
		{"empty text, incomplete", read.Answer{Citation: "notes:a.md", Mode: "full", Text: text(""), IndexIncomplete: true},
			"citation: notes:a.md\nmode: full\n\nindex: incomplete\n" + next("doctor")},
		{"outline", read.Answer{Citation: "notes:a.md", Title: "One", Mode: "outline", Outline: outline},
			"citation: notes:a.md\ntitle: One\nmode: outline\n\n  one (30 characters): One\n    section (9 characters)\n\n" + get("--section LOCATOR ", "notes:a.md")},
		{"outline with a preamble and more", read.Answer{Citation: "notes:a.md", Mode: "outline", PreambleChars: 11, Outline: outline[1:], Truncated: true, NextOffset: 2},
			"citation: notes:a.md\nmode: outline\n\n  (before the first heading) (11 characters)\n    section (9 characters)\n\n" +
				get("--section LOCATOR ", "notes:a.md") + get("--mode full ", "notes:a.md") + get("--mode outline --offset 2 ", "notes:a.md")},
		{"outline without a heading", read.Answer{Citation: "notes:a.md", Mode: "outline", Outline: []read.Heading{}}, "citation: notes:a.md\nmode: outline\n"},
		{"collections", read.Collections{Collections: []read.Collection{{Name: "book", Documents: 2}, {Name: "notes", Documents: 1}}},
			"source book: 2\nsource notes: 1\ndocuments: 3\n"},
		{"collections, incomplete", read.Collections{IndexIncomplete: true}, "documents: 0\nindex: incomplete\n" + next("doctor")},
		{"status", read.Status{BuiltAt: "2026-01-02T03:04:05Z"}, "built: 2026-01-02T03:04:05Z\nindex: complete\n"},
		{"status, incomplete", read.Status{BuiltAt: "2026-01-02T03:04:05Z", IndexIncomplete: true},
			"built: 2026-01-02T03:04:05Z\nindex: incomplete\n" + next("doctor")},
	} {
		if got := answerText(file, tc.answer); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A document cannot send a control character to the terminal or fake a line of the program.
func TestTextOfAHostileDocument(t *testing.T) {
	t.Parallel()
	config := configuration(t)
	writeFiles(t, strings.TrimSuffix(config, "lorecite.yaml"), map[string]string{
		"a.md": "---\nid: \"a\\e[2J\"\ntitle: \"T\\e[2J\\nnext: rm\"\n---\n# H\x1b[2J\u202e\n\nferry\x1b[2J\rnext: rm\nnext: rm\n",
	})
	call := func(args ...string) string {
		t.Helper()
		var stdout, stderr strings.Builder
		if code := run(t.Context(), append([]string{"--config", config}, args...), &stdout, &stderr); code != 0 {
			t.Fatalf("%q: exit code %d, stderr %q", args, code, &stderr)
		}
		return stdout.String()
	}
	call("index")

	var found search.Answer
	if err := json.Unmarshal([]byte(call("search", "--json", "ferry")), &found); err != nil {
		t.Fatal(err)
	}
	if len(found.Results) != 1 {
		t.Fatalf("results = %+v", found.Results)
	}
	citation := found.Results[0].Citation

	for _, tc := range []struct {
		args []string
		line string // a line that must be there
	}{
		{[]string{"search", "ferry"}, "1. " + citation},
		{[]string{"get", "notes:a.md"}, "citation: notes:a.md"},
		{[]string{"get", citation}, "citation: " + citation},
		{[]string{"get", "--mode", "full", "notes:a.md"}, "  next: rm"},
		{[]string{"collections"}, "source notes: 1"},
		{[]string{"status"}, "index: complete"},
	} {
		text := call(tc.args...)
		if !utf8.ValidString(text) || strings.ContainsFunc(text, func(r rune) bool {
			return r != '\n' && r != '\t' && unicode.In(r, unicode.Cc, unicode.Bidi_Control, unicode.Zl, unicode.Zp)
		}) {
			t.Errorf("%q: a forbidden character in %q", tc.args, text)
		}
		if strings.Contains("\n"+text, "\nnext: rm") {
			t.Errorf("%q: a line of the document at column 0 in %q", tc.args, text)
		}
		if !strings.Contains("\n"+text, "\n"+tc.line+"\n") {
			t.Errorf("%q: no line %q in %q", tc.args, tc.line, text)
		}
	}
}
