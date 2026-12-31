package index_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mikomiel/lorecite/internal/index"
	"github.com/mikomiel/lorecite/internal/policy"
	"github.com/mikomiel/lorecite/internal/source"
)

func unexpected(t *testing.T) func(index.Skipped) {
	return func(s index.Skipped) { t.Errorf("unreadable: %+v", s) }
}

func TestDocumentsAreThoseOfTheIndex(t *testing.T) {
	t.Parallel()
	scanner := scanFunc(func(_ context.Context, d policy.Document) (policy.Verdict, error) {
		switch {
		case strings.Contains(d.Text, "blockme"):
			return policy.VerdictBlock, nil
		case strings.Contains(d.Text, "breakscan"):
			return 0, errors.New("broken scanner")
		case strings.Contains(d.Text, "flagme"):
			return policy.VerdictFlag, nil
		}
		return policy.VerdictPass, nil
	})
	rules := newPolicy(t, scanner)
	sources := []index.Source{
		{Name: "handbook", Commit: commit, Files: files(
			file("a.md", "---\nid: doc.a\nstatus: active\n---\n# One\n"),
			file("status.md", "---\nid: doc.b\nstatus: draft\n---\n"),
			file("audience.md", "---\naudience: board\n---\n"),
			file("broken.md", "---\ntitle: \"x\n---\n"),
			file("same.md", "---\nid: doc.a\n---\n"),
			file("same-as-hidden.md", "---\nid: doc.b\n---\nflagme\n"),
			file("same-but-hidden.md", "---\nid: doc.a\nstatus: draft\n---\n"),
			file("citation.md", "---\nid: 'vault:a.md'\n---\n"),
			file("tag.md", "---\nid: '<script>'\n---\n"),
			file("with#hash.md", "text"),
			file("blocked.md", "blockme"),
			file("failed.md", "breakscan"),
			file("page.rst", "text"),
			source.File{Path: "large.md", Problem: "too large"},
		)},
		{Name: "vault", Obsidian: true, Files: files(
			file("a.md", "text %%secret%%\n"),
			file("same.md", "---\nid: doc.a\n---\n"),
			file("unclear.md", "a %%x\n"),
			file("unclear-hidden.md", "---\nstatus: draft\n---\na %%x\n"),
		)},
	}

	path := filepath.Join(t.TempDir(), "index.db")
	report := mustBuild(t, path, rules, sources...)
	r, err := index.Open(t.Context(), path, fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	rows, err := r.QueryContext(t.Context(), "SELECT source, path, doc_id, title, metadata, flagged FROM documents ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type row struct {
		source, path, id, title, metadata string
		flagged                           bool
	}
	var want []row
	for rows.Next() {
		var d row
		if err := rows.Scan(&d.source, &d.path, &d.id, &d.title, &d.metadata, &d.flagged); err != nil {
			t.Fatal(err)
		}
		want = append(want, d)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	var got []row
	var skipped []index.Skipped
	for d, err := range index.Documents(t.Context(), rules, sources, func(s index.Skipped) { skipped = append(skipped, s) }) {
		if err != nil {
			t.Fatal(err)
		}
		metadata, err := json.Marshal(d.Meta)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(d.File.Text), "secret") {
			t.Errorf("%s has the text of a comment", d.Path)
		}
		got = append(got, row{d.Source, d.Path, d.ID, d.File.Title, string(metadata), d.Flagged})
	}
	if !slices.Equal(got, want) {
		t.Errorf("documents\n%+v, the index has\n%+v", got, want)
	}
	if !slices.Equal(skipped, report.Skipped) {
		t.Errorf("unreadable\n%+v, Build skipped\n%+v", skipped, report.Skipped)
	}
	// Both sides share the code, so the right answer stands here too.
	var ids, paths []string
	for _, d := range got {
		ids = append(ids, d.id)
	}
	for _, s := range skipped {
		paths = append(paths, s.Source+":"+s.Path)
	}
	if want := []string{"doc.a", "doc.b", "vault/a.md"}; !slices.Equal(ids, want) {
		t.Errorf("ids %q, want %q", ids, want)
	}
	if want := []string{"handbook:broken.md", "handbook:same.md", "handbook:citation.md", "handbook:tag.md", "handbook:with#hash.md",
		"handbook:failed.md", "handbook:page.rst", "handbook:large.md", "vault:same.md", "vault:unclear.md"}; !slices.Equal(paths, want) {
		t.Errorf("unreadable %q, want %q", paths, want)
	}
}

// A document that the limit withholds is visible, and its id stays free in the index.
func TestDocumentsIgnoreTheLimit(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "index.db")
	rules := newPolicy(t, nil)
	mustBuild(t, path, rules, index.Source{Name: "vault", Files: files(file("old.md", "text"))})
	s := index.Source{Name: "vault", Limit: index.Limit{Percent: 10}, Files: files(
		file("new.md", "---\nid: doc.a\n---\n"), file("other.md", "text"), file("old.md", "---\nid: doc.a\n---\n"))}
	report := mustBuild(t, path, rules, s)
	if report.Documents != 1 || len(report.Blocked) != 1 || len(report.Skipped) != 0 {
		t.Errorf("report %+v, want old.md and a blocked change", report)
	}
	var got []string
	for d, err := range index.Documents(t.Context(), rules, []index.Source{s}, func(s index.Skipped) { got = append(got, "unreadable "+s.Path) }) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, d.Path)
	}
	if want := []string{"new.md", "other.md", "unreadable old.md"}; !slices.Equal(got, want) {
		t.Errorf("documents %q, want %q", got, want)
	}
}

