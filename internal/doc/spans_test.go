package doc_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/mikomiel/knowledge-guard/internal/doc"
)

func TestCodeSpans(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, text string
		want       []string
	}{
		{"none", "a ` b\n\nc ` d\n", nil},
		{"at both ends", "`a` b ``c ` d``", []string{"`a`", "``c ` d``"}},
		{"escaped backtick before it", "\\``a` b", []string{"`a`"}},
		{"over two lines", "x `a\nb` y", []string{"`a\nb`"}},
		{"over two lines of a quote", "> x `a\n> ` y `b`\n", []string{"`a\n> `", "`b`"}},
		{"in a list and a link", "- [a `b`](c) *`d`*\n", []string{"`b`", "`d`"}},
		{"in a heading", "# `a`\n", []string{"`a`"}},
		{"CRLF and CR", "ż\r\n`a\r\nb`\r\rc `d\re` f", []string{"`a\r\nb`", "`d\re`"}},
		{"fenced and indented code", "```\n`a`\n```\n\n    `b`\n", nil},
		{"HTML", "a <b c=\"`\"> `d`", []string{"`d`"}},
	} {
		var got []string
		for _, s := range doc.CodeSpans([]byte(tc.text)) {
			got = append(got, tc.text[s.Start:s.End])
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	// The limit of the parser can cut the closing backticks.
	for _, text := range []string{
		"```" + strings.Repeat("a", 64<<10-6) + "`````",
		"```a`" + strings.Repeat("a", 64<<10-8) + "``````",
	} {
		for _, s := range doc.CodeSpans([]byte(text)) {
			if s.Start < 0 || s.Start >= s.End || s.End > len(text) {
				t.Errorf("span %+v in a text of %d bytes", s, len(text))
			}
		}
	}
}
