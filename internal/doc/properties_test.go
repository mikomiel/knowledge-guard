package doc_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/mikomiel/lorecite/internal/doc"
)

func TestProperties(t *testing.T) {
	t.Parallel()
	const front = `---
# a comment
text: hello world
number: 007
date: 2026-01-31
boolean: True
tilde: ~
nothing:
empty: ''
list: [a, 7, ~, '']
block list:
  - b

  - c
nested list: [a, [b]]
mapping:
  <<: {hidden: x}
literal: |
  one
  two
folded: >-
  one
  two
quoted: "  two\tparts  "
anchor: &a shared
alias: *a
list of aliases: [*a, *a]
&k key: 1
*k : 2
tagged: !x y
7: seven
true: yes
"<<": no merge
? [complex]
: skipped
status: active
...
`
	// The line is the one where the key is written, also for an alias.
	want := []doc.Property{
		{"text", 3, []string{"hello world"}, true},
		{"number", 4, []string{"007"}, true},
		{"date", 5, []string{"2026-01-31"}, true},
		{"boolean", 6, []string{"True"}, true},
		{"tilde", 7, nil, true},
		{"nothing", 8, nil, true},
		{"empty", 9, nil, true},
		{"list", 10, []string{"a", "7"}, true},
		{"block list", 11, []string{"b", "c"}, true},
		{"nested list", 15, nil, false},
		{"mapping", 16, nil, false},
		{"literal", 18, []string{"one\ntwo"}, true},
		{"folded", 21, []string{"one two"}, true},
		{"quoted", 24, []string{"two\tparts"}, true},
		{"anchor", 25, []string{"shared"}, true},
		{"alias", 26, []string{"shared"}, true},
		{"list of aliases", 27, []string{"shared", "shared"}, true},
		{"key", 28, []string{"1"}, true},
	}
	// "*k" is the key "key" again.
	if _, err := defaults.ParseText([]byte(front)); !errors.Is(err, doc.ErrFrontMatter) {
		t.Fatalf("a key twice through an alias: error %v", err)
	}
	valid := strings.Replace(front, "*k : 2\n", "other: *k\n", 1)
	want = append(want,
		doc.Property{"other", 29, []string{"key"}, true},
		doc.Property{"tagged", 30, nil, false},
		doc.Property{"7", 31, []string{"seven"}, true},
		doc.Property{"true", 32, []string{"yes"}, true},
		doc.Property{"<<", 33, []string{"no merge"}, true},
		doc.Property{"status", 36, []string{"active"}, true},
	)
	for name, raw := range map[string]string{
		"LF":              valid,
		"CRLF":            strings.ReplaceAll(valid, "\n", "\r\n"),
		"lone CR":         strings.ReplaceAll(valid, "\n", "\r"),
		"byte order mark": "\ufeff" + valid,
	} {
		for kind, parse := range map[string]func([]byte) (*doc.Document, error){"Markdown": defaults.ParseMarkdown, "text": defaults.ParseText} {
			got, err := parse([]byte(raw))
			if err != nil {
				t.Fatalf("%s, %s: %v", name, kind, err)
			}
			if !reflect.DeepEqual(got.Properties, want) {
				t.Errorf("%s, %s:\ngot  %+v\nwant %+v", name, kind, got.Properties, want)
			}
		}
	}
}

func TestPropertiesOfAnObsidianNote(t *testing.T) {
	t.Parallel()
	want := []doc.Property{{"owner", 2, []string{"crew"}, true}}
	// The second note has an unclear comment, so the file has no text.
	for _, body := range []string{"%%\na\n%%\n", "%%\n"} {
		file, _ := defaults.ParseFile("a.md", []byte("---\nowner: crew\n---\n"+body), true)
		if file.Document == nil || !reflect.DeepEqual(file.Properties, want) {
			t.Errorf("%q: %+v", body, file.Document)
		}
	}
}

// Properties trim the values. An alias can use the same value as a later key,
// and the key must keep its spaces.
func TestPropertiesDoNotChangeALaterKey(t *testing.T) {
	t.Parallel()
	for _, front := range []string{
		"note: &k \" status\"\n*k : active\n",
		"note: [&k \" sensitivity\"]\n*k : public\n",
		"&k \" a\": 1\nb: *k\n*k : 2\n",
	} {
		if d, err := defaults.ParseText([]byte("---\n" + front + "---\n")); d != nil || !errors.Is(err, doc.ErrFrontMatter) {
			t.Errorf("%q: document %+v, error %v, want ErrFrontMatter", front, d, err)
		}
	}
	got, err := defaults.ParseText([]byte("---\nx: &k \" a\"\n\"a\": 3\n*k : 2\n---\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []doc.Property{{"x", 2, []string{"a"}, true}, {"a", 3, []string{"3"}, true}, {" a", 4, []string{"2"}, true}}
	if !reflect.DeepEqual(got.Properties, want) {
		t.Errorf("got %+v, want %+v", got.Properties, want)
	}
}

// A copy of the list for each alias would take quadratic time and memory.
func TestPropertiesShareTheValuesOfAnAlias(t *testing.T) {
	t.Parallel()
	got, err := defaults.ParseText([]byte("---\na: &a [x, y]\nb: *a\nc: *a\n---\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range got.Properties[1:] {
		if len(p.Values) != 2 || &p.Values[0] != &got.Properties[0].Values[0] {
			t.Errorf("%s has a copy of the values: %q", p.Name, p.Values)
		}
	}
}

func TestPropertiesOfTooManyKeys(t *testing.T) {
	t.Parallel()
	var front strings.Builder
	front.WriteString("---\n")
	for i := range 100_000 {
		fmt.Fprintf(&front, "k%d: 1\n", i)
	}
	front.WriteString("---\n")
	if d, err := defaults.ParseText([]byte(front.String())); d != nil || !errors.Is(err, doc.ErrFrontMatter) {
		t.Errorf("error %v, want ErrFrontMatter", err)
	}
}
