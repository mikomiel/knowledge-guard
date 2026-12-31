package check_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mikomiel/lorecite/internal/config"
	"github.com/mikomiel/lorecite/internal/doc"
)

func TestRunFields(t *testing.T) {
	t.Parallel()
	const (
		empty   = "field-required: the field is missing or empty"
		noText  = "field-value: the value is not a text or a list of texts"
		refused = "field-value: the value is not one of the allowed values"
		noMatch = "field-value: the value does not match the pattern"
	)
	required := config.FieldRule{Name: "owner", Required: true}
	allow := config.FieldRule{Name: "owner", Allow: []string{"crew", "7", "2026-01-31"}}
	pattern := config.FieldRule{Name: "owner", Pattern: regexp.MustCompile(`^(?:\d{4}-\d{2}-\d{2}|7)$`)}
	both := config.FieldRule{Name: "owner", Allow: []string{"crew"}, Pattern: regexp.MustCompile(`^(?:\d+)$`)}
	for _, tc := range []struct {
		rule        config.FieldRule
		front, want string // without a front matter for "-"
	}{
		{required, "a: 1\nowner: crew\n", ""},
		{required, "a: 1\nowner: [~, crew]\n", ""},
		{required, "-", "1 " + empty},
		{required, "a: 1\nb: 2\n", "1 " + empty},
		{required, "a: 1\nowner:\n", "3 " + empty},
		{required, "a: 1\nowner: ''\n", "3 " + empty},
		{required, "a: 1\nowner: [~]\n", "3 " + empty},
		{required, "a: 1\nowner: {name: crew}\n", "3 " + noText},
		{required, "a: 1\nowner: [[crew]]\n", "3 " + noText},

		{allow, "a: 1\n", ""},
		{allow, "owner:\n", ""},
		{allow, "owner: crew\n", ""},
		{allow, "owner: 7\n", ""},
		{allow, "owner: 2026-01-31\n", ""},
		{allow, "owner: [crew, 7]\n", ""},
		{allow, "owner: Crew\n", "2 " + refused},
		{allow, "owner: {}\n", "2 " + noText},
		{allow, "a: 1\n\nowner: [crew, office, board]\n", "4 " + refused},

		{pattern, "owner: 2026-01-31\n", ""},
		{pattern, "owner: 7\n", ""},
		{pattern, "owner: [7, 2026-01-31]\n", ""},
		{pattern, "owner: 07\n", "2 " + noMatch},
		{pattern, "owner: [7, crew]\n", "2 " + noMatch},

		// Both must fit, and one field gives one finding.
		{both, "owner: crew\n", "2 " + noMatch},
		{both, "owner: office\n", "2 " + refused},

		// Two spellings of a key are one field.
		{required, "Owner: crew\n", ""},
		{required, "Owner:\nowner: crew\n", ""},
		{required, "a: 1\nOwner:\nowner:\n", "3 " + empty},
		{allow, "owner: crew\nOWNER: office\nOwner: board\n", "3 " + refused},
		{allow, "owner: &a [crew]\nOWNER: *a\nOwner: office\n", "4 " + refused},
	} {
		text := "---\n" + tc.front + "---\n"
		if tc.front == "-" {
			text = "text\n"
		}
		for _, name := range []string{"a.md", "a.txt"} {
			dir := t.TempDir()
			write(t, dir, map[string]string{name: text})
			report := runCheck(t, config.Source{Name: "book", Path: dir,
				Check: config.Check{FrontMatter: []config.FrontMatter{{Fields: []config.FieldRule{tc.rule}}}}})
			var got []string
			for _, f := range report.Findings {
				if f.Subject != "owner" || f.Path != name {
					t.Errorf("%q: finding %+v", tc.front, f)
				}
				got = append(got, fmt.Sprintf("%d %s: %s", f.Line, f.Rule, f.Message))
			}
			if strings.Join(got, "\n") != tc.want || report.Incomplete {
				t.Errorf("%s: %q: %q, want %q", name, tc.front, got, tc.want)
			}
		}
	}
}

