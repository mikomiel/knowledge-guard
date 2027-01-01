package read_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/mikomiel/lorecite/internal/doc"
	"github.com/mikomiel/lorecite/internal/index"
	"github.com/mikomiel/lorecite/internal/policy"
	"github.com/mikomiel/lorecite/internal/read"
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
	return policy.Rules{"vault": p}
}

// build makes the index of the source vault from pairs of a path and a text.
func build(t *testing.T, commit string, pairs ...string) (reader *read.Reader, path string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "index.db")
	rules := newPolicy(t)
	files := func(yield func(source.File, error) bool) {
		for i := 0; i < len(pairs); i += 2 {
			if !yield(source.File{Path: pairs[i], Text: []byte(pairs[i+1])}, nil) {
				return
			}
		}
	}
	if _, err := index.Build(t.Context(), path, fingerprint, time.Now(), rules, []index.Source{{Name: "vault", Commit: commit, Files: files}}); err != nil {
		t.Fatal(err)
	}
	return read.New(path, fingerprint, rules), path
}

func mustRead(t *testing.T, r *read.Reader, request read.Request) read.Answer {
	t.Helper()
	answer, err := r.Read(t.Context(), request)
	if err != nil {
		t.Fatalf("Read(%+v) error = %v", request, err)
	}
	if (answer.Outline == nil) != (answer.Mode != "outline") || (answer.Text == nil) != (answer.Mode == "outline") {
		t.Fatalf("Read(%+v) = %+v, want either an outline or a text", request, answer)
	}
	return answer
}

