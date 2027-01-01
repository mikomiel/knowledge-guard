package index_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"iter"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mikomiel/lorecite/internal/index"
	"github.com/mikomiel/lorecite/internal/policy"
	"github.com/mikomiel/lorecite/internal/source"
)

const (
	fingerprint = "one"
	commit      = "0123456789abcdef0123456789abcdef01234567"
)

type scanFunc func(context.Context, policy.Document) (policy.Verdict, error)

func (f scanFunc) Scan(ctx context.Context, d policy.Document) (policy.Verdict, error) {
	return f(ctx, d)
}

func newPolicy(t *testing.T, scanner policy.Scanner) policy.Rules {
	t.Helper()
	p, err := policy.New(policy.Config{Status: policy.Filter{Allow: []string{"active"}}}, scanner)
	if err != nil {
		t.Fatal(err)
	}
	return policy.Rules{"handbook": p, "vault": p}
}

func files(list ...source.File) iter.Seq2[source.File, error] {
	return func(yield func(source.File, error) bool) {
		for _, f := range list {
			if !yield(f, nil) {
				return
			}
		}
	}
}

func file(path, text string) source.File { return source.File{Path: path, Text: []byte(text)} }

func mustBuild(t *testing.T, path string, rules policy.Rules, sources ...index.Source) index.Report {
	t.Helper()
	report, err := index.Build(t.Context(), path, fingerprint, time.Now(), rules, sources)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	return report
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var list []string
	for _, e := range entries {
		list = append(list, e.Name())
	}
	return list
}

func TestBuildStoresOnlyVisibleDocuments(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "new", "index.db")
	scanner := scanFunc(func(_ context.Context, d policy.Document) (policy.Verdict, error) {
		switch {
		case strings.Contains(d.Text, "blockme"):
			return policy.VerdictBlock, nil
		case strings.Contains(d.Text, "breakscan"):
			return policy.VerdictPass, errors.New("scanner is away")
		}
		return policy.VerdictPass, nil
	})
	report := mustBuild(t, path, newPolicy(t, scanner), index.Source{Name: "handbook", Commit: commit, Files: files(
		file("a.md", "---\nid: doc.a\n---\nvisiblemarker\n\n# One\n\ntext\n"),
		file("b.md", "---\nid: doc.a\n---\nsecretone\n"),
		file("audience.md", "---\nid: secrettwo\naliases: [secrettwo]\naudience: board\n---\n# secrettwo\n"),
		file("status.md", "---\ntitle: secretthree\nstatus: draft\n---\nsecretthree\n"),
		file("broken.md", "---\ntitle: \"secretfour\n---\nsecretfour\n"),
		file("encoding.md", "secretfive \xff"),
		file("blocked.md", "secretsix blockme"),
		file("failed.md", "secretseven breakscan"),
		file("with#hash.md", "secreteight"),
		file("../up.md", "secretnine"),
		file("<b onclick=x>.md", "secretten"),
		source.File{Path: "large.md", Problem: "too large"},
		file("page.rst", "---\naudience: board\n---\nsecreteleven"),
	)}, index.Source{Name: "vault", Files: files(file("a.TXT", "plain"), file("empty.md", ""))})

	if report.Documents != 3 || report.Sections != 3 {
		t.Errorf("got %d documents and %d sections, want 3 and 3", report.Documents, report.Sections)
	}
	if want := []index.SourceReport{{Name: "handbook", Commit: commit, Documents: 1}, {Name: "vault", Documents: 2}}; !slices.Equal(report.Sources, want) {
		t.Errorf("sources = %+v, want %+v", report.Sources, want)
	}
	hidden := map[policy.Reason]int{policy.ReasonAudience: 1, policy.ReasonStatus: 1, policy.ReasonScanBlocked: 1}
	if !maps.Equal(report.Hidden, hidden) {
		t.Errorf("hidden = %v, want %v", report.Hidden, hidden)
	}
	var skipped []string
	for _, s := range report.Skipped {
		skipped = append(skipped, s.Path)
		if s.Source != "handbook" || s.Reason == "" {
			t.Errorf("skipped %+v", s)
		}
	}
	want := []string{"b.md", "broken.md", "encoding.md", "failed.md", "with#hash.md", "../up.md", "<b onclick=x>.md", "large.md", "page.rst"}
	if !slices.Equal(skipped, want) {
		t.Errorf("skipped %q, want %q", skipped, want)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.ToLower(data)
	if !bytes.Contains(data, []byte("visiblemarker")) {
		t.Error("the index does not hold the text of a visible document")
	}
	if bytes.Contains(data, []byte("secret")) {
		t.Error("the index holds the text of a hidden document")
	}
	if got := names(t, filepath.Dir(path)); !slices.Equal(got, []string{"index.db"}) {
		t.Errorf("files after the build: %q", got)
	}
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, error %v, want 0600", info.Mode(), err)
	}
}

