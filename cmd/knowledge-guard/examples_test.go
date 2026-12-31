package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Each configuration in examples must work, and hide what examples/README.md says.
func TestExamples(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "examples"))); err != nil {
		t.Fatal(err)
	}
	// The quickstart leaves an index in the directory. It must not count here.
	for _, name := range []string{"index.db", "index.db.build.json"} {
		if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	gitRun(t, dir, "init", "--quiet")
	gitRun(t, dir, "add", "handbook")
	gitRun(t, dir, "commit", "--quiet", "--message", "Add the handbook")

	files, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	reports := map[string]string{
		"knowledge-guard.yaml": "documents: 2\nsections: 7\nhidden (audience): 1\n",
		"obsidian.yaml":        "documents: 2\nsections: 5\n",
		"team.yaml":            "documents: 3\nsections: 8\n",
	}
	if len(files) != len(reports) {
		t.Errorf("configurations %q, want %d", files, len(reports))
	}
	for _, file := range files {
		call := func(args ...string) string {
			var stdout, stderr strings.Builder
			if code := run(t.Context(), append([]string{"--config", file}, args...), &stdout, &stderr); code != 0 {
				t.Errorf("%s: %q: exit code %d, stderr %s", file, args, code, &stderr)
			}
			return stdout.String()
		}
		if report, want := call("index"), reports[filepath.Base(file)]; want == "" || !strings.Contains(report, want+"time") {
			t.Errorf("%s: report %q, want %q", file, report, want)
		}
		if answer := call("search", "--json", "comment harbour office gate"); strings.Contains(answer, "This comment") {
			t.Errorf("%s: a comment in %s", file, answer)
		}
		call("doctor")
	}
}
