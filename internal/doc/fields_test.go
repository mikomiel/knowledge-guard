package doc_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/mikomiel/lorecite/internal/doc"
)

var defaults doc.Fields

var vault = doc.Fields{"id": "uid", "title": "name", "aliases": "aka", "audience": "visibility",
	"status": "state", "sensitivity": "level", "source_class": "kind"}

func TestProfilesGiveTheSameMetadata(t *testing.T) {
	want := doc.Document{ID: "a.b", Title: "T", Aliases: []string{"X-1"}, Audience: []string{"crew"},
		Status: "active", Sensitivity: "public", SourceClass: "curated"}
	for _, tc := range []struct {
		fields doc.Fields
		front  string
	}{
		{nil, "---\nid: a.b\ntitle: T\naliases: X-1\naudience: crew\nstatus: active\nsensitivity: public\nsource_class: curated\n---\n"},
		{vault, "---\nuid: a.b\nname: T\naka: X-1\nvisibility: crew\nstate: active\nlevel: public\nkind: curated\n---\n"},
	} {
		for name, parse := range map[string]func([]byte) (*doc.Document, error){"Markdown": tc.fields.ParseMarkdown, "text": tc.fields.ParseText} {
			got, err := parse([]byte(tc.front))
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			want.BodyStart = len(tc.front)
			got.Properties = nil // TestProperties checks them.
			got.Sections = nil
			if !reflect.DeepEqual(*got, want) {
				t.Errorf("%s with %v: got %+v, want %+v", name, tc.fields, *got, want)
			}
		}
	}
}

// The default name of a mapped field means nothing, also in another spelling.
func TestDefaultNamesOfMappedFields(t *testing.T) {
	front := "---\nid: [a]\ntitle: {a: b}\naliases: [[a]]\naudience: crew\nAudience: 7\nstatus:\nsensitivity: ''\nsource_class: []\n---\n"
	got, err := vault.ParseText([]byte(front))
	if err != nil {
		t.Fatal(err)
	}
	got.Properties = nil // TestProperties checks them.
	if want := (doc.Document{BodyStart: len(front)}); !reflect.DeepEqual(*got, want) {
		t.Errorf("got %+v, want no metadata", *got)
	}
}

// The two keys look the same, so the document must not become visible.
func TestOtherUnicodeForm(t *testing.T) {
	fields := doc.Fields{"audience": "visibilit\u00e9"}
	if got, err := fields.ParseText([]byte("---\nvisibilite\u0301: crew\n---\n")); got != nil || !errors.Is(err, doc.ErrFrontMatter) {
		t.Errorf("document %+v, error %v, want ErrFrontMatter", got, err)
	}
}

func TestSameName(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"status", "STATUS", true},
		{"schutzma\u00dfnahme", "SCHUTZMASSNAHME", true},
		{"schutzma\u00dfnahme", "SCHUTZMA\u1e9eNAHME", true},
		{"\u017ftatus", "Status", true},
		{"\u01c5", "\u01c4", true},
		{"visibilit\u00e9", "VISIBILITE\u0301", true},
		{"\u03b1\u0345", "\u0391\u0399", true}, // iota subscript
		{"visibilite", "visibilit\u00e9", false},
		{"status", "state", false},
	} {
		if got := doc.SameName(tc.a, tc.b); got != tc.want {
			t.Errorf("SameName(%q, %q) = %t", tc.a, tc.b, got)
		}
	}
	// The policy would see no sensitivity, and the document would become visible.
	fields := doc.Fields{"sensitivity": "schutzma\u00dfnahme"}
	if got, err := fields.ParseText([]byte("---\nSCHUTZMASSNAHME: secret\n---\n")); got != nil || !errors.Is(err, doc.ErrFrontMatter) {
		t.Errorf("document %+v, error %v, want ErrFrontMatter", got, err)
	}
}

func TestFrontMatterErrorsWithProfile(t *testing.T) {
	for name, raw := range map[string]string{
		"malformed YAML":         "---\nvisibility: \"crew\n---\n",
		"no closing line":        "---\nvisibility: crew\n",
		"duplicate key":          "---\nvisibility: crew\nvisibility: crew\n---\n",
		"another case":           "---\nVisibility: crew\n---\n",
		"invisible character":    "---\nvisi\u200bbility: crew\n---\n",
		"status in another case": "---\nSTATE: draft\n---\n",
		"space before a name":    "---\n\u00a0level: secret\n---\n",
		"source class like":      "---\nKind: x\n---\n",
		"null audience":          "---\nvisibility:\n---\n",
		"empty audience list":    "---\nvisibility: []\n---\n",
		"number as audience":     "---\nvisibility: 7\n---\n",
		"empty status":           "---\nstate: ''\n---\n",
		"list as sensitivity":    "---\nlevel: [public]\n---\n",
		"boolean as class":       "---\nkind: true\n---\n",
		"list as id":             "---\nuid: [a]\n---\n",
		"mapping as title":       "---\nname: {a: b}\n---\n",
		"list in aliases":        "---\naka: [[a]]\n---\n",
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := vault.ParseMarkdown([]byte(raw)); got != nil || !errors.Is(err, doc.ErrFrontMatter) {
				t.Errorf("document %+v, error %v, want ErrFrontMatter", got, err)
			}
		})
	}
}