func TestSections(t *testing.T) {
	t.Parallel()
	name := "with space, %20 and #.db"
	if runtime.GOOS != "windows" {
		name = "?" + name
	}
	path := filepath.Join(t.TempDir(), name)
	text := "\ufeffIntro\x00.\r\n\r\n# One #\r\ntext 1\r\n\r\n   Two\r\nlines\r\n  ===  \r\ntext 2\r\n## Three\r\n\r\nFour\r\n---"
	mustBuild(t, path, newPolicy(t, nil), index.Source{Name: "vault", Files: files(
		file("a.md", text), file("b.md", "#\n===\nafter\n"), file("c.md", " \n\n# Only"), file("d.md", "One\rTwo\r\r# Old\rMac\r"))})
	r, err := index.Open(t.Context(), path, fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	rows, err := r.QueryContext(t.Context(), "SELECT hierarchy, locator, text, level, heading FROM sections ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got [][5]string
	for rows.Next() {
		var row [5]string
		if err := rows.Scan(&row[0], &row[1], &row[2], &row[3], &row[4]); err != nil {
			t.Fatal(err)
		}
		got = append(got, row)
	}
	want := [][5]string{
		{`[]`, "", "Intro\x00.\r\n\r\n", "0", ""},
		{`["One"]`, "one", "text 1\r\n\r\n", "1", "# One #\r\n"},
		{`["Two lines"]`, "two-lines", "text 2\r\n", "1", "   Two\r\nlines\r\n  ===  \r\n"},
		{`["Two lines","Three"]`, "three", "\r\n", "2", "## Three\r\n"},
		{`["Two lines","Four"]`, "four", "", "2", "Four\r\n---"},
		{`[""]`, "section", "===\nafter\n", "1", "#\n"},
		{`["Only"]`, "only", "", "1", "# Only"},
		{`[]`, "", "One\rTwo\r\r", "0", ""},
		{`["Old"]`, "old", "Mac\r", "1", "# Old\r"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sections\n%q, want\n%q", got, want)
	}
}

// Each section repeats the title of the document and the headings above it.
func TestLongTitleDoesNotMultiply(t *testing.T) {
	t.Parallel()
	size := func(title int) int64 {
		path := filepath.Join(t.TempDir(), "index.db")
		text := "# " + strings.Repeat("title ", title/6) + "\n\n" + strings.Repeat("## b\n", 2000)
		mustBuild(t, path, newPolicy(t, nil), index.Source{Name: "vault", Files: files(file("a.md", text))})
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	// 20 times the text may not give more than that of the limit, about 1000 characters.
	if control, long := size(1000), size(20000); long > 2*control {
		t.Errorf("the index has %d bytes, with a title at the limit %d", long, control)
	}
}

// Each section repeats the title and the headings above it.
func TestHeadsOverTheLimitAreSkipped(t *testing.T) {
	t.Parallel()
	note := func(front, word string, sections int, text string) string {
		var b strings.Builder
		b.WriteString(front)
		for level := range 5 {
			fmt.Fprintf(&b, "%s %s%d\n", strings.Repeat("#", level+1), strings.Repeat(word, 990), level)
		}
		return b.String() + strings.Repeat("###### a\n"+text, sections)
	}
	const limit = 16 << 20
	const head = 5*993 + 3 // the headings of a section as JSON
	text := strings.Repeat("text ", 120) + "\n"
	same := file("same.md", "---\nid: x\n---\ntext\n")
	for _, test := range []struct {
		name, text      string
		skipped, hidden bool
	}{
		{"just below", note("", "w", limit/head-5, text), false, false},
		{"just above", note("", "w", limit/head+5, text), true, false},
		// The limit of a small file is 2 MiB and 8 times its size.
		{"small, just below", note("", "w", 425, ""), false, false},
		{"small, just above", note("", "w", 440, ""), true, false},
		{"six bytes for each character", note("", "<", 100, ""), true, false},
		{"far above", note("---\nid: x\n---\n", "w", 60000, ""), true, false},
		{"four bytes for each character", note("", "\U0001f600", limit/head/2, text), true, false},
		{"long title in the front matter", "---\ntitle: " + strings.Repeat("w", 1000) + "\n---\n" + strings.Repeat("# a\n", 20000), true, false},
		{"hidden", note("---\nstatus: draft\n---\n", "w", 60000, ""), false, true},
		{"8000 usual sections", strings.Repeat("## The ferry in winter\n"+strings.Repeat("The ferry leaves. ", 27)+"\n", 8000), false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "index.db")
			s := index.Source{Name: "vault", Files: files(file("note.md", test.text), same), Limit: usual}
			report := mustBuild(t, path, newPolicy(t, nil), s)
			var skipped []string
			for _, s := range report.Skipped {
				skipped = append(skipped, s.Path)
				if !strings.Contains(s.Reason, "the title and the headings") || !strings.Contains(s.Reason, "bytes together") {
					t.Errorf("reason %q", s.Reason)
				}
			}
			documents := 2
			if test.skipped || test.hidden {
				documents = 1 // The id of the note stays free for same.md.
			}
			if report.Documents != documents || len(skipped) > 1 || slices.Equal(skipped, []string{"note.md"}) != test.skipped {
				t.Errorf("%d documents, skipped %q, want %d and %t", report.Documents, skipped, documents, test.skipped)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if documents == 1 && bytes.Contains(data, []byte("###### a")) {
				t.Error("the index holds the text of the note")
			}
			var unreadable []index.Skipped
			for _, err := range index.Documents(t.Context(), newPolicy(t, nil), []index.Source{s}, func(s index.Skipped) { unreadable = append(unreadable, s) }) {
				if err != nil {
					t.Fatal(err)
				}
			}
			if !slices.Equal(unreadable, report.Skipped) {
				t.Errorf("Documents skips %+v, Build %+v", unreadable, report.Skipped)
			}
		})
	}
}

func TestFrequentTerms(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "index.db")
	mustBuild(t, path, newPolicy(t, nil), index.Source{Name: "vault", Files: files(
		file("a.md", strings.Repeat("# Ferry\n\nferries stop\n", 499)), file("b.md", "ferries"),
		file("hidden.md", "---\naudience: board\n---\n"+strings.Repeat("# Stop\n\nstop secret\n", 600)))})
	r, err := index.Open(t.Context(), path, fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var got string
	if err := r.QueryRowContext(t.Context(), "SELECT group_concat(term || ' ' || sections) FROM frequent").Scan(&got); err != nil {
		t.Fatal(err)
	}
	// Each section counts once, whatever column has the term.
	if want := "ferr 500,ferries 500"; got != want {
		t.Errorf("frequent terms %q, want %q", got, want)
	}
}

func TestFailedBuildKeepsTheOldIndex(t *testing.T) {
	t.Parallel()
	good := file("a.md", "text")
	for _, test := range []struct {
		name  string
		files func(cancel func()) iter.Seq2[source.File, error]
		want  error
	}{
		{"source fails", func(func()) iter.Seq2[source.File, error] {
			return func(yield func(source.File, error) bool) {
				_ = yield(good, nil) && yield(source.File{}, os.ErrPermission)
			}
		}, os.ErrPermission},
		{"canceled in the middle", func(cancel func()) iter.Seq2[source.File, error] {
			return func(yield func(source.File, error) bool) {
				if yield(good, nil) {
					cancel()
					yield(good, nil)
				}
			}
		}, context.Canceled},
		{"canceled after the last file", func(cancel func()) iter.Seq2[source.File, error] {
			return func(yield func(source.File, error) bool) {
				yield(good, nil)
				cancel()
			}
		}, context.Canceled},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "index.db")
			mustBuild(t, path, newPolicy(t, nil))
			old, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			report, err := index.Build(ctx, path, fingerprint, time.Now(), newPolicy(t, nil),
				[]index.Source{{Name: "vault", Files: test.files(cancel)}})
			if !errors.Is(err, test.want) || !reflect.DeepEqual(report, index.Report{}) {
				t.Errorf("Build() = %+v, %v, want error %v", report, err, test.want)
			}
			if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, old) {
				t.Errorf("the old index changed, error %v", err)
			}
			if got := names(t, filepath.Dir(path)); len(got) != 1 {
				t.Errorf("files after the build: %q", got)
			}
		})
	}
}

