package check

import (
	"errors"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/mikomiel/lorecite/internal/doc"
	"github.com/mikomiel/lorecite/internal/wikilink"
	"github.com/mikomiel/lorecite/internal/words"
)

// State says what is known about the target of a link.
type State int

const (
	Resolved  State = iota // a document, another file or a directory
	External               // not the subject of a check, such as a web address
	Unchecked              // outside of the sources, or behind a symbolic link
	Missing                // also a hidden or an excluded document
	Ambiguous              // a wikilink that fits more than one document
)

// Target is where a link leads.
type Target struct {
	State    State
	Document *Document // nil for another file or a directory
	// Path is the path in the source, or the name in a wikilink that leads to no
	// document. It is empty for a target outside of the sources.
	Path     string
	NoAnchor bool // The document exists, but its anchor does not.
}

var (
	// One letter before the colon is a drive of Windows and no scheme.
	external = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]+:|//|\{)|\{\{|\{%|\$\{`)
	// GitHub gives these to the lines of a file.
	lineAnchor = regexp.MustCompile(`^L[0-9]+(C[0-9]+)?(-L?[0-9]+(C[0-9]+)?)?$`)
)

// Resolve says where the link of the document leads. It does not touch the disk. A
// link to a hidden document has the same result as one to a missing document.
func (c *Corpus) Resolve(from *Document, link doc.Link) Target {
	if link.Form == doc.Wikilink || link.Form == doc.Embed {
		return c.resolveWikilink(from, link.Target)
	}
	target := strings.TrimSpace(link.Target)
	if external.MatchString(target) {
		return Target{State: External}
	}
	target, fragment, _ := strings.Cut(target, "#")
	file, _, _ := strings.Cut(target, "?")
	file = unescape(file)
	t := c.resolvePath(from, file)
	if t.State == Missing && from.place.obsidian && link.Form != doc.HTML {
		// Obsidian also looks for a file with this name in the whole vault.
		t.State, t.Document = c.find(from, wikilink.Link{Name: norm.NFC.String(file)})
		if t.Document != nil {
			t.Path = t.Document.Path
		}
	}
	fragment, _, _ = strings.Cut(fragment, ":~:") // A browser looks for the text after it.
	t.NoAnchor = t.Document != nil && !t.Document.hasAnchor(unescape(fragment))
	return t
}

func unescape(s string) string {
	if decoded, err := url.PathUnescape(s); err == nil {
		return decoded
	}
	return s
}

func (c *Corpus) resolvePath(from *Document, file string) Target {
	if file == "" {
		return Target{Document: from, Path: from.Path}
	}
	start := path.Dir(from.file)
	if strings.HasPrefix(file, "/") {
		start = from.place.root
	}
	file = norm.NFC.String(path.Join(start, file))
	t := Target{State: Unchecked}
	// Sources can lie in each other. A file exists when one of them has it. The
	// innermost one knows best whether the path goes through a link: the commit of
	// an outer one can lack the entry, and an inner one can start behind a submodule.
	innermost := 0
	for _, p := range slices.Concat([]*place{from.place}, c.places) {
		relative, inside := p.relative(file)
		if !inside {
			continue
		}
		if t.Path == "" {
			t.Path = relative
		}
		if p.names.Has(relative) {
			t.State = Resolved
			break
		}
		if len(p.root) > innermost { // The own source comes first and wins for an equal root.
			innermost, t.State = len(p.root), Missing
			if p.names.Opaque(relative) {
				t.State = Unchecked
			}
		}
	}
	if found := c.byFile[file]; len(found) > 0 {
		own := slices.IndexFunc(found, func(d *Document) bool { return d.place == from.place })
		t.State, t.Document = Resolved, found[max(own, 0)]
		t.Path = t.Document.Path // It can be in another source, or in another Unicode form.
	} else if c.directories[file] {
		t.State = Resolved
	}
	return t
}

func (c *Corpus) resolveWikilink(from *Document, target string) Target {
	// As in get, an id can have the text of a link.
	for _, d := range c.byID[words.Identifier(target)] {
		if d.ID == target {
			return Target{Document: d, Path: d.Path}
		}
	}
	l, ok := wikilink.Parse(target)
	if !ok {
		return Target{State: Missing}
	}
	t := Target{Document: from, Path: strings.TrimPrefix(l.Name, "/")}
	if l.Name != "" {
		t.State, t.Document = c.find(from, l)
	}
	if d := t.Document; d != nil {
		t.Path = d.Path
		t.NoAnchor = d.anchors != nil && (l.Block != "" || len(l.Headings) > 0) && d.sections.Find(l) < 0
	}
	return t
}

// find looks for the document that the link names, and then for another file.
func (c *Corpus) find(from *Document, l wikilink.Link) (State, *Document) {
	in := func(documents map[string][]*Document) func(string) ([]*Document, error) {
		return func(key string) ([]*Document, error) { return documents[key], nil }
	}
	d, err := wikilink.Find(l, in(c.byName), in(c.byID))
	switch {
	case err == nil:
		return Resolved, d
	case errors.Is(err, wikilink.ErrAmbiguous):
		return Ambiguous, nil
	case from.place.names.Attachment(l.Name):
		return Resolved, nil
	case from.place.names.OpaqueName(l.Name):
		return Unchecked, nil
	}
	return Missing, nil
}

// hasAnchor follows the syntax of the source of the target, because a reader opens
// the target there.
func (d *Document) hasAnchor(fragment string) bool {
	lower := strings.ToLower(fragment)
	// GitHub writes each anchor with this prefix into its page, so both forms work.
	if d.anchors == nil || lower == "" || lower == "top" || lineAnchor.MatchString(fragment) ||
		d.anchors[lower] || d.anchors[strings.TrimPrefix(lower, "user-content-")] {
		return true
	}
	return d.place.obsidian && d.sections.Find(wikilink.Fragment(fragment)) >= 0
}
