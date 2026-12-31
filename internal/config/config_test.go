package config_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mikomiel/lorecite/internal/config"
	"github.com/mikomiel/lorecite/internal/policy"
)

// write makes a directory with the sources "docs" and "notes", and a file "file".
func write(t *testing.T, text string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"docs", "notes"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{"file": "", "lorecite.yaml": text} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "lorecite.yaml")
}

func TestLoad(t *testing.T) {
	t.Parallel()
	// The form of the configurations in tests/bench.
	file := write(t, `index: index.db
sources:
  - name: handbook
    path: 'docs'
    git: true
  - name: vault
    path: ./notes
    drift: {minimum: 1000000}
policy:
  audience: {allow: []}
  status: {allow: [active, "2"], required: true}
  sensitivity: {allow: [public], required: false}
`)
	dir := filepath.Dir(file)
	real, err := filepath.EvalSymlinks(dir) // On macOS, the temporary directory is behind a link.
	if err != nil {
		t.Fatal(err)
	}
	rules := policy.Config{
		Status:      policy.Filter{Allow: []string{"active", "2"}, Required: true},
		Sensitivity: policy.Filter{Allow: []string{"public"}},
	}
	want := &config.Config{
		Index: filepath.Join(real, "index.db"),
		Sources: []config.Source{
			{Name: "handbook", Path: filepath.Join(dir, "docs"), Git: true, Policy: rules, Drift: config.Drift{Percent: 30, Minimum: 20}},
			{Name: "vault", Path: filepath.Join(dir, "notes"), Policy: rules, Drift: config.Drift{Percent: 30, Minimum: 1000000}},
		},
		Policy: rules,
	}
	got, err := config.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Load() = %+v, want %+v", got, want)
	}
}