func TestObsidianNotes(t *testing.T) {
	t.Parallel()
	scanner := scanFunc(func(_ context.Context, d policy.Document) (policy.Verdict, error) {
		if strings.Contains(d.Text, "secret") || strings.Contains(d.Text, "%%") {
			t.Errorf("the scanner got the text of a comment of %s", d.Path)
		}
		return policy.VerdictPass, nil
	})
	path := filepath.Join(t.TempDir(), "index.db")
	report := mustBuild(t, path, newPolicy(t, scanner), index.Source{Name: "vault", Obsidian: true, Files: files(
		file("a/Rota.md", "\ufeffvisiblemarker %%secretone%%\r\n%%\r\n# secrettwo\r\n%%\r\n"),
		file("titled.md", "# Real title\n"),
		file("plain.txt", "text %%secretthree%%"),
		file("hidden.md", "---\nstatus: draft\n---\n%%%secretfour\n"),
		file("name.md", "---\ntitle: '%%secretfive%%'\naudience: board\n---\n"),
		file("unclear.md", "a %%secretsix\n"),
		file("broken.md", "---\nstatus: [draft\n---\n%%%secretseven\n"),
	)})
	if want := map[policy.Reason]int{policy.ReasonStatus: 1, policy.ReasonAudience: 1}; !maps.Equal(report.Hidden, want) {
		t.Errorf("hidden = %v, want %v", report.Hidden, want)
	}
	want := []index.Skipped{{Source: "vault", Path: "unclear.md", Reason: "ambiguous comment: line 1: a comment that starts inside a line must end on it"}}
	if len(report.Skipped) != 2 || report.Skipped[0] != want[0] || !strings.HasPrefix(report.Skipped[1].Reason, "malformed front matter") {
		t.Errorf("skipped %+v, want %+v and broken.md", report.Skipped, want)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.ToLower(data)
	for text, want := range map[string]bool{"visiblemarker": true, "secret": false} {
		if bytes.Contains(data, []byte(text)) != want {
			t.Errorf("the index holds %q: %t, want %t", text, !want, want)
		}
	}
	r, err := index.Open(t.Context(), path, fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var titles string
	if err := r.QueryRowContext(t.Context(), "SELECT group_concat(title, '|') FROM (SELECT title FROM documents ORDER BY id)").Scan(&titles); err != nil {
		t.Fatal(err)
	}
	if titles != "Rota|Real title|plain" {
		t.Errorf("titles %q", titles)
	}
	var found string
	if err := r.QueryRowContext(t.Context(), `SELECT path FROM documents JOIN sections ON sections.document = documents.id
		JOIN terms ON terms.rowid = sections.id WHERE terms MATCH 'head_words : rota'`).Scan(&found); err != nil || found != "a/Rota.md" {
		t.Errorf("a search for the file name found %q, error %v", found, err)
	}
}

// Later files are ready before the large first one. The rows, the duplicate
// check and the scanner still follow the order of the files.
func TestBuildKeepsTheOrderOfTheFiles(t *testing.T) {
	t.Parallel()
	list := []source.File{file("00.md", "---\nid: doc.first\n---\n"+strings.Repeat("# Part\n\nwords of the ferry\n\n", 2000))}
	for i := 1; i < 30; i++ {
		list = append(list, file(fmt.Sprintf("%02d.md", i), "text"))
	}
	list = append(list, file("30.md", "---\nid: doc.first\n---\ntext\n"))
	var scanned []string // without a lock: the race detector sees a second caller
	scanner := scanFunc(func(_ context.Context, d policy.Document) (policy.Verdict, error) {
		scanned = append(scanned, d.Path)
		return policy.VerdictPass, nil
	})
	path := filepath.Join(t.TempDir(), "index.db")
	report := mustBuild(t, path, newPolicy(t, scanner), index.Source{Name: "vault", Files: files(list...)})
	var want []string
	for _, f := range list {
		want = append(want, f.Path)
	}
	if !slices.Equal(scanned, want) {
		t.Errorf("scanned %q, want %q", scanned, want)
	}
	if len(report.Skipped) != 1 || report.Skipped[0].Path != "30.md" {
		t.Errorf("skipped %+v, want only 30.md", report.Skipped)
	}
	r, err := index.Open(t.Context(), path, fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var documents, wrong int
	// The first document has 2000 sections, each other one has one.
	if err := r.QueryRowContext(t.Context(), `SELECT
		(SELECT count(*) FROM documents WHERE path = printf('%02d.md', id - 1)),
		(SELECT count(*) FROM sections WHERE document <> max(1, id - 1999))`).Scan(&documents, &wrong); err != nil {
		t.Fatal(err)
	}
	if documents != 30 || wrong != 0 {
		t.Errorf("%d documents are in order, %d sections are not", documents, wrong)
	}
}

// A build that ends early must not leave a goroutine that reads the source.
// synctest.Wait returns when Build has returned or waits for the source.
func TestBuildWaitsForTheSource(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		read func(cancel func(), yield func(source.File, error) bool)
		want error
	}{
		{"source fails", func(_ func(), yield func(source.File, error) bool) {
			yield(source.File{}, os.ErrPermission)
		}, os.ErrPermission},
		{"canceled with files left", func(cancel func(), yield func(source.File, error) bool) {
			cancel()
			for yield(file("a.md", "text"), nil) {
			}
		}, context.Canceled},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				closeSource := make(chan struct{})
				blocked := index.Source{Name: "vault", Files: func(yield func(source.File, error) bool) {
					test.read(cancel, yield)
					<-closeSource
				}}
				returned := make(chan error, 1)
				path := filepath.Join(t.TempDir(), "index.db")
				rules := newPolicy(t, nil)
				go func() {
					_, err := index.Build(ctx, path, fingerprint, time.Now(), rules, []index.Source{blocked})
					returned <- err
				}()
				synctest.Wait()
				if len(returned) > 0 {
					t.Error("Build() returned while Files was running")
				}
				close(closeSource)
				if err := <-returned; !errors.Is(err, test.want) {
					t.Errorf("Build() error = %v, want %v", err, test.want)
				}
			})
		})
	}
}

