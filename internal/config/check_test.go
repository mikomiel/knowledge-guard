package config_test

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/mikomiel/lorecite/internal/config"
)

const checked = "index: a.db\nsources:\n  - name: a\n    path: docs\n    check:\n"

func TestLoadCheck(t *testing.T) {
	t.Parallel()
	got, err := config.Load(write(t, checked+`      rules: {link-anchor: false, field-value: false, link-target: true}
      ignore_links: ["generated/**"]
      front_matter:
        - include: ["runbooks/**"]
          exclude: ["runbooks/old/**"]
          fields:
            status: {required: true, allow: [draft, active]}
            owner: {required: false}
            reviewed: {pattern: '\d{4}-\d{2}-\d{2}'}
        - fields: {kind: {pattern: 'a|b'}}
  - {name: b, path: notes}
`))
	if err != nil {
		t.Fatal(err)
	}
	a := got.Sources[0].Check
	if want := map[string]bool{"link-anchor": true, "field-value": true}; !reflect.DeepEqual(a.Off, want) {
		t.Errorf("Off = %v, want %v", a.Off, want)
	}
	if !reflect.DeepEqual(got.Sources[1].Check, config.Check{}) {
		t.Errorf("Check of the other source = %+v, want the zero value", got.Sources[1].Check)
	}
	for path, want := range map[string]bool{"generated/a.md": true, "generated/b/c.png": true, "a.md": false} {
		if a.Ignores(path) != want {
			t.Errorf("Ignores(%q) = %t, want %t", path, !want, want)
		}
	}
	if got.Sources[1].Check.Ignores("a.md") {
		t.Error("Ignores() without a pattern ignores a link")
	}
	if len(a.FrontMatter) != 2 || len(a.FrontMatter[0].Fields) != 3 || len(a.FrontMatter[1].Fields) != 1 {
		t.Fatalf("FrontMatter = %+v", a.FrontMatter)
	}
	runbooks, all := a.FrontMatter[0], a.FrontMatter[1]
	for path, want := range map[string][2]bool{
		"runbooks/a.md": {true, true}, "runbooks/old/a.md": {false, true}, "a.md": {false, true},
	} {
		if got := [2]bool{runbooks.Selects(path), all.Selects(path)}; got != want {
			t.Errorf("Selects(%q) = %v, want %v", path, got, want)
		}
	}
	status, owner, reviewed := runbooks.Fields[0], runbooks.Fields[1], runbooks.Fields[2]
	if want := (config.FieldRule{Name: "status", Required: true, Allow: []string{"draft", "active"}}); !reflect.DeepEqual(status, want) {
		t.Errorf("first field = %+v, want %+v", status, want)
	}
	if !reflect.DeepEqual(owner, config.FieldRule{Name: "owner"}) || reviewed.Name != "reviewed" {
		t.Errorf("fields %+v and %+v, want the order of the file", owner, reviewed)
	}
	for value, want := range map[string]bool{"2026-01-31": true, "on 2026-01-31": false, "2026-01-31\n": false} {
		if reviewed.Pattern.MatchString(value) != want {
			t.Errorf("date pattern on %q = %t, want %t", value, !want, want)
		}
	}
	// Both sides of an alternative are bound to the start and the end.
	for value, want := range map[string]bool{"a": true, "b": true, "ax": false, "xb": false} {
		if all.Fields[0].Pattern.MatchString(value) != want {
			t.Errorf("a|b on %q = %t, want %t", value, !want, want)
		}
	}
}

