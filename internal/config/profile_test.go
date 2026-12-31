package config_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/mikomiel/knowledge-guard/internal/config"
	"github.com/mikomiel/knowledge-guard/internal/doc"
)

func TestLoadProfilesAndPatterns(t *testing.T) {
	t.Parallel()
	// The profiles can stand after the sources. Two names can change places.
	got, err := config.Load(write(t, `index: a.db
sources:
  - name: a
    path: docs
    profile: vault
    include: ["**/*.md"]
    exclude: ["templates/**", "**/drafts/**"]
  - {name: b, path: notes}
profiles:
  - name: vault
    fields: {id: title, title: id, audience: visibility, status: status}
`))
	if err != nil {
		t.Fatal(err)
	}
	want := doc.Fields{"id": "title", "title": "id", "audience": "visibility", "status": "status"}
	a, b := got.Sources[0], got.Sources[1]
	if !reflect.DeepEqual(a.Fields, want) || b.Fields != nil {
		t.Errorf("fields %v and %v, want %v and none", a.Fields, b.Fields, want)
	}
	if !reflect.DeepEqual(a.Include, []string{"**/*.md"}) || !reflect.DeepEqual(a.Exclude, []string{"templates/**", "**/drafts/**"}) {
		t.Errorf("include %q, exclude %q", a.Include, a.Exclude)
	}
}

func TestLoadRefusesProfilesAndPatterns(t *testing.T) {
	t.Parallel()
	const source = "index: a.db\nsources: [{name: a, path: docs, profile: p}]\n"
	fields := func(f string) string { return source + "profiles: [{name: p, fields: " + f + "}]\n" }
	pattern := func(key, value string) string {
		return "index: a.db\nsources:\n  - name: a\n    path: docs\n    " + key + ": " + value + "\n"
	}
	tests := []struct{ name, text, want string }{
		{"unknown field", fields("{audiense: v}"), "line 3: profiles[0].fields.audiense: unknown key"},
		{"unknown key in a profile", source + "profiles: [{name: p, feilds: {}}]\n", "profiles[0].feilds: unknown key"},
		{"empty name", fields("{audience: ''}"), "profiles[0].fields.audience: must not be empty"},
		{"invisible name", fields(`{audience: "\u200b"}`), "profiles[0].fields.audience: must not be empty"},
		{"number as a name", fields("{audience: 1}"), "profiles[0].fields.audience: must be a string"},
		{"list of names", fields("{audience: [a, b]}"), "profiles[0].fields.audience: must be a string"},
		{"same name twice", fields("{audience: v, status: v}"), `profiles[0].fields.audience: the field status has the name "v"`},
		{"name of another field", fields("{title: status}"), `profiles[0].fields.title: the field status has the name "status"`},
		{"name like another field", fields("{id: Audience}"), `profiles[0].fields.id: the field audience has the name "audience"`},
		{"name in another Unicode form", fields(`{audience: "\u00e9", status: "e\u0301"}`), "profiles[0].fields.audience: the field status has the name"},
		{"no fields", source + "profiles: [{name: p}]\n", "profiles[0].fields: must name at least one field"},
		{"empty fields", fields("{}"), "profiles[0].fields: must name at least one field"},
		{"no name", source + "profiles: [{fields: {id: u}}]\n", "profiles[0].name: the key is missing"},
		{"two profiles", source + "profiles: [{name: p, fields: {id: u}}, {name: p, fields: {id: v}}]\n", "profiles[1].name: two profiles"},
		{"not a list of profiles", source + "profiles: {name: p}\n", "profiles: must be a list"},
		{"unknown profile", source, "line 2: sources[0].profile: no profile has the name p"},
		{"unused profile", "index: a.db\nsources: [{name: a, path: docs}]\nprofiles: [{name: p, fields: {id: u}}]\n", "line 3: profiles[0]: no source uses the profile p"},
		{"empty include", pattern("include", "[]"), "sources[0].include: must have at least one pattern"},
		{"empty exclude", pattern("exclude", "[]"), "sources[0].exclude: must have at least one pattern"},
		{"string for patterns", pattern("exclude", "a/**"), "sources[0].exclude: must be a list"},
		{"empty pattern", pattern("exclude", "['']"), "sources[0].exclude[0]: must not be empty"},
		{"leading slash", pattern("exclude", "[/a]"), "line 5: sources[0].exclude[0]: the pattern has a slash"},
		{"trailing slash", pattern("exclude", "[a/]"), "sources[0].exclude[0]: the pattern has a slash"},
		{"empty part", pattern("include", "[b, a//b]"), "sources[0].include[1]: the pattern has a slash"},
		{"two dots", pattern("include", "[a/../b]"), "sources[0].include[0]: a part cannot be"},
		{"one dot", pattern("exclude", "[./a]"), "sources[0].exclude[0]: a part cannot be"},
		{"backslash", pattern("exclude", `['a\b']`), "sources[0].exclude[0]: write /"},
		{"stars in a part", pattern("exclude", "['a**']"), "sources[0].exclude[0]: ** must be a whole part"},
		{"three stars", pattern("exclude", "['***']"), "sources[0].exclude[0]: ** must be a whole part"},
		{"class with !", pattern("exclude", "['[!a]/**']"), "sources[0].exclude[0]: write [^a] and not [!a]"},
		{"empty range", pattern("exclude", "['[z-a]*.md']"), "sources[0].exclude[0]: a range such as [z-a] is empty"},
		{"empty range later", pattern("exclude", "['[a-c][^x0-9z-y]/**']"), "sources[0].exclude[0]: a range such as [z-a] is empty"},
		{"open class", pattern("exclude", "['a/b*[']"), "sources[0].exclude[0]: a class has no ]"},
		{"range without an end", pattern("exclude", "['[a-]']"), "sources[0].exclude[0]: a range such as [a-] has no end"},
		{"class with a leading -", pattern("exclude", "['[-a]']"), "sources[0].exclude[0]: a class cannot have a -"},
		{"empty class", pattern("include", "['[]']"), "sources[0].include[0]: a class is empty"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			file := write(t, tc.text)
			_, err := config.Load(file)
			if err == nil || !strings.HasPrefix(err.Error(), file+": ") || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Load() = %v, want an error with the file and %q", err, tc.want)
			}
		})
	}
}