// A panic in a goroutine of the build would end the program at once.
func TestPanicInTheSourceReachesTheCaller(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	broken := func(func(source.File, error) bool) { panic("broken source") }
	defer func() {
		if r := recover(); !strings.Contains(fmt.Sprint(r), "broken source") {
			t.Errorf("recovered %v", r)
		}
		if got := names(t, dir); len(got) != 0 {
			t.Errorf("files after the build: %q", got)
		}
	}()
	mustBuild(t, filepath.Join(dir, "index.db"), newPolicy(t, nil), index.Source{Name: "vault", Files: broken})
}

func TestFailedRenameRemovesTheTemporaryFile(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the retry on Windows takes seconds")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "index.db")
	files := func(func(source.File, error) bool) {
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Error(err)
		}
	}
	if _, err := index.Build(t.Context(), path, fingerprint, time.Now(), newPolicy(t, nil), []index.Source{{Name: "vault", Files: files}}); err == nil {
		t.Error("Build() replaced a directory")
	}
	if got := names(t, dir); !slices.Equal(got, []string{"index.db"}) {
		t.Errorf("files after the build: %q", got)
	}
}

func TestBuildReplacesOnlyAnIndex(t *testing.T) {
	t.Parallel()
	for text, replaced := range map[string]bool{"": true, "Notes": false, "Notes that are longer than the magic bytes": false} {
		path := filepath.Join(t.TempDir(), "index.db")
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := index.Build(t.Context(), path, fingerprint, time.Now(), newPolicy(t, nil), nil)
		if (err == nil) != replaced {
			t.Errorf("%q: Build() error = %v", text, err)
		}
		if data, err := os.ReadFile(path); err != nil || !replaced && string(data) != text {
			t.Errorf("%q is now %q, error %v", text, data, err)
		}
	}
}