func TestLoadRefusesCheck(t *testing.T) {
	t.Parallel()
	fields := func(f string) string { return checked + "      front_matter:\n        - fields: " + f + "\n" }
	const at = "line 7: sources[0].check.front_matter[0].fields"
	tests := []struct{ name, text, want string }{
		{"not a mapping", "index: a.db\nsources: [{name: a, path: docs, check: true}]\n", "line 2: sources[0].check: must be a mapping"},
		{"unknown key in check", checked + "      ignore: []\n", "line 6: sources[0].check.ignore: unknown key"},
		{"unknown rule", checked + "      rules: {link-taget: false}\n", "line 6: sources[0].check.rules.link-taget: unknown key"},
		{"rule twice", checked + "      rules:\n        link-anchor: false\n        link-anchor: true\n", "line 8: sources[0].check.rules.link-anchor: duplicate key"},
		{"rule without a boolean", checked + "      rules: {link-anchor: off}\n", "line 6: sources[0].check.rules.link-anchor: must be true or false"},
		{"wrong pattern to ignore", checked + "      ignore_links: [a//b]\n", "line 6: sources[0].check.ignore_links[0]: the pattern has a slash"},
		{"no pattern to ignore", checked + "      ignore_links: []\n", "line 6: sources[0].check.ignore_links: must have at least one pattern"},
		{"mapping for front_matter", checked + "      front_matter: {}\n", "line 6: sources[0].check.front_matter: must be a list"},
		{"unknown key in an entry", checked + "      front_matter:\n        - feilds: {}\n", "line 7: sources[0].check.front_matter[0].feilds: unknown key"},
		{"wrong include", checked + "      front_matter:\n        - include: ['/a']\n", "line 7: sources[0].check.front_matter[0].include[0]: "},
		{"wrong exclude", checked + "      front_matter:\n        - exclude: ['[']\n", "line 7: sources[0].check.front_matter[0].exclude[0]: a class has no ]"},
		{"no fields", checked + "      front_matter:\n        - include: [a]\n", at + ": the key is missing"},
		{"empty fields", fields("{}"), at + ": must name at least one field"},
		{"list of fields", fields("[owner]"), at + ": must be a mapping"},
		{"field twice", fields("{owner: {required: true}, owner: {required: true}}"), at + ".owner: duplicate key"},
		{"field in two spellings", fields("{owner: {required: true}, Owner: {allow: [a]}}"), at + `.Owner: the same field as "owner"`},
		{"field without a name", fields("{' ': {required: true}}"), at + ": the name of a field must not be empty"},
		{"field without a mapping", fields("{owner: true}"), at + ".owner: must be a mapping"},
		{"field without a key", fields("{owner: {}}"), at + ".owner: must have required, allow or pattern"},
		{"unknown key in a field", fields("{owner: {require: true}}"), at + ".owner.require: unknown key"},
		{"required without a boolean", fields("{owner: {required: 1}}"), at + ".owner.required: must be true or false"},
		{"empty allow", fields("{owner: {allow: []}}"), at + ".owner.allow: must have at least one value"},
		{"number in allow", fields("{owner: {allow: [1]}}"), at + ".owner.allow[0]: must be a string"},
		{"wrong expression", fields("{owner: {pattern: '(hunter2'}}"), at + ".owner.pattern: not a regular expression: missing closing )"},
		{"expression that closes the group", fields("{owner: {pattern: 'a)|(b'}}"), at + ".owner.pattern: not a regular expression: unexpected )"},
		{"expression that opens a quote", fields(`{owner: {pattern: '\Qa'}}`), at + ".owner.pattern: not a regular expression: missing closing )"},
		{"empty expression", fields("{owner: {pattern: ''}}"), at + ".owner.pattern: must not be empty"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := config.Load(write(t, tc.text))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load() = %v, want an error with %q", err, tc.want)
			}
			// A value can be a secret in the wrong place.
			if strings.Contains(err.Error(), "hunter2") {
				t.Errorf("Load() = %v, the error repeats the expression", err)
			}
		})
	}
}

// A changed check setting must not make the index stale.
func TestFingerprintWithoutCheck(t *testing.T) {
	t.Parallel()
	const plain = "index: a.db\nsources:\n  - name: a\n    path: docs\n"
	file := write(t, plain)
	fingerprint := func(text string) string {
		t.Helper()
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := config.Load(file)
		if err != nil {
			t.Fatal(err)
		}
		return c.Fingerprint()
	}
	want := fingerprint(plain)
	entry := func(e string) string { return "{front_matter: [" + e + "]}" }
	for _, check := range []string{
		"{}",
		"{rules: {link-anchor: false}}",
		"{ignore_links: [a]}",
		entry("{fields: {a: {required: true}}}"),
		entry("{include: [b], fields: {a: {required: true}}}"),
		entry("{exclude: [b], fields: {a: {required: true}}}"),
		entry("{fields: {a: {allow: [b]}}}"),
		entry("{fields: {a: {pattern: b}}}"),
	} {
		text := plain + "    check: " + check + "\n"
		if fingerprint(text) != want {
			t.Errorf("check: %s changed the fingerprint", check)
		}
		if fingerprint(text+"    exclude: [b]\n") == want {
			t.Errorf("check: %s: exclude of the source did not change the fingerprint", check)
		}
	}
}