func TestRunFieldsOfSomeDocuments(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"runbooks/a.md":     "---\nstate: x\n---\n[a](gone.md)\n",
		"runbooks/old/b.md": "---\nstate: x\n---\n",
		"runbooks/c.md":     "---\nstatus: draft\n---\n", // hidden
		"d.md":              "",
	})
	owner := config.FieldRule{Name: "Owner", Required: true}
	state := config.FieldRule{Name: "state", Allow: []string{"y"}}
	source := config.Source{Name: "book", Path: dir, Check: config.Check{FrontMatter: []config.FrontMatter{
		{Fields: []config.FieldRule{state}},
		{Include: []string{"runbooks/**"}, Exclude: []string{"runbooks/old/**"}, Fields: []config.FieldRule{owner, state}},
	}}}
	expect(t, runCheck(t, source), 3, 0,
		"book:runbooks/a.md:1 field-required Owner",
		"book:runbooks/a.md:2 field-value state",
		"book:runbooks/a.md:4 link-target gone.md",
		"book:runbooks/old/b.md:2 field-value state",
	)
	source.Check.Off = map[string]bool{"field-value": true}
	expect(t, runCheck(t, source), 3, 0, "book:runbooks/a.md:1 field-required Owner", "book:runbooks/a.md:4 link-target gone.md")
	source.Check.Off["field-required"], source.Check.Off["link-target"] = true, true
	expect(t, runCheck(t, source), 3, 0)

	// The rule names the key of the file and not the field of the program.
	source.Check.Off = nil
	source.Fields = doc.Fields{"title": "state"}
	source.Check.FrontMatter = []config.FrontMatter{{Fields: []config.FieldRule{{Name: "title", Required: true}, state}}}
	source.Include = []string{"runbooks/old/**"}
	expect(t, runCheck(t, source), 1, 0, "book:runbooks/old/b.md:1 field-required title", "book:runbooks/old/b.md:2 field-value state")
}

// Aliases let a front matter below the limit of 64 KiB name one long value many
// times. Without shared work, each of these files takes many times the limit. This
// test is not parallel, as TestResolveTime.
func TestRunTimeOfAliases(t *testing.T) {
	const size = 63 << 10
	// Each key is owner for doc.SameName: the zero width characters stand for a number.
	key := func(i int) string {
		return `"owner` + strings.NewReplacer("0", "\u200b", "1", "\u200c").Replace(fmt.Sprintf("%b", i)) + `"`
	}
	fill := func(b *strings.Builder, limit int, line func(i int) string) {
		for i := 0; b.Len() < limit; i++ {
			b.WriteString(line(i))
		}
	}
	var manyKeys, longText, manyLists strings.Builder
	manyKeys.WriteString("list: &a [")
	fill(&manyKeys, size/2, func(i int) string { return fmt.Sprintf("%d,", i) })
	manyKeys.WriteString("]\n")
	fill(&manyKeys, size, func(i int) string { return key(i) + ": *a\n" })
	text := "text: &a " + strings.Repeat("1", size/2) + "\n"
	// With some other values, a map compares or hashes the long one again for each alias.
	longText.WriteString(text + "owner: [1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,")
	fill(&longText, size, func(int) string { return "*a," })
	longText.WriteString("]\n")
	manyLists.WriteString(text)
	fill(&manyLists, size, func(i int) string { return key(i) + ": [*a]\n" })

	all := []string{strings.Repeat("1", size/2)}
	for i := range size {
		all = append(all, fmt.Sprint(i))
	}
	var rules []config.FrontMatter
	for i := range 200 {
		rules = append(rules, config.FrontMatter{Fields: []config.FieldRule{
			{Name: "owner", Required: true, Pattern: regexp.MustCompile(fmt.Sprintf(`^(?:(\d|x{%d})*)$`, i+1))}}})
	}
	rules = append(rules, config.FrontMatter{Fields: []config.FieldRule{{Name: "owner", Allow: all}}})
	for name, front := range map[string]string{"many keys": manyKeys.String(), "long text": longText.String(), "many lists": manyLists.String()} {
		dir := t.TempDir()
		write(t, dir, map[string]string{"a.md": "---\n" + front + "---\n"})
		start := time.Now()
		report := runCheck(t, config.Source{Name: "book", Path: dir, Check: config.Check{FrontMatter: rules}})
		took := time.Since(start)
		t.Logf("%s: %s", name, took)
		if report.Incomplete || report.Documents != 1 || len(report.Findings) > 0 {
			t.Errorf("%s: %+v", name, report)
		}
		if took > timeLimit/4 {
			t.Errorf("%s: more than %s: %s", name, timeLimit/4, took)
		}
	}
}
