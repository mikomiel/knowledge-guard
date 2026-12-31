package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// The same metadata in two sources: only the policy of its own source counts,
// in the index, in a search and in a read.
func TestPolicyOfASource(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	const settings = `index: index.db
sources:
  - {name: book, path: book}
  - name: office
    path: office
    policy:
      audience: {allow: [office]}
policy:
  audience: {allow: [crew]}
`
	files := map[string]string{"lorecite.yaml": settings}
	for _, source := range []string{"book", "office"} {
		for _, audience := range []string{"crew", "office"} {
			files[source+"/"+audience+".md"] = "---\naudience: " + audience + "\n---\n# Zebra\n\nzebra " + source + audience + "\n"
		}
	}
	writeFiles(t, dir, files)
	call := func(args ...string) (code int, stdout, stderr string) {
		var out, err strings.Builder
		code = run(t.Context(), append([]string{"--config", filepath.Join(dir, "lorecite.yaml")}, args...), &out, &err)
		return code, out.String(), err.String()
	}
	if code, report, stderr := call("index"); code != 0 || !strings.HasPrefix(report, "source book: 1\nsource office: 1\ndocuments: 2\nsections: 2\nhidden (audience): 2\n") {
		t.Fatalf("index: exit code %d, stdout %q, stderr %q", code, report, stderr)
	}
	_, found, _ := call("search", "--json", "zebra")
	_, _, missing := call("get", "--json", "office/none.md")
	for name, visible := range map[string]bool{"book/crew.md": true, "book/office.md": false, "office/crew.md": false, "office/office.md": true} {
		if strings.Contains(found, `"`+name+`"`) != visible {
			t.Errorf("search: %s, want visible %t: %s", name, visible, found)
		}
		if code, answer, stderr := call("get", "--json", name); (code == 0) != visible || !visible && (answer != "" || stderr != missing) {
			t.Errorf("get %s: exit code %d, stdout %q, stderr %q", name, code, answer, stderr)
		}
	}

	// A change of the policy of one source needs a new index.
	writeFiles(t, dir, map[string]string{"lorecite.yaml": strings.Replace(settings, "audience: {allow: [office]}", "audience: {allow: []}", 1)})
	if code, answer, stderr := call("search", "--json", "zebra"); code != 1 || answer != "" || !strings.Contains(stderr, "another configuration. Run "+indexCommand(filepath.Join(dir, "lorecite.yaml"))+"\n") {
		t.Errorf("search: exit code %d, stdout %q, stderr %q", code, answer, stderr)
	}
}