func TestBuildKeepsAnotherDatabase(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "index.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("CREATE TABLE meta (layout); INSERT INTO meta VALUES (1)")
	if err := errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := index.Build(t.Context(), path, fingerprint, time.Now(), newPolicy(t, nil), nil); err == nil {
		t.Error("Build() replaced the database of another program")
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, old) {
		t.Errorf("the database changed, error %v", err)
	}
}

// Two ids must not become the same id in an answer.
func TestIDWithActiveTag(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "index.db")
	report := mustBuild(t, path, newPolicy(t, nil), index.Source{Name: "vault", Files: files(
		file("tag.md", "---\nid: '<script>'\n---\ntext\n"),
		file("escaped.md", "---\nid: '&lt;script>'\n---\ntext\n"),
	)})
	if report.Documents != 1 || len(report.Skipped) != 1 || report.Skipped[0].Path != "tag.md" {
		t.Errorf("report %+v, want only tag.md skipped", report)
	}
}

// The key is " status" and not status, so the policy cannot judge the document.
func TestBuildSkipsAPolicyKeyWithASpaceFromAnAlias(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "index.db")
	report := mustBuild(t, path, newPolicy(t, nil), index.Source{Name: "vault", Files: files(
		file("alias.md", "---\nnote: &k \" status\"\n*k : active\n---\ntext\n"),
		file("plain.md", "---\nstatus: active\n---\ntext\n"),
	)})
	if report.Documents != 1 || len(report.Skipped) != 1 || report.Skipped[0].Path != "alias.md" {
		t.Errorf("report %+v, want only alias.md skipped", report)
	}
}

func TestBuildRemovesAbandonedFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	old := time.Now().Add(-25 * time.Hour)
	for name, changed := range map[string]time.Time{
		"index.db.123.tmp":    old,
		"index.db.456.tmp":    time.Now(),
		"index.db.backup.tmp": old,
		"index.db..tmp":       old,
		"other.db.789.tmp":    old,
	} {
		name = filepath.Join(dir, name)
		if err := os.WriteFile(name, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(name, changed, changed); err != nil {
			t.Fatal(err)
		}
	}
	mustBuild(t, filepath.Join(dir, "index.db"), newPolicy(t, nil))
	want := []string{"index.db", "index.db..tmp", "index.db.456.tmp", "index.db.backup.tmp", "other.db.789.tmp"}
	if got := names(t, dir); !slices.Equal(got, want) {
		t.Errorf("files after the build: %q, want %q", got, want)
	}
}

// Many small notes must not fill the disk either.
func TestSmallNotesMakeASmallIndex(t *testing.T) {
	t.Parallel()
	for _, word := range []string{"w", "<"} {
		for _, sections := range []int{70, 430, 1000} {
			var b strings.Builder
			for level := range 5 {
				fmt.Fprintf(&b, "%s %s\n", strings.Repeat("#", level+1), strings.Repeat(word, 990))
			}
			b.WriteString(strings.Repeat("###### a\n", sections))
			var notes []source.File
			for i := range 10 {
				notes = append(notes, file(fmt.Sprintf("%d.md", i), b.String()))
			}
			path := filepath.Join(t.TempDir(), "index.db")
			mustBuild(t, path, newPolicy(t, nil), index.Source{Name: "vault", Files: files(notes...)})
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if size := info.Size() / int64(len(notes)); size > 4<<20 {
				t.Errorf("%d sections below %q: each note of %d bytes takes %d bytes in the index", sections, word, b.Len(), size)
			}
		}
	}
}

