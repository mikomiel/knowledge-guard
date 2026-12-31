package read

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/mikomiel/knowledge-guard/internal/doc"
)

func chunks(text string, limit int) []string {
	code := doc.CodeSpans([]byte(text))
	var list []string
	for start := 0; start < len(text); {
		end := chunkEnd(text, start, limit, code)
		list = append(list, text[start:end])
		if end <= start {
			break // The callers report it.
		}
		start = end
	}
	return list
}

func TestChunks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, text string
		want       []string // with a limit of 10
	}{
		{"short", "0123456789", []string{"0123456789"}},
		{"blank line before a line end and a space", "aaaaa\n\nb\nc ddddd", []string{"aaaaa\n\n", "b\nc ddddd"}},
		{"blank line with spaces and CRLF", "aaaa\r\n \r\nbb cc", []string{"aaaa\r\n \r\n", "bb cc"}},
		{"line end before a space", "aaaaaa\nb cccccc", []string{"aaaaaa\n", "b cccccc"}},
		{"CRLF stays together", "aaaaaa bb\r\nccc", []string{"aaaaaa ", "bb\r\nccc"}},
		{"lone CR", "aaaaaa\rbbb ccc", []string{"aaaaaa\r", "bbb ccc"}},
		{"space", "aaaaaa bbbbbb", []string{"aaaaaa ", "bbbbbb"}},
		{"nothing in the second half", "a\n\nbbbbbbbbbb", []string{"a\n\nbbbbbbb", "bbb"}},
		{"characters, not bytes", "łłłłłłłłłłłł", []string{"łłłłłłłłłł", "łł"}},
		{"before code", "aaa `b c d e f`", []string{"aaa ", "`b c d e f`"}},
		{"long code at the start", "`a b c d e f g` h i j k l m", []string{"`a b c d e f g`", " h i j k ", "l m"}},
		{"code after other backticks", "\\` aaaa `b\nc d` e", []string{"\\` aaaa ", "`b\nc d` e"}},
		{"backtick without an end", "`aaaaa bbbbbbb", []string{"`aaaaa ", "bbbbbbb"}},
		{"fenced code", "```\na b\nc d\n```\n", []string{"```\na b\n", "c d\n```\n"}},
	} {
		if got := chunks(tc.text, 10); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func FuzzChunks(f *testing.F) {
	f.Add("a `b c d e` f\n\ng ``h ` i``\r\nj", uint8(4))
	f.Add("`a very long code span at the start` and more", uint8(1))
	f.Add("> a `b\n> c` d\r\r- ` e\r\n  f `", uint8(3))
	f.Fuzz(func(t *testing.T, text string, size uint8) {
		if !utf8.ValidString(text) {
			t.Skip()
		}
		limit := int(size) + 1
		code := doc.CodeSpans([]byte(text))
		for i, s := range code {
			if s.Start < 0 || s.End > len(text) || s.End-s.Start < 3 || text[s.Start] != '`' || text[s.End-1] != '`' ||
				i > 0 && s.Start < code[i-1].End {
				t.Fatalf("wrong code %+v", code)
			}
		}
		list := chunks(text, limit)
		if strings.Join(list, "") != text {
			t.Fatalf("the chunks %q do not join to the text", list)
		}
		at := 0
		for _, chunk := range list {
			if chunk == "" || !utf8.ValidString(chunk) {
				t.Fatalf("chunk %q", chunk)
			}
			end := at + len(chunk)
			for _, s := range code {
				if s.Start < end && end < s.End {
					t.Fatalf("a chunk ends at %d, inside %q", end, text[s.Start:s.End])
				}
			}
			if utf8.RuneCountInString(chunk) > limit && !slices.Contains(code, doc.Span{Start: at, End: end}) {
				t.Fatalf("chunk %q has more than %d characters", chunk, limit)
			}
			at = end
		}
	})
}
