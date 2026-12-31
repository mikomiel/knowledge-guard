package doc_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/mikomiel/lorecite/internal/doc"
)

func TestLine(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, raw, place string
		obsidian         bool
		want             int
	}{
		{"start", "x\n", "x", false, 1},
		{"LF", "a\n\nx", "x", false, 3},
		{"CRLF", "a\r\n\r\nx", "x", false, 3},
		{"the LF of a CRLF", "a\r\nb", "\nb", false, 1},
		{"single CR", "a\r\rx\r", "x", false, 3},
		{"byte order mark and front matter", "\ufeff---\r\nid: a\r\n---\r\nx", "x", false, 4},
		{"comment that stays in plain Markdown", "%%\na\n%%\nx", "x", false, 4},
		{"before a comment", "x %%a%%\n%%\nb\n%%\n", "x", true, 1},
		{"after a comment on the line", "a\nb %%c%% x\n", "x", true, 2},
		{"after a comment over lines", "---\nid: a\n---\n%%\nb\n\n%%\nx", "x", true, 8},
		{"right after a comment", "%%\na\n%%x", "x", true, 3},
		{"after comments with all line ends", "%%\r\na\rb\n%%\r\nc %%d%%\r%%\re\r%%\rx", "x", true, 9},
		{"line end cut in two", "a\n%%b%%\r\n\r%%c%%\nx", "x", true, 5},
	} {
		file, err := doc.Fields(nil).ParseFile("a.md", []byte(tc.raw), tc.obsidian)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if got := file.Line(bytes.Index(file.Text, []byte(tc.place))); got != tc.want {
			t.Errorf("%s: line %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestParseFile(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		path, raw   string
		obsidian    bool
		title, text string
		sections    int
	}{
		{"a/Rota.MD", "# One\n%%x%%\n", false, "One", "# One\n%%x%%\n", 1},
		{"a/Rota.markdown", "%%x%%b\n", true, "Rota", "b\n", 0},
		{"a/Rota.mdx", "b\n", false, "", "b\n", 0},
		{"a/Rota.txt", "# One %%x%%", true, "Rota", "# One ", 0},
	} {
		got, err := doc.Fields(nil).ParseFile(tc.path, []byte(tc.raw), tc.obsidian)
		if err != nil {
			t.Errorf("%s: %v", tc.path, err)
			continue
		}
		if got.Title != tc.title || string(got.Text) != tc.text || len(got.Sections) != tc.sections {
			t.Errorf("%s: title %q, text %q, %d sections", tc.path, got.Title, got.Text, len(got.Sections))
		}
	}
}

func TestParseFileErrors(t *testing.T) {
	t.Parallel()
	got, err := doc.Fields(nil).ParseFile("a.md", []byte("---\nstatus: draft\n---\na %%x\n"), true)
	if !errors.Is(err, doc.ErrComment) || got.Document == nil || got.Status != "draft" || got.Text != nil {
		t.Errorf("unclear comment: %+v, error %v, want the metadata without the text", got, err)
	}
	for _, tc := range []struct{ path, raw, want string }{
		{"a.rst", "text", "unknown type of file"},
		{"a.md", "\xff%%x", "invalid UTF-8 at byte 0"},
	} {
		got, err := doc.Fields(nil).ParseFile(tc.path, []byte(tc.raw), true)
		if err == nil || err.Error() != tc.want || got.Document != nil || got.Text != nil {
			t.Errorf("%s: %+v, error %v, want %q", tc.path, got, err, tc.want)
		}
	}
}
