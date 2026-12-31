package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestObsidianVault(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"knowledge-guard.yaml": "index: index.db\nsources:\n  - {name: vault, path: vault, syntax: obsidian}\n",
		"vault/.obsidian/x.md": "harbour secretsettings\n",
		"vault/Rota.md":        "> [!note] Harbour\n> open %%secretnote%%\n\n%%\n## secretheading\n%%\n![[Board]]\n",
		// The policy hides it, so its unclear comment does not make the index incomplete.
		"vault/Board.md": "---\naudience: board\n---\nharbour secretboard %%%\n",
	})
	call := func(want int, args ...string) string {
		var out, err strings.Builder
		if code := run(t.Context(), append([]string{"--config", filepath.Join(dir, "knowledge-guard.yaml")}, args...), &out, &err); code != want {
			t.Errorf("%q: exit code %d, stdout %q, stderr %q", args, code, &out, &err)
		}
		return out.String() + err.String()
	}
	if report := call(0, "index"); !strings.HasPrefix(report, "source vault: 1\ndocuments: 1\nsections: 1\nhidden (audience): 1\ntime") {
		t.Errorf("index: %q", report)
	}
	answers := []string{call(0, "search", "--json", "harbour"), call(0, "search", "--json", "rota")}
	for _, mode := range []string{"outline", "summary", "full"} {
		answers = append(answers, call(0, "get", "--json", "--mode", mode, "vault/Rota.md"))
	}
	for _, answer := range answers {
		if !strings.Contains(answer, `"doc_id":"vault/Rota.md"`) || !strings.Contains(answer, `"index_incomplete":false`) ||
			strings.Contains(answer, "secret") || strings.Contains(answer, "%%") {
			t.Errorf("answer %s", answer)
		}
	}
	if got, missing := call(1, "get", "--json", "--section", "secretheading", "vault/Rota.md"), call(1, "get", "--json", "--section", "none", "vault/Rota.md"); got != missing {
		t.Errorf("a heading in a comment gives %q, a missing one %q", got, missing)
	}
	if got := call(0, "search", "--json", "secretnote"); strings.Contains(got, "doc_id") {
		t.Errorf("a search finds the text of a comment: %s", got)
	}

	writeFiles(t, dir, map[string]string{"vault/Unclear.md": "Cost $a %% b$ %%secretprice%% $c %% d$\n"})
	if report := call(0, "index"); !strings.Contains(report, `skipped vault "Unclear.md": ambiguous comment: line 1: %% near math`) {
		t.Errorf("index: %q", report)
	}
	if got := call(0, "search", "--json", "harbour"); !strings.Contains(got, `"index_incomplete":true`) {
		t.Errorf("answer after a skipped note: %s", got)
	}
}
