package contract_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

type goldenFile struct {
	DocID     string          `json:"doc_id"`
	Path      string          `json:"path"`
	Bytes     int             `json:"bytes"`
	SHA256    string          `json:"sha256"`
	BodyStart int             `json:"body_start"`
	Sections  []goldenSection `json:"sections"`
	Reason    string          `json:"reason"`
}

type goldenSection struct {
	Level     int      `json:"level"`
	Title     string   `json:"title"`
	Hierarchy []string `json:"hierarchy"`
	Locator   string   `json:"locator"`
	Start     int      `json:"start"`
	OwnEnd    int      `json:"own_end"`
	End       int      `json:"end"`
}

type goldenSections struct {
	Documents  []goldenFile `json:"documents"`
	Unreadable []goldenFile `json:"unreadable"`
}

type visibilityRow struct {
	DocID   string `json:"doc_id"`
	Path    string `json:"path"`
	Visible bool   `json:"visible"`
	Reason  string `json:"reason"`
}

func load[T any](t *testing.T, path string) T {
	t.Helper()
	var value T
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return value
}

func readDocument(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("corpus", filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestGoldenNamesEveryFileOnce(t *testing.T) {
	var files []string
	err := fs.WalkDir(os.DirFS("corpus"), ".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	golden := load[goldenSections](t, "golden/sections.json")
	var inSections, inVisibility []string
	docIDs := map[string]string{}
	for _, f := range golden.Documents {
		inSections = append(inSections, f.Path)
		docIDs[f.Path] = f.DocID
	}
	unreadable := map[string]string{}
	for _, f := range golden.Unreadable {
		inSections = append(inSections, f.Path)
		docIDs[f.Path] = f.Path
		unreadable[f.Path] = f.Reason
	}
	seen := map[string]bool{}
	for _, v := range load[[]visibilityRow](t, "golden/visibility.json") {
		inVisibility = append(inVisibility, v.Path)
		if v.DocID != docIDs[v.Path] {
			t.Errorf("%s: doc_id %q in visibility.json, %q in sections.json", v.Path, v.DocID, docIDs[v.Path])
		}
		if seen[v.DocID] {
			t.Errorf("doc_id %q occurs twice", v.DocID)
		}
		seen[v.DocID] = true
		if v.Visible != (v.Reason == "") {
			t.Errorf("%s: visible = %t with reason %q", v.Path, v.Visible, v.Reason)
		}
		if want, found := unreadable[v.Path]; found && v.Reason != want {
			t.Errorf("%s: reason %q, want %q", v.Path, v.Reason, want)
		}
	}
	slices.Sort(files)
	slices.Sort(inSections)
	slices.Sort(inVisibility)
	if !slices.Equal(inSections, files) {
		t.Errorf("sections.json names %q, the corpus has %q", inSections, files)
	}
	if !slices.Equal(inVisibility, files) {
		t.Errorf("visibility.json names %q, the corpus has %q", inVisibility, files)
	}
}

func TestGoldenFilesAreUnchanged(t *testing.T) {
	golden := load[goldenSections](t, "golden/sections.json")
	for _, f := range slices.Concat(golden.Documents, golden.Unreadable) {
		raw := readDocument(t, f.Path)
		sum := sha256.Sum256(raw)
		if len(raw) != f.Bytes || hex.EncodeToString(sum[:]) != f.SHA256 {
			t.Errorf("%s: %d bytes with sha256 %x, golden data has %d and %s", f.Path, len(raw), sum, f.Bytes, f.SHA256)
		}
		if utf8.Valid(raw) == (f.Reason == "invalid UTF-8") {
			t.Errorf("%s: valid UTF-8 = %t with reason %q", f.Path, utf8.Valid(raw), f.Reason)
		}
	}
	for _, f := range golden.Documents {
		raw := readDocument(t, f.Path)
		if f.BodyStart < 0 || f.BodyStart > len(raw) {
			t.Errorf("%s: body_start %d is outside the file", f.Path, f.BodyStart)
			continue
		}
		if f.DocID != f.Path && !bytes.Contains(raw[:f.BodyStart], []byte("\nid: "+f.DocID)) {
			t.Errorf("%s: the front matter does not hold the id %q", f.Path, f.DocID)
		}
	}
}

// headingAt reads the heading at the start of text. It knows only the markup
// that the headings of the corpus use. The level is 0 when there is no heading.
func headingAt(text []byte) (level int, title string) {
	line, rest, _ := strings.Cut(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(string(text)), "\n")
	line = strings.TrimSpace(strings.ReplaceAll(strings.TrimPrefix(line, "\ufeff"), "`", ""))
	title = strings.TrimLeft(line, "#")
	if level = len(line) - len(title); level > 0 {
		return level, strings.TrimSpace(strings.TrimRight(title, "#"))
	}
	underline, _, _ := strings.Cut(rest, "\n")
	underline = strings.TrimSpace(underline)
	switch {
	case underline == "":
		return 0, title
	case strings.Trim(underline, "=") == "":
		return 1, title
	case strings.Trim(underline, "-") == "":
		return 2, title
	}
	return 0, title
}

func TestGoldenSections(t *testing.T) {
	for _, f := range load[goldenSections](t, "golden/sections.json").Documents {
		t.Run(f.Path, func(t *testing.T) {
			raw := readDocument(t, f.Path)
			previous := f.BodyStart
			used := map[string]bool{}
			var parents []goldenSection
			for i, s := range f.Sections {
				if s.Start < previous || s.Start >= len(raw) {
					t.Fatalf("%q: start %d is not between %d and %d", s.Title, s.Start, previous, len(raw))
				}
				previous = s.Start + 1
				if s.Start > f.BodyStart && raw[s.Start-1] != '\n' && raw[s.Start-1] != '\r' {
					t.Errorf("%q: start %d is not the start of a line", s.Title, s.Start)
				}
				if level, title := headingAt(raw[s.Start:]); s.Level != level || s.Title != title {
					t.Errorf("level %d and title %q, the file has %d and %q at %d", s.Level, s.Title, level, title, s.Start)
				}

				for len(parents) > 0 && parents[len(parents)-1].Level >= s.Level {
					parents = parents[:len(parents)-1]
				}
				parents = append(parents, s)
				var hierarchy []string
				for _, p := range parents {
					hierarchy = append(hierarchy, p.Title)
				}
				if !slices.Equal(s.Hierarchy, hierarchy) {
					t.Errorf("%q: hierarchy %q, want %q", s.Title, s.Hierarchy, hierarchy)
				}

				ownEnd, end := len(raw), len(raw)
				if i+1 < len(f.Sections) {
					ownEnd = f.Sections[i+1].Start
				}
				for _, next := range f.Sections[i+1:] {
					if next.Level <= s.Level {
						end = next.Start
						break
					}
				}
				if s.OwnEnd != ownEnd || s.End != end {
					t.Errorf("%q: own_end %d and end %d, want %d and %d", s.Title, s.OwnEnd, s.End, ownEnd, end)
				}

				locator := strings.Join(strings.FieldsFunc(strings.ToLower(s.Title), func(r rune) bool {
					return !unicode.IsLetter(r) && !unicode.IsDigit(r)
				}), "-")
				if locator == "" {
					locator = "section"
				}
				base := locator
				for n := 2; used[locator]; n++ {
					locator = fmt.Sprintf("%s-%d", base, n)
				}
				used[locator] = true
				if s.Locator != locator {
					t.Errorf("%q: locator %q, want %q", s.Title, s.Locator, locator)
				}
			}
		})
	}
}

func TestQuestionsExpectVisibleDocuments(t *testing.T) {
	visible := map[string]bool{}
	for _, v := range load[[]visibilityRow](t, "golden/visibility.json") {
		visible[v.DocID] = v.Visible
	}
	questions := load[[]struct {
		ID       string   `json:"id"`
		Question string   `json:"question"`
		DocIDs   []string `json:"doc_ids"`
	}](t, "questions.json")
	if len(questions) != 40 {
		t.Errorf("%d questions, want 40", len(questions))
	}
	seen := map[string]bool{}
	for _, q := range questions {
		if seen[q.ID] || q.Question == "" || len(q.DocIDs) == 0 {
			t.Errorf("question %q is repeated or not complete", q.ID)
		}
		seen[q.ID] = true
		for _, docID := range q.DocIDs {
			if !visible[docID] {
				t.Errorf("question %s expects %q, which is not a visible document", q.ID, docID)
			}
		}
	}
}

func TestIdentifierOwners(t *testing.T) {
	rows := load[[]visibilityRow](t, "golden/visibility.json")
	identifiers := load[[]struct {
		Identifier string  `json:"identifier"`
		Kind       string  `json:"kind"`
		DocID      *string `json:"doc_id"`
	}](t, "golden/identifiers.json")
	kinds := map[string]bool{}
	for _, id := range identifiers {
		visible, hidden := map[string]int{}, 0
		for _, v := range rows {
			n := bytes.Count(readDocument(t, v.Path), []byte(id.Identifier))
			if v.Visible {
				visible[v.DocID] = n
			} else {
				hidden += n
			}
		}
		if id.DocID == nil {
			for docID, n := range visible {
				if n > 0 {
					t.Errorf("%s has no visible owner, but %s names it", id.Identifier, docID)
				}
			}
			if hidden == 0 {
				t.Errorf("%s has no owner and is in no hidden document", id.Identifier)
			}
			continue
		}
		kinds[id.Kind] = true
		own := visible[*id.DocID]
		if own == 0 {
			t.Errorf("%s is not in a visible document %q", id.Identifier, *id.DocID)
		}
		if id.Identifier == "ADR-0007" {
			// A search that only counts words must put the owner too low.
			more := 0
			for _, n := range visible {
				if n > own {
					more++
				}
			}
			if more < 2 {
				t.Errorf("%d documents name ADR-0007 more often than its owner, want 2 or more", more)
			}
		}
	}
	for _, kind := range []string{"decision", "equipment", "error", "version", "file"} {
		if !kinds[kind] {
			t.Errorf("no visible document owns an identifier of the kind %q", kind)
		}
	}
}