func TestOpenRefusesAnotherIndex(t *testing.T) {
	t.Parallel()
	change := func(statement string) func(*testing.T, string) {
		return func(t *testing.T, path string) {
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec(statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	write := func(text string) func(*testing.T, string) {
		return func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	const view = "DROP TABLE sources; CREATE VIEW sources AS SELECT 'vault' AS name, 1 AS accepted, 1 AS found; PRAGMA writable_schema = ON;"
	for _, test := range []struct {
		name   string
		damage func(*testing.T, string)
		want   string // a part of the error, empty when Open succeeds
	}{
		{"same", func(*testing.T, string) {}, ""},
		{"other configuration", change("UPDATE meta SET fingerprint = 'two'"), "configuration"},
		{"other word rules", change("UPDATE meta SET words = '0'"), "word rules"},
		// It could show a text file whose audience layout 1 did not read.
		{"older layout", change("UPDATE meta SET layout = 1"), "layout 1"},
		// It could show a document whose front matter has a look-alike of a policy field.
		{"layout before the full comparison of names", change("UPDATE meta SET layout = 2"), "layout 2"},
		{"layout without the headings", change("UPDATE meta SET layout = 3"), "layout 3"},
		{"layout without the frequent terms", change("UPDATE meta SET layout = 4"), "layout 4"},
		{"layout without the accepted numbers", change("UPDATE meta SET layout = 5"), "layout 5"},
		{"layout without the time of the build", change("UPDATE meta SET layout = 6"), "layout 6"},
		{"layout with titles of any length", change("UPDATE meta SET layout = 7"), "layout 7"},
		{"layout without the words of names", change("UPDATE meta SET layout = 8"), "layout 8"},
		{"other layout", change("DROP TABLE meta; CREATE TABLE meta (layout); INSERT INTO meta VALUES (99)"), "layout 99"},
		// A query on a view may never end.
		{"view", change(view), "damaged"},
		// SQLite takes these types for a view too.
		{"view in capitals", change(view + "UPDATE sqlite_schema SET type = 'VIEW' WHERE name = 'sources'"), "damaged"},
		{"view as a BLOB", change(view + "UPDATE sqlite_schema SET type = CAST('view' AS BLOB) WHERE name = 'sources'"), "damaged"},
		{"trigger", change("CREATE TRIGGER t AFTER INSERT ON meta BEGIN DELETE FROM meta; END"), "damaged"},
		{"empty file", write(""), "index.db: the file is empty"},
		{"no database", write(strings.Repeat("text ", 1000)), "index.db is not an index: "},
		{"database of another program", change("PRAGMA application_id = 1"), "index.db is not an index: "},
		{"missing", func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}, "index.db: "},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "index.db")
			mustBuild(t, path, newPolicy(t, nil))
			test.damage(t, path)
			r, err := index.Open(t.Context(), path, fingerprint)
			if err == nil {
				if err := r.Close(); err != nil {
					t.Error(err)
				}
			}
			if (err == nil) != (test.want == "") || err != nil && !strings.Contains(err.Error(), test.want) {
				t.Errorf("Open() error = %v, want %q", err, test.want)
			}
		})
	}
}

// The SQLite driver works only with the version of libc that it was made with.
func TestLibcVersionFitsTheDriver(t *testing.T) {
	t.Parallel()
	list := func(format, module string) string {
		out, err := exec.CommandContext(t.Context(), "go", "list", "-m", "-f", format, module).Output()
		if err != nil {
			t.Fatalf("go list %s: %v", module, err)
		}
		return strings.TrimSpace(string(out))
	}
	required, err := os.ReadFile(list("{{.GoMod}}", "modernc.org/sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	want := ""
	for line := range strings.Lines(string(required)) {
		if fields := strings.Fields(line); len(fields) >= 2 && fields[0] == "modernc.org/libc" {
			want = fields[1]
		}
	}
	if got := list("{{.Version}}", "modernc.org/libc"); got != want {
		t.Errorf("go.mod has modernc.org/libc %s, modernc.org/sqlite needs %q", got, want)
	}
}