// readAll follows next_offset and returns the parts.
func readAll(t *testing.T, r *read.Reader, request read.Request) []string {
	t.Helper()
	var parts []string
	for {
		answer := mustRead(t, r, request)
		parts = append(parts, *answer.Text)
		if answer.Truncated != (answer.NextOffset > 0) {
			t.Fatalf("Read(%+v): truncated %t, next_offset %d", request, answer.Truncated, answer.NextOffset)
		}
		if !answer.Truncated {
			return parts
		}
		if answer.NextOffset <= request.Offset {
			t.Fatalf("Read(%+v): next_offset %d", request, answer.NextOffset)
		}
		request.Offset = answer.NextOffset
	}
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

// Every section and every body must be the bytes of the file.
func TestReferenceCorpus(t *testing.T) {
	t.Parallel()
	var visibility []struct {
		DocID   string `json:"doc_id"`
		Path    string `json:"path"`
		Visible bool   `json:"visible"`
	}
	readJSON(t, "golden/visibility.json", &visibility)
	var golden struct {
		Documents []struct {
			DocID     string `json:"doc_id"`
			Path      string `json:"path"`
			BodyStart int    `json:"body_start"`
			Sections  []struct {
				Level   int    `json:"level"`
				Title   string `json:"title"`
				Locator string `json:"locator"`
				Start   int    `json:"start"`
				End     int    `json:"end"`
			} `json:"sections"`
		} `json:"documents"`
	}
	readJSON(t, "golden/sections.json", &golden)

	files := map[string]string{}
	var pairs []string
	for _, v := range visibility {
		text, err := os.ReadFile(filepath.Join(contract, "corpus", filepath.FromSlash(v.Path)))
		if err != nil {
			t.Fatal(err)
		}
		files[v.Path] = string(text)
		pairs = append(pairs, v.Path, string(text))
	}
	r, _ := build(t, "", pairs...)

	visible := 0
	for _, v := range visibility {
		citation := "vault:" + v.Path
		if !v.Visible {
			for _, name := range []string{v.DocID, v.Path, citation, citation + "#proposal", "vault/" + v.Path} {
				if answer, err := r.Read(t.Context(), read.Request{Document: name}); err != policy.ErrNotFound {
					t.Errorf("%s: answer %+v, error %v, want ErrNotFound", name, answer, err)
				}
			}
			continue
		}
		visible++
		for _, d := range golden.Documents {
			if d.Path != v.Path {
				continue
			}
			file := files[d.Path]
			if got := *mustRead(t, r, read.Request{Document: citation, Mode: "full"}).Text; got != file[d.BodyStart:] {
				t.Errorf("%s: the full text is %q, want %q", d.Path, got, file[d.BodyStart:])
			}
			outline := mustRead(t, r, read.Request{Document: citation}).Outline
			want := []read.Heading{}
			for _, s := range d.Sections {
				source := file[s.Start:s.End]
				want = append(want, read.Heading{Level: s.Level, Title: s.Title, Locator: s.Locator, Chars: utf8.RuneCountInString(source)})
				answer := mustRead(t, r, read.Request{Document: citation + "#" + s.Locator})
				if *answer.Text != source || answer.Citation != citation+"#"+s.Locator || len(answer.SecurityFlags) > 0 {
					t.Errorf("%s#%s: %+v with the text %q, want %q", d.Path, s.Locator, answer, *answer.Text, source)
				}
			}
			if !slices.Equal(outline, want) {
				t.Errorf("%s: outline\n%+v, want\n%+v", d.Path, outline, want)
			}
		}
	}
	if visible < 10 {
		t.Errorf("%d visible documents, want 10 or more", visible)
	}
}

func TestAnswer(t *testing.T) {
	t.Parallel()
	const pump = "\r\n \r\n# Pump\r\n\r\nŻółć.\r\n\r\n```\r\n# not a heading\r\n```\r\n## Parts\r\none\r\n### Seal\r\ntwo\r\n## Parts\r\nthree"
	r, _ := build(t, commit,
		"ops/pump.md", "---\nid: runbook.pump\ntitle: Pumps\nstatus: active\n---\r\n"+pump,
		"plain.txt", "flagme # x\n",
		"empty.md", "---\ntitle: Nothing\n---\n",
		"blank.md", " \n\n",
		"tag.md", "# A <b onclick=x>b</b>\n\n## C\n\n<b\nonclick=x>\n",
	)
	text := func(s string) *string { return &s }
	cited := "vault@" + commit + ":ops/pump.md"
	base := read.Answer{DocID: "runbook.pump", Citation: cited, Title: "Pumps", SecurityFlags: []string{}}
	with := func(change func(*read.Answer)) read.Answer {
		answer := base
		change(&answer)
		return answer
	}
	section := func(locator, content string) read.Answer {
		return with(func(a *read.Answer) { a.Citation, a.Mode, a.Text = cited+"#"+locator, "section", &content })
	}
	outline := with(func(a *read.Answer) {
		a.Mode = "outline"
		a.Outline = []read.Heading{{1, "Pump", "pump", 91}, {2, "Parts", "parts", 30}, {3, "Seal", "seal", 15}, {2, "Parts", "parts-2", 15}}
	})
	for _, tc := range []struct {
		name    string
		request read.Request
		want    read.Answer
	}{
		{"outline without a mode", read.Request{Document: "runbook.pump"}, outline},
		{"citation of another commit", read.Request{Document: "vault@" + strings.Repeat("0", 40) + ":ops/pump.md"}, outline},
		{"section only from the citation", read.Request{Document: cited + "#parts", Mode: "outline"}, outline},
		{"later headings", read.Request{Document: cited, Offset: 3},
			with(func(a *read.Answer) { a.Mode, a.Outline = "outline", outline.Outline[3:] })},
		{"section with a subsection", read.Request{Document: "vault:ops/pump.md#parts"}, section("parts", "## Parts\r\none\r\n### Seal\r\ntwo\r\n")},
		{"field before citation", read.Request{Document: cited + "#parts", Section: "parts-2"}, section("parts-2", "## Parts\r\nthree")},
		{"section of an id", read.Request{Document: "runbook.pump", Mode: "section", Section: "seal"}, section("seal", "### Seal\r\ntwo\r\n")},
		{"offset in characters", read.Request{Document: cited + "#pump", Offset: 14}, section("pump", pump[5+18:])},
		{"full", read.Request{Document: cited + "#gone", Mode: "full"},
			with(func(a *read.Answer) { a.Mode, a.Text = "full", text(pump) })},
		{"summary", read.Request{Document: cited, Mode: "summary"},
			with(func(a *read.Answer) { a.Mode, a.Text = "summary", text(strings.TrimSpace(pump)) })},
		{"text file with a flag", read.Request{Document: "vault/plain.txt", Mode: "full"}, read.Answer{
			DocID: "vault/plain.txt", Citation: "vault@" + commit + ":plain.txt", Mode: "full", Text: text("flagme # x\n"), SecurityFlags: []string{"scan_flagged"}}},
		{"outline of a text file", read.Request{Document: "vault/plain.txt", Mode: "outline"}, read.Answer{
			DocID: "vault/plain.txt", Citation: "vault@" + commit + ":plain.txt", Mode: "outline", PreambleChars: 11, Outline: []read.Heading{}, SecurityFlags: []string{"scan_flagged"}}},
		{"empty document", read.Request{Document: "vault/empty.md", Mode: "full"}, read.Answer{
			DocID: "vault/empty.md", Citation: "vault@" + commit + ":empty.md", Title: "Nothing", Mode: "full", Text: text(""), SecurityFlags: []string{}}},
		{"blank document", read.Request{Document: "vault/blank.md", Mode: "full"}, read.Answer{
			DocID: "vault/blank.md", Citation: "vault@" + commit + ":blank.md", Mode: "full", Text: text(" \n\n"), SecurityFlags: []string{}}},
		{"active HTML over two lines", read.Request{Document: "vault/tag.md", Section: "c"}, read.Answer{
			DocID: "vault/tag.md", Citation: "vault@" + commit + ":tag.md#c", Title: "A b", Mode: "section",
			Text: text("## C\n\n&lt;b\nonclick=x>\n"), SecurityFlags: []string{"html_sanitized"}}},
	} {
		if got := mustRead(t, r, tc.request); !reflect.DeepEqual(got, tc.want) {
			gotJSON, _ := json.Marshal(got)
			wantJSON, _ := json.Marshal(tc.want)
			t.Errorf("%s:\n%s, want\n%s", tc.name, gotJSON, wantJSON)
		}
	}
	// The size counts the text that a read gives, with the longer "&lt;".
	for _, h := range mustRead(t, r, read.Request{Document: "vault/tag.md"}).Outline {
		if got := *mustRead(t, r, read.Request{Document: "vault/tag.md", Section: h.Locator}).Text; utf8.RuneCountInString(got) != h.Chars {
			t.Errorf("%s has %d characters, the outline says %d", h.Locator, utf8.RuneCountInString(got), h.Chars)
		}
	}
}

func TestLongText(t *testing.T) {
	t.Parallel()
	const tag = "<b title=\"ł\" onclick=x>"
	long := "`" + strings.Repeat("ł x ", 2500) + "`"
	lines := strings.Repeat("Żółta łódź płynie.\n\n", 379) + "and more words " + tag + strings.Repeat(" word", 3000) + "\n"
	r, _ := build(t, "",
		"code.md", "# "+long+" and more\n\n"+lines+"\n`"+strings.Repeat("y ", 20)+"`\n",
		"lines.md", "# A\n\n"+lines,
		"tag.md", "# A\n\n"+strings.Repeat("word ", 1595)+tag+" end\n",
	)
	for _, request := range []read.Request{
		{Document: "vault/code.md", Mode: "full"}, {Document: "vault/lines.md", Mode: "full"}, {Document: "vault/lines.md", Section: "a"},
	} {
		parts := readAll(t, r, request)
		want := strings.Replace(map[string]string{
			"vault/code.md":  "# " + long + " and more\n\n" + lines + "\n`" + strings.Repeat("y ", 20) + "`\n",
			"vault/lines.md": "# A\n\n" + lines,
		}[request.Document], tag, "&lt;"+tag[1:], 1)
		if got := strings.Join(parts, ""); got != want {
			t.Errorf("%+v: the parts have %d bytes, want %d", request, len(got), len(want))
		}
		code := doc.CodeSpans([]byte(want))
		at := 0
		for i, part := range parts {
			size := utf8.RuneCountInString(part)
			if size > 8000 && part != long || i < len(parts)-1 && i > 0 && size < 4000 {
				t.Errorf("%+v: part %d has %d characters", request, i, size)
			}
			at += len(part)
			for _, s := range code {
				if s.Start < at && at < s.End {
					t.Errorf("%+v: part %d ends inside code", request, i)
				}
			}
		}
	}
	// The sanitizer must see the tag before the cut.
	parts := readAll(t, r, read.Request{Document: "vault/tag.md", Section: "a"})
	if len(parts) != 2 || !strings.HasSuffix(parts[0], "word &lt;b title=\"ł\" ") || parts[1] != "onclick=x> end\n" {
		t.Errorf("the parts around the tag end with %.40q", parts[1:])
	}
}

// The outline lists no text before the first heading, so it gives its size.
func TestPreamble(t *testing.T) {
	t.Parallel()
	r, _ := build(t, "",
		"preamble.md", "---\ntitle: A\n---\nŻółć <b onclick=x>b</b>\n\n# One\n\n# Two\n",
		"none.md", "---\ntitle: B\n---\n\n# One\n",
	)
	full := *mustRead(t, r, read.Request{Document: "vault/preamble.md", Mode: "full"}).Text
	before, _, _ := strings.Cut(full, "# One")
	if !strings.HasPrefix(before, "Żółć &lt;b") {
		t.Fatalf("the text before the first heading is %q", before)
	}
	for _, offset := range []int{0, 1} {
		got := mustRead(t, r, read.Request{Document: "vault/preamble.md", Mode: "outline", Offset: offset})
		if got.PreambleChars != utf8.RuneCountInString(before) {
			t.Errorf("offset %d: preamble_chars %d, want %d", offset, got.PreambleChars, utf8.RuneCountInString(before))
		}
	}
	for _, request := range []read.Request{
		{Document: "vault/none.md", Mode: "outline"},
		{Document: "vault/preamble.md", Mode: "summary"},
		{Document: "vault/preamble.md", Mode: "full"},
		{Document: "vault/preamble.md", Section: "one"},
	} {
		if got := mustRead(t, r, request); got.PreambleChars != 0 {
			t.Errorf("%+v: preamble_chars %d, want none", request, got.PreambleChars)
		}
	}
}

func TestSummary(t *testing.T) {
	t.Parallel()
	first := strings.Repeat("word ", 90) + "end."
	r, _ := build(t, "",
		"paragraph.md", "\n# Title\n\n"+first+"\n\n"+strings.Repeat("next ", 100),
		"words.md", strings.Repeat("żółw ", 200),
		"exact.md", strings.Repeat("ż", 600)+"\n\n",
	)
	for name, want := range map[string]string{
		"vault/paragraph.md": "# Title\n\n" + first,
		"vault/words.md":     strings.TrimSpace(strings.Repeat("żółw ", 120)),
		"vault/exact.md":     strings.Repeat("ż", 600),
	} {
		got := mustRead(t, r, read.Request{Document: name, Mode: "summary"})
		if *got.Text != want || got.Truncated != (name != "vault/exact.md") || got.NextOffset != 0 {
			t.Errorf("%s: %q, truncated %t, next_offset %d, want %q", name, *got.Text, got.Truncated, got.NextOffset, want)
		}
	}
}

func TestLongOutline(t *testing.T) {
	t.Parallel()
	r, _ := build(t, "", "a.md", "before\n\n"+strings.Repeat("# Trip\n\n", 401))
	var locators []string
	offset := 0
	for _, size := range []int{200, 200, 1} {
		answer := mustRead(t, r, read.Request{Document: "vault/a.md", Offset: offset})
		if len(answer.Outline) != size || answer.Truncated != (size == 200) {
			t.Fatalf("offset %d: %d headings, truncated %t", offset, len(answer.Outline), answer.Truncated)
		}
		for _, h := range answer.Outline {
			locators = append(locators, h.Locator)
		}
		offset = answer.NextOffset
	}
	if offset != 0 || locators[0] != "trip" || locators[200] != "trip-201" || locators[400] != "trip-401" {
		t.Errorf("last next_offset %d, locators %q", offset, locators)
	}
}

func TestOutlineOfLongHeadings(t *testing.T) {
	t.Parallel()
	r, _ := build(t, "", "a.md", strings.Repeat("# "+strings.Repeat("a", 1999)+"\n", 3)+"# "+strings.Repeat("b", 9000)+"\n")
	offset := 0
	for _, want := range []int{2, 1, 1} { // The third part is one heading over the limit.
		answer := mustRead(t, r, read.Request{Document: "vault/a.md", Offset: offset})
		if len(answer.Outline) != want || answer.Truncated != (offset < 3) {
			t.Fatalf("offset %d: %d headings, truncated %t, want %d", offset, len(answer.Outline), answer.Truncated, want)
		}
		offset = answer.NextOffset
	}
}

func TestLongHeading(t *testing.T) {
	t.Parallel()
	heading := "# " + strings.Repeat("title ", 1200) + "end\n"
	r, _ := build(t, "", "a.md", heading+"\n## b\n\nx\n")
	answer := mustRead(t, r, read.Request{Document: "vault/a.md", Section: "b"})
	if n := utf8.RuneCountInString(answer.Title); n != 1000 || !strings.HasSuffix(answer.Title, "...") || *answer.Text != "## b\n\nx\n" {
		t.Errorf("a title of %d characters and the text %q", n, *answer.Text)
	}
	locator := mustRead(t, r, read.Request{Document: "vault/a.md"}).Outline[0].Locator
	if want := doc.Locator(heading); locator != want {
		t.Errorf("a locator of %d bytes, want %d", len(locator), len(want))
	}
	for _, request := range []read.Request{{Document: "vault/a.md", Mode: "full"}, {Document: "vault/a.md", Section: locator}} {
		if got := *mustRead(t, r, request).Text; got != heading+"\n## b\n\nx\n" {
			t.Errorf("mode %q: the text is not whole", request.Mode)
		}
	}
}

// A cut title goes through the sanitizer as each other text.
func TestCutTitleAndTheSanitizer(t *testing.T) {
	t.Parallel()
	var schema struct {
		Properties struct {
			Title struct{ MaxLength int }
		}
	}
	readJSON(t, "schema/document.schema.json", &schema)
	fill := func(n int) string { return strings.Repeat("a", n) }
	most := strings.Repeat("<a", 498) + "/on>" // No title of 1000 characters has more active tags.
	for name, tc := range map[string]struct{ title, want string }{
		"in a script tag":    {fill(990) + "<script>" + fill(9), fill(990) + "<script..."},
		"before the end":     {fill(989) + "<script >" + fill(9), fill(989) + "<script ..."},
		"in a handler":       {fill(980) + "<a onclick=alert(1)>b", fill(980) + "<a onclick=alert(..."},
		"after a script tag": {fill(989) + "<script>" + fill(9), fill(989) + "&lt;script>..."},
		"in an entity":       {fill(995) + "&lt;script>", fill(995) + "&l..."},
		"most active tags":   {most, strings.ReplaceAll(most, "<", "&lt;")},
	} {
		// In code, the text of the heading is exactly this.
		r, _ := build(t, "", "a.md", "# `"+tc.title+"`\n")
		answer := mustRead(t, r, read.Request{Document: "vault/a.md"})
		if answer.Title != tc.want || answer.Outline[0].Title != tc.want {
			t.Errorf("%s: the title ends with %q, want %q", name, answer.Title[len(answer.Title)-20:], tc.want[len(tc.want)-20:])
		}
		if n := utf8.RuneCountInString(answer.Title); n > schema.Properties.Title.MaxLength {
			t.Errorf("%s: %d characters, the schema allows %d", name, n, schema.Properties.Title.MaxLength)
		}
		link, err := r.Read(t.Context(), read.Request{Document: "[[a#" + answer.Title + "]]"})
		if want := "vault:a.md#" + answer.Outline[0].Locator; err != nil || link.Citation != want {
			t.Errorf("%s: a link with the title from the answer: citation %.40q, error %v", name, link.Citation, err)
		}
	}
}

// The limit counts what the caller gets, and the sanitizer makes these titles longer.
func TestOutlineAfterTheSanitizer(t *testing.T) {
	t.Parallel()
	var text strings.Builder
	for i := range 200 {
		fmt.Fprintf(&text, "# Example %03d `<script>`\n\n", i)
	}
	r, _ := build(t, "", "a.md", text.String())
	count, offset := 0, 0
	for {
		answer := mustRead(t, r, read.Request{Document: "vault/a.md", Offset: offset})
		size := 0
		for _, h := range answer.Outline {
			size += utf8.RuneCountInString(h.Title) + utf8.RuneCountInString(h.Locator)
		}
		if size > 8000 {
			t.Errorf("offset %d: %d characters", offset, size)
		}
		count, offset = count+len(answer.Outline), answer.NextOffset
		if offset == 0 {
			break
		}
	}
	if count != 200 {
		t.Errorf("%d headings, want 200", count)
	}
}

func TestDocumentWithoutHeadings(t *testing.T) {
	t.Parallel()
	r, _ := build(t, "", "a.md", "Only text.\n", "b.txt", "# no heading\n", "c.md", "before\n\n# One\n")
	for document, want := range map[string]string{"vault:a.md": "Only text.\n", "vault/b.txt": "# no heading\n"} {
		if answer := mustRead(t, r, read.Request{Document: document}); answer.Mode != "full" || *answer.Text != want {
			t.Errorf("%s: mode %s, want the full text", document, answer.Mode)
		}
	}
	if answer := mustRead(t, r, read.Request{Document: "vault:c.md"}); answer.Mode != "outline" {
		t.Errorf("mode %s, want outline", answer.Mode)
	}
}

func TestErrors(t *testing.T) {
	t.Parallel()
	r, path := build(t, "", "a.md", "# One\n\ntext\n", "b.md", "", "hidden.md", "---\nid: hidden\nstatus: draft\n---\n# One\n")
	for _, tc := range []struct {
		request read.Request
		want    error
	}{
		{read.Request{Document: "vault/a.md", Mode: "all"}, read.ErrRequest},
		{read.Request{Document: "vault/a.md", Mode: "section"}, read.ErrRequest},
		{read.Request{Document: "vault/a.md", Mode: "outline", Section: "one"}, read.ErrRequest},
		{read.Request{Document: "vault/a.md", Mode: "summary", Section: "one"}, read.ErrRequest},
		{read.Request{Document: "vault/a.md", Mode: "full", Section: "one"}, read.ErrRequest},
		{read.Request{Document: "vault/a.md", Mode: "summary", Offset: 1}, read.ErrRequest},
		{read.Request{Document: "vault/a.md", Offset: -1}, read.ErrRequest},
		{read.Request{Document: "vault/a.md", Offset: 1}, read.ErrRequest},
		{read.Request{Document: "vault/a.md", Mode: "full", Offset: 12}, read.ErrRequest},
		{read.Request{Document: "vault/b.md", Mode: "full", Offset: 1}, read.ErrRequest},
		{read.Request{Document: "vault/a.md", Section: "two"}, read.ErrSection},
		{read.Request{Document: "vault/a.md", Section: "One"}, read.ErrSection},
		{read.Request{Document: "vault/a.md", Section: "<script>"}, read.ErrSection},
		{read.Request{Document: "vault:a.md#two"}, read.ErrSection},
		{read.Request{Document: ""}, policy.ErrNotFound},
		{read.Request{Document: "a.md"}, policy.ErrNotFound},
		{read.Request{Document: "vault:../a.md"}, policy.ErrNotFound},
		{read.Request{Document: "other:a.md"}, policy.ErrNotFound},
		{read.Request{Document: "vault:a.md' OR 1=1 --"}, policy.ErrNotFound},
		{read.Request{Document: "\xff\x00"}, policy.ErrNotFound},
		{read.Request{Document: "hidden", Section: "two"}, policy.ErrNotFound},
		{read.Request{Document: "hidden", Mode: "full", Offset: 99}, policy.ErrNotFound},
	} {
		if answer, err := r.Read(t.Context(), tc.request); !errors.Is(err, tc.want) || !reflect.DeepEqual(answer, read.Answer{}) {
			t.Errorf("Read(%+v) = %+v, %v, want %v", tc.request, answer, err, tc.want)
		}
	}

	// The policy decides again, also when the index holds the document.
	closed, err := policy.New(policy.Config{Status: policy.Filter{Required: true}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, request := range []read.Request{{Document: "vault/a.md"}, {Document: "vault/a.md", Mode: "section"}, {Document: "vault:a.md#two"}, {Document: "vault/a.md", Mode: "full", Offset: 99}} {
		if _, err := read.New(path, fingerprint, policy.Rules{"vault": closed}).Read(t.Context(), request); err != policy.ErrNotFound {
			t.Errorf("%+v with a stricter policy: error %v, want ErrNotFound", request, err)
		}
	}
	if _, err := read.New(path, "two", newPolicy(t)).Read(t.Context(), read.Request{Document: "vault/a.md"}); !errors.Is(err, index.ErrNotReady) {
		t.Errorf("other configuration: error %v, want ErrNotReady", err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.Read(canceled, read.Request{Document: "vault/a.md"}); !errors.Is(err, context.Canceled) || errors.Is(err, index.ErrNotReady) {
		t.Errorf("canceled: error %v, want only context.Canceled", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Read(t.Context(), read.Request{Document: "vault/a.md"}); !errors.Is(err, index.ErrNotReady) {
		t.Errorf("missing index: error %v, want ErrNotReady", err)
	}
}

// A doc_id can look like the citation of another document.
// An id cannot take the place of the citation of another document.
func TestIDLikeACitation(t *testing.T) {
	t.Parallel()
	r, _ := build(t, "", "a.md", "one", "b.md", "---\nid: vault:a.md\n---\ntwo", "c.md", "---\nid: vault:a.md#part\n---\ntwo",
		"d.md", "---\nid: vault@"+strings.Repeat("0", 40)+":a.md\n---\ntwo", "e.md", "---\nid: adr:7\n---\nthree")
	for _, name := range []string{"vault:b.md", "vault:c.md", "vault:d.md"} {
		if _, err := r.Read(t.Context(), read.Request{Document: name}); !errors.Is(err, policy.ErrNotFound) {
			t.Errorf("%s: error %v, want ErrNotFound", name, err)
		}
	}
	for name, want := range map[string]string{"vault:a.md": "one", "vault/a.md": "one", "adr:7": "three", "vault:e.md": "three"} {
		if got := *mustRead(t, r, read.Request{Document: name, Mode: "full"}).Text; got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

// Each section stands below five long headings, near the limit of the index. The test
// is not parallel, because the count is that of the whole process.
func TestLongHeadingsDoNotMultiply(t *testing.T) {
	var text strings.Builder
	for level := range 5 {
		fmt.Fprintf(&text, "%s %s\n", strings.Repeat("#", level+1), strings.Repeat("w", 990))
	}
	const sections = 400
	text.WriteString(strings.Repeat("###### a\n", sections))
	r, _ := build(t, "", "a.md", text.String())
	for _, request := range []read.Request{
		{Document: "vault:a.md", Mode: "summary"},
		{Document: "vault:a.md#a-9"},
		{Document: "[[a#a]]"},
	} {
		mustRead(t, r, request) // The first read also fills caches.
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		mustRead(t, r, request)
		runtime.ReadMemStats(&after)
		// The headings above a section have 5000 bytes.
		if size := (after.TotalAlloc - before.TotalAlloc) / sections; size > 2500 {
			t.Errorf("Read(%+v) allocates %d bytes for each section", request, size)
		}
	}
}