func TestFingerprintOfProfilesAndPatterns(t *testing.T) {
	t.Parallel()
	options := func() *config.Config {
		c := example()
		c.Sources[0].Fields = doc.Fields{"audience": "visibility"}
		c.Sources[0].Include = []string{"a/**", "b/**"}
		c.Sources[0].Exclude = []string{"c/**"}
		return c
	}
	plain, want := example().Fingerprint(), options().Fingerprint()

	c := example()
	c.Sources[0].Fields = doc.Fields{"title": "title"}
	if c.Fingerprint() != plain {
		t.Error("a field with its default name changed the fingerprint")
	}
	c = options()
	c.Sources[0].Include = []string{"b/**", "a/**"}
	if c.Fingerprint() != want {
		t.Error("the order of the patterns changed the fingerprint")
	}

	for name, change := range map[string]func(*config.Config){
		"no options":    func(c *config.Config) { c.Sources[0] = example().Sources[0] },
		"another name":  func(c *config.Config) { c.Sources[0].Fields = doc.Fields{"audience": "access"} },
		"another field": func(c *config.Config) { c.Sources[0].Fields = doc.Fields{"status": "visibility"} },
		"no fields":     func(c *config.Config) { c.Sources[0].Fields = nil },
		"include":       func(c *config.Config) { c.Sources[0].Include = []string{"a/**"} },
		"exclude":       func(c *config.Config) { c.Sources[0].Exclude = nil },
		"include for exclude": func(c *config.Config) {
			s := &c.Sources[0]
			s.Include, s.Exclude = s.Exclude, s.Include
		},
		"another source": func(c *config.Config) {
			s, o := &c.Sources[0], &c.Sources[1]
			o.Fields, o.Include, o.Exclude = s.Fields, s.Include, s.Exclude
			s.Fields, s.Include, s.Exclude = nil, nil, nil
		},
	} {
		c := options()
		change(c)
		if c.Fingerprint() == want {
			t.Errorf("%s: the fingerprint did not change", name)
		}
	}
}

func TestObsidianSyntax(t *testing.T) {
	t.Parallel()
	load := func(syntax string) (*config.Config, error) {
		return config.Load(write(t, "index: a.db\nsources:\n  - {name: a, path: docs, syntax: "+syntax+"}\n  - {name: b, path: notes}\n"))
	}
	if c, err := load("obsidian"); err != nil || !c.Sources[0].Obsidian || c.Sources[1].Obsidian {
		t.Errorf("Load() = %+v, %v, want only the first source with the syntax", c, err)
	}
	for syntax, want := range map[string]string{
		"other":      "line 3: sources[0].syntax: must be obsidian",
		"[obsidian]": "sources[0].syntax: must be a string",
	} {
		if _, err := load(syntax); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: Load() error = %v, want %q", syntax, err, want)
		}
	}
	first, second := example(), example()
	first.Sources[0].Obsidian, second.Sources[1].Obsidian = true, true
	prints := map[string]bool{example().Fingerprint(): true, first.Fingerprint(): true, second.Fingerprint(): true}
	if len(prints) != 3 {
		t.Errorf("%d fingerprints, want 3", len(prints))
	}
}