func TestDocumentsStop(t *testing.T) {
	t.Parallel()
	read := 0
	endless := func(yield func(source.File, error) bool) {
		for read++; yield(file(fmt.Sprintf("%d.md", read), "text"), nil); read++ {
		}
	}
	never := func(func(source.File, error) bool) { t.Error("the next source was read") }
	sources := []index.Source{{Name: "vault", Files: endless}, {Name: "handbook", Files: never}}

	for range index.Documents(t.Context(), newPolicy(t, nil), sources, unexpected(t)) {
		break
	}
	if read != 1 {
		t.Errorf("read %d files after a break, want 1", read)
	}

	// The error of a canceled scan must not name the document: it can be a hidden one.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	canceled := scanFunc(func(ctx context.Context, d policy.Document) (policy.Verdict, error) {
		if d.Path == "3.md" {
			cancel()
			return 0, ctx.Err()
		}
		return policy.VerdictPass, nil
	})
	denied := func(yield func(source.File, error) bool) {
		_ = yield(file("a.md", "text"), nil) && yield(source.File{}, os.ErrPermission)
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	for _, tc := range []struct {
		name      string
		ctx       context.Context
		scanner   policy.Scanner
		files     func(func(source.File, error) bool)
		documents int
		want      error
	}{
		{"canceled scan", ctx, canceled, endless, 1, context.Canceled},
		{"canceled before an unreadable file", stopped, nil, files(file("a.rst", "text")), 0, context.Canceled},
		{"source fails", t.Context(), nil, denied, 1, os.ErrPermission},
	} {
		sources[0].Files = tc.files
		var documents int
		var errs []error
		for d, err := range index.Documents(tc.ctx, newPolicy(t, tc.scanner), sources, unexpected(t)) {
			if err != nil {
				errs = append(errs, err)
			} else if d.ID != "" {
				documents++
			}
		}
		if documents != tc.documents || len(errs) != 1 || !errors.Is(errs[0], tc.want) || errs[0].Error() != "source vault: "+tc.want.Error() {
			t.Errorf("%s: %d documents, errors %q, want %d and %v once", tc.name, documents, errs, tc.documents, tc.want)
		}
	}
}