func TestLoadWithoutPolicy(t *testing.T) {
	t.Parallel()
	got, err := config.Load(write(t, "index: a.db\nsources: [{name: a, path: docs}]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Policy, policy.Config{}) {
		t.Errorf("Policy = %+v, want the zero value", got.Policy)
	}
}

func TestLoadRefuses(t *testing.T) {
	t.Parallel()
	const valid = "index: a.db\nsources: [{name: a, path: docs}]\n"
	const source = "index: a.db\nsources:\n  - name: a\n    path: docs\n"
	tests := []struct{ name, text, want string }{
		{"empty file", "", "lorecite.yaml: the file has no settings: write index and sources, see https://"},
		{"only a comment", "# index: a.db\n", "the file has no settings"},
		{"two documents", valid + "---\n" + valid, "multiple"},
		{"not a mapping", "- index\n", "line 1: the file must be a mapping"},
		{"unknown key", valid + "indx: b\n", "line 3: indx: unknown key"},
		{"unknown key in a source", "index: a.db\nsources:\n  - name: a\n    path: docs\n    gti: true\n", "line 5: sources[0].gti: unknown key"},
		{"unknown key in a filter", valid + "policy:\n  status: {alow: [a]}\n", "line 4: policy.status.alow: unknown key"},
		{"merge key", valid + "policy: {<<: {status: {required: true}}}\n", "unknown key"},
		{"duplicate key", valid + "index: b.db\n", "line 3: index: duplicate key"},
		{"duplicate key in the policy", valid + "policy:\n  status: {}\n  status: {}\n", "line 5: policy.status: duplicate key"},
		{"anchor that is not there", "index: *hunter2\n", "line 1: write a value that starts with * in quotes"},
		{"no index", "sources: [{name: a, path: docs}]\n", "index: the key is missing"},
		{"empty index", "index: ''\n", "line 1: index: must not be empty"},
		{"no sources", "index: a.db\n", "sources: the key is missing"},
		{"empty sources", "index: a.db\nsources: []\n", "line 2: sources: must be a list"},
		{"no name", "index: a.db\nsources: [{path: docs}]\n", "sources[0].name"},
		{"wrong name", "index: a.db\nsources: [{name: A, path: docs}]\n", "line 2: sources[0].name"},
		{"name with a newline", "index: a.db\nsources: [{name: \"a\\n\", path: docs}]\n", "sources[0].name"},
		{"same name", "index: a.db\nsources: [{name: a, path: docs}, {name: a, path: notes}]\n", "sources[1].name: two sources"},
		{"no path", "index: a.db\nsources: [{name: a}]\n", "sources[0].path: the key is missing"},
		{"missing directory", "index: a.db\nsources: [{name: a, path: gone}]\n", "line 2: sources[0].path"},
		{"file as a source", "index: a.db\nsources: [{name: a, path: file}]\n", "sources[0].path: not a directory"},
		{"git is not a boolean", "index: a.db\nsources: [{name: a, path: docs, git: null}]\n", "sources[0].git: must be true or false"},
		{"negative percent", source + "    drift: {percent: -1}\n", "line 5: sources[0].drift.percent: must be a whole number from 0 to 1000000"},
		{"large minimum", source + "    drift: {minimum: 1000001}\n", "line 5: sources[0].drift.minimum: must be a whole number from 0 to 1000000"},
		{"fraction for a number", source + "    drift: {percent: 1.5}\n", "line 5: sources[0].drift.percent: must be a whole number from 0 to 1000000"},
		{"string for a number", source + "    drift: {percent: '30'}\n", "line 5: sources[0].drift.percent: must be a whole number from 0 to 1000000"},
		{"null for a number", source + "    drift: {minimum: }\n", "line 5: sources[0].drift.minimum: must be a whole number from 0 to 1000000"},
		{"unknown key in drift", source + "    drift: {max: 2}\n", "line 5: sources[0].drift.max: unknown key"},
		{"number for drift", source + "    drift: 30\n", "line 5: sources[0].drift: must be a mapping"},
		{"old key for the audiences", valid + "policy: {allow_audiences: [crew]}\n", "line 3: policy.allow_audiences: unknown key"},
		{"null for the audience", valid + "policy: {audience: }\n", "line 3: policy.audience: must be a mapping"},
		{"list for the audience", valid + "policy: {audience: []}\n", "line 3: policy.audience: must be a mapping"},
		{"string for the audience", valid + "policy: {audience: crew}\n", "line 3: policy.audience: must be a mapping"},
		{"string for a list", valid + "policy: {audience: {allow: crew}}\n", "line 3: policy.audience.allow: must be a list"},
		{"null for the audiences", valid + "policy: {audience: {allow: }}\n", "line 3: policy.audience.allow: must be a list"},
		{"unknown key in the audience", valid + "policy: {audience: {alow: [a]}}\n", "line 3: policy.audience.alow: unknown key"},
		{"required audience", valid + "policy:\n  audience:\n    allow: [a]\n    required: true\n", "line 6: policy.audience.required: no such setting"},
		{"audience not required", valid + "policy: {audience: {required: false}}\n", "line 3: policy.audience.required: no such setting"},
		{"null for a list", valid + "policy: {status: {allow: }}\n", "policy.status.allow: must be a list"},
		{"null for required", valid + "policy: {status: {required: }}\n", "policy.status.required: must be true or false"},
		{"number in a list", valid + "policy: {status: {allow: [2]}}\n", "policy.status.allow[0]: must be a string"},
		{"empty value", valid + "policy: {status: {allow: ['']}}\n", "policy.status.allow[0]: must not be empty"},
		{"duplicate value", valid + "policy: {status: {allow: [a, a]}}\n", "policy.status.allow[1]: duplicate value"},
		{"index is a document", "index: docs/index.md\nsources: [{name: a, path: docs}]\n", "index: the file would be a document of the source a"},
		{"index is the configuration", "index: ./lorecite.yaml\nsources: [{name: a, path: docs}]\n", "index: the file is this configuration"},
		{"index is a directory", "index: docs\nsources: [{name: a, path: docs}]\n", "index: not a regular file"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := config.Load(write(t, tc.text))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Load() = %v, want an error with %q", err, tc.want)
			}
		})
	}
}

// The caller can use the index path only when it passed every check.
func TestMissingSourceDirectory(t *testing.T) {
	t.Parallel()
	const sources = "\nsources:\n  - {name: a, path: docs}\n  - {name: b, path: gone}\n"
	c, err := config.Load(write(t, "index: a.db"+sources))
	if err == nil || !strings.Contains(err.Error(), "line 4: sources[1].path: ") || c == nil || filepath.Base(c.Index) != "a.db" {
		t.Errorf("Load() = %+v, %v, want a configuration and an error", c, err)
	}
	for _, index := range []string{"docs", "lorecite.yaml", "docs/a.md"} {
		if c, err := config.Load(write(t, "index: "+index+sources)); c != nil || err == nil || !strings.Contains(err.Error(), "index: ") {
			t.Errorf("index %s: Load() = %+v, %v, want only an error of the index", index, c, err)
		}
	}
}

