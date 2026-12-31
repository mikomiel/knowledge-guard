package main

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestProfilesAndPatterns(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	const settings = `index: index.db
profiles:
  - name: vault
    fields: {id: uid, title: name, audience: visibility, status: state}
sources:
  - name: notes
    path: notes
    profile: vault
    include: ["**/*.md", "**/*.txt"]
    exclude: ["*.txt", "templates/**", "**/drafts/**"]
  - name: book
    path: book
policy:
  status: {allow: [active]}
`
	writeFiles(t, dir, map[string]string{
		"lorecite.yaml": settings,
		// Without front matter, at the same path in both sources.
		"notes/day/plan.md": "zebra in the notes\n",
		"book/day/plan.md":  "zebra in the book\n",

		// The default names of the mapped fields mean nothing here.
		"notes/open.md":        "---\nuid: note.open\nname: Night ferry\nstate: active\nstatus: retired\naudience: board\n---\nzebra open\n",
		"notes/hidden.md":      "---\nvisibility: board\n---\nzebra hiddenaudience\n",
		"notes/old.md":         "---\nstate: retired\n---\nzebra hiddenstatus\n",
		"notes/broken.md":      "---\nvisibility: \"board\n---\nzebra hiddenbroken\n",
		"notes/templates/a.md": "zebra hiddentemplate\n",
		"notes/a/drafts/b.md":  "zebra hiddendraft\n",
		"notes/drafts/bad#.md": "zebra hiddenpath\n",
		"notes/list.txt":       "zebra hiddentext\n",
		"notes/a/crew.txt":     "---\nvisibility: board\n---\nzebra hiddenaudience\n",
	})
	file := filepath.Join(dir, "lorecite.yaml")

	var report, stderr strings.Builder
	if code := run(t.Context(), []string{"--config", file, "index"}, &report, &stderr); code != 0 {
		t.Fatalf("index: exit code %d, stderr %q", code, &stderr)
	}
	want := "source notes: 2\nsource book: 1\ndocuments: 3\nsections: 3\nhidden (audience): 2\nhidden (status): 1\nskipped: 1\ntime: "
	if !strings.HasPrefix(report.String(), want) {
		t.Errorf("report = %q, want the start %q", &report, want)
	}
	if got := stderr.String(); !strings.HasPrefix(got, `skipped notes "broken.md": `) || strings.Count(got, "\n") != 1 {
		t.Errorf("stderr = %q, want only broken.md", got)
	}

	var output strings.Builder
	stderr.Reset()
	if code := run(t.Context(), []string{"--config", file, "search", "--json", "zebra"}, &output, &stderr); code != 0 {
		t.Fatalf("search: exit code %d, stderr %q", code, &stderr)
	}
	if strings.Contains(output.String(), "hidden") {
		t.Errorf("answer = %q", &output)
	}
	var answer struct {
		Results []struct {
			ID       string `json:"doc_id"`
			Citation string `json:"citation"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(output.String()), &answer); err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, r := range answer.Results {
		found = append(found, r.ID+" "+r.Citation)
	}
	slices.Sort(found)
	wantFound := []string{"book/day/plan.md book:day/plan.md", "note.open notes:open.md", "notes/day/plan.md notes:day/plan.md"}
	if !slices.Equal(found, wantFound) {
		t.Errorf("found %q, want %q", found, wantFound)
	}

	get := func(name string) (code int, answer, message string) {
		var out, errs strings.Builder
		code = run(t.Context(), []string{"--config", file, "get", "--json", name}, &out, &errs)
		return code, out.String(), errs.String()
	}
	for _, name := range []string{"note.open", "notes:open.md"} {
		code, got, message := get(name)
		var document struct {
			ID       string `json:"doc_id"`
			Citation string `json:"citation"`
			Title    string `json:"title"`
		}
		if err := json.Unmarshal([]byte(got), &document); code != 0 || err != nil {
			t.Fatalf("get %s: exit code %d, stderr %q, error %v", name, code, message, err)
		}
		if document.ID != "note.open" || document.Citation != "notes:open.md" || document.Title != "Night ferry" {
			t.Errorf("get %s = %+v", name, document)
		}
	}
	// A hidden or excluded document is as absent as one that does not exist.
	_, _, missing := get("notes/none.md")
	for _, name := range []string{"notes/hidden.md", "notes:old.md", "notes/templates/a.md", "notes:list.txt"} {
		if code, got, message := get(name); code != 1 || got != "" || message != missing {
			t.Errorf("get %s: exit code %d, stdout %q, stderr %q", name, code, got, message)
		}
	}

	// Each change of a profile or a pattern needs a new index.
	for _, change := range [][2]string{
		{"audience: visibility", "audience: access"},
		{`include: ["**/*.md", "**/*.txt"]`, `include: ["**"]`},
		{`"templates/**", `, ""},
	} {
		writeFiles(t, dir, map[string]string{"lorecite.yaml": strings.Replace(settings, change[0], change[1], 1)})
		output.Reset()
		stderr.Reset()
		code := run(t.Context(), []string{"--config", file, "search", "--json", "zebra"}, &output, &stderr)
		if code != 1 || output.Len() > 0 || !strings.Contains(stderr.String(), "another configuration. Run "+indexCommand(file)+"\n") {
			t.Errorf("%q: exit code %d, stdout %q, stderr %q", change[1], code, &output, &stderr)
		}
		if code, got, message := get("note.open"); code != 1 || got != "" || !strings.Contains(message, "another configuration. Run "+indexCommand(file)+"\n") {
			t.Errorf("%q: get: exit code %d, stdout %q, stderr %q", change[1], code, got, message)
		}
	}
}