func TestIndexInsideSource(t *testing.T) {
	t.Parallel()
	for _, index := range []string{"docs/index.db", "docs/.cache/index.md", "docs-index.md"} {
		if _, err := config.Load(write(t, "index: "+index+"\nsources: [{name: a, path: docs}]\n")); err != nil {
			t.Errorf("index %s: %v", index, err)
		}
	}

	for _, index := range []string{"link/index.md", "link/new/deep/index.md"} {
		file := write(t, "index: "+index+"\nsources: [{name: a, path: docs}]\n")
		if err := os.Symlink("docs", filepath.Join(filepath.Dir(file), "link")); err != nil {
			t.Skip(err)
		}
		if _, err := config.Load(file); err == nil {
			t.Errorf("Load() accepts the index file %s that is in the source through a link", index)
		}
	}

	file := write(t, "index: link/index.md\nsources: [{name: a, path: docs}]\n")
	deep := filepath.Join(filepath.Dir(file), "docs", "deep")
	if err := os.Mkdir(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(deep, filepath.Join(filepath.Dir(file), "link")); err != nil {
		t.Skip(err)
	}
	if _, err := config.Load(file); err == nil {
		t.Error("Load() accepts an index file in a subdirectory of the source through a link")
	}

	// On a file system that ignores the case, both names are the same directory.
	file = write(t, "index: DOCS/index.md\nsources: [{name: a, path: docs}]\n")
	_, err := os.Stat(filepath.Join(filepath.Dir(file), "DOCS"))
	same := err == nil
	if _, err := config.Load(file); (err != nil) != same {
		t.Errorf("Load() with another case = %v, same directory: %t", err, same)
	}
}

func TestLinkInThePathOfTheIndex(t *testing.T) {
	t.Parallel()
	other := t.TempDir()
	link := func(index, name, target string, checkout bool) error {
		file := write(t, "index: "+index+"\nsources: [{name: a, path: docs}]\n")
		if err := os.Symlink(target, filepath.Join(filepath.Dir(file), name)); err != nil {
			t.Skip(err)
		}
		if checkout {
			if err := os.Mkdir(filepath.Join(filepath.Dir(file), ".git"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		_, err := config.Load(file)
		return err
	}
	missing := filepath.Join(other, "missing")
	for _, tc := range []struct{ index, name, target string }{
		{"cache/index.db", "cache", other}, {"cache/new/index.db", "cache", other}, {"cache/index.db", "cache", missing},
	} {
		if err := link(tc.index, tc.name, tc.target, true); err == nil || !strings.Contains(err.Error(), "link in a Git checkout") {
			t.Errorf("index %s, link to %s: Load() = %v", tc.index, tc.target, err)
		}
	}
	if err := link("cache/new/index.db", "cache", other, false); err != nil {
		t.Errorf("a link outside a checkout: %v", err)
	}
	// A build would replace the link and leave the target.
	if err := link("docs/index.md", filepath.Join("docs", "index.md"), missing, false); err == nil {
		t.Error("Load() accepts a link as the index file")
	}
	if err := link("index.db", "index.db", missing, false); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("a link as the index file: Load() = %v", err)
	}
}

func TestIsDocument(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]bool{
		"a.md": true, "a/b.MARKDOWN": true, "a.b/c.mdx": true, "ł.Txt": true,
		"a.rst": false, "md": false, ".md": false, ".git/a.md": false, "a/.obsidian/b.md": false, "a/.b.md": false,
	} {
		if got := config.IsDocument(path); got != want {
			t.Errorf("IsDocument(%q) = %t, want %t", path, got, want)
		}
	}
}

func example() *config.Config {
	rules := func() policy.Config {
		return policy.Config{
			AllowAudiences: []string{"crew", "office"},
			Status:         policy.Filter{Allow: []string{"active", "draft"}},
		}
	}
	return &config.Config{
		Index: "/data/index.db",
		Sources: []config.Source{
			{Name: "handbook", Path: "/data/handbook", Git: true, Policy: rules()},
			{Name: "vault", Path: "/data/vault", Policy: rules()},
		},
		Policy: rules(),
	}
}

func TestFingerprint(t *testing.T) {
	t.Parallel()
	// Another value here makes every index of a released version unusable.
	const want = "0f9f4cba33ea0d53c192f45a1175a318a5e4014432c02d8ced8408fde5d2e1ef"
	if got := example().Fingerprint(); got != want {
		t.Errorf("Fingerprint() = %s, want %s", got, want)
	}

	same := map[string]func(*config.Config){
		"index":             func(c *config.Config) { c.Index = "/other.db" },
		"order of allow":    func(c *config.Config) { c.Policy.Status.Allow = []string{"draft", "active"} },
		"order in a source": func(c *config.Config) { c.Sources[0].Policy.Status.Allow = []string{"draft", "active"} },
		"drift":             func(c *config.Config) { c.Sources[0].Drift = config.Drift{Percent: 1, Minimum: 2} },
		"empty list":        func(c *config.Config) { c.Policy.Sensitivity.Allow = []string{} },
	}
	other := map[string]func(*config.Config){
		"name":                       func(c *config.Config) { c.Sources[0].Name = "book" },
		"path":                       func(c *config.Config) { c.Sources[0].Path = "/data/book" },
		"git":                        func(c *config.Config) { c.Sources[0].Git = false },
		"fewer sources":              func(c *config.Config) { c.Sources = c.Sources[:1] },
		"audience":                   func(c *config.Config) { c.Policy.AllowAudiences = []string{"crew"} },
		"joined audiences":           func(c *config.Config) { c.Policy.AllowAudiences = []string{"crewoffice"} },
		"required":                   func(c *config.Config) { c.Policy.Status.Required = true },
		"value in a filter":          func(c *config.Config) { c.Policy.Status.Allow = []string{"active"} },
		"policy of the first source": func(c *config.Config) { c.Sources[0].Policy.AllowAudiences = nil },
		"policy of the last source":  func(c *config.Config) { c.Sources[1].Policy.AllowAudiences = nil },
		"another filter": func(c *config.Config) {
			c.Policy.Status, c.Policy.Sensitivity = c.Policy.Sensitivity, c.Policy.Status
		},
	}
	for name, change := range same {
		c := example()
		change(c)
		if c.Fingerprint() != want {
			t.Errorf("%s: the fingerprint changed", name)
		}
	}
	for name, change := range other {
		c := example()
		change(c)
		if c.Fingerprint() == want {
			t.Errorf("%s: the fingerprint did not change", name)
		}
	}
	c := example()
	c.Policy.Status.Allow = []string{"draft", "active"}
	c.Fingerprint()
	if c.Policy.Status.Allow[0] != "draft" {
		t.Error("Fingerprint() changed the configuration")
	}
}

// What the policy of a source leaves out must never show more.
func TestSourcePolicy(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	load := func(own string) (*config.Config, error) {
		file := filepath.Join(dir, "lorecite.yaml")
		text := "index: index.db\nsources:\n  - {name: notes, path: .}\n  - {name: own, path: ., policy: " + own + "}\n" +
			"policy:\n  audience: {allow: [crew]}\n  status: {allow: [active], required: true}\n  sensitivity: {allow: [public]}\n"
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return config.Load(file)
	}
	required := policy.Filter{Required: true}
	for own, want := range map[string]policy.Config{
		"{}":                            {Status: required},
		"{audience: {allow: [office]}}": {AllowAudiences: []string{"office"}, Status: required},
		"{audience: {}}":                {Status: required},
		"{audience: {allow: []}}":       {Status: required},
		"{status: {allow: [draft]}}":    {Status: policy.Filter{Allow: []string{"draft"}, Required: true}},
		"{status: {required: false}}":   {},
		"{sensitivity: {allow: [low]}}": {Status: required, Sensitivity: policy.Filter{Allow: []string{"low"}}},
	} {
		c, err := load(own)
		if err != nil {
			t.Errorf("%s: Load() error = %v", own, err)
			continue
		}
		if !reflect.DeepEqual(c.Sources[1].Policy, want) {
			t.Errorf("%s: policy = %+v, want %+v", own, c.Sources[1].Policy, want)
		}
		if !reflect.DeepEqual(c.Sources[0].Policy, c.Policy) {
			t.Errorf("%s: the other source has the policy %+v", own, c.Sources[0].Policy)
		}
	}
	for own, want := range map[string]string{
		"null":                         "sources[1].policy: must be a mapping",
		"{audience: [crew]}":           "line 4: sources[1].policy.audience: must be a mapping",
		"{audience: {required: true}}": "line 4: sources[1].policy.audience.required: no such setting",
		"{status: {allow: active}}":    "sources[1].policy.status.allow: must be a list",
		"{status: {required: maybe}}":  "sources[1].policy.status.required: must be true or false",
	} {
		if _, err := load(own); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: Load() error = %v, want %q", own, err, want)
		}
	}
}
