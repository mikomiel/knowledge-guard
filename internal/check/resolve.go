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
	// In a wikilink, one colon can be a part of a name.
	webAddress  = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]+:)?//`)
	placeholder = regexp.MustCompile(`^\{|\{\{|\{%|\$\{`)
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
		// Obsidian also reads the path as the name in a wikilink.
		found := c.find(from, norm.NFC.String(file))
		t.State, t.Document = found.State, found.Document
		if t.Document != nil {
			t.Path = found.Path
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
	t := Target{Document: from, Path: from.Path}
	if l.Name != "" {
		t = c.find(from, l.Name)
	}
	if d := t.Document; d != nil {
		t.NoAnchor = d.anchors != nil && (l.Block != "" || len(l.Headings) > 0) && d.sections.Find(l) < 0
	}
	anyHeading := slices.ContainsFunc(l.Headings, placeholder.MatchString)
	if t.State == Missing && (anyHeading || webAddress.MatchString(l.Name) || placeholder.MatchString(l.Name)) {
		return Target{State: External}
	}
	t.NoAnchor = t.NoAnchor && !anyHeading
	return t
}

// find looks for the document or the other file that a wikilink names. A name with
// ./ or ../ starts at the folder of the note. Another name with a folder starts
// there only when nothing fits it from the root, as in Obsidian. The other sources
// come last, because Obsidian does not know them.
func (c *Corpus) find(from *Document, name string) Target {
	folder := path.Dir(from.Path)
	if strings.HasPrefix(name, "./") || strings.HasPrefix(name, "../") {
		return c.findFile(from, folder, name)
	}
	if strings.Contains(name, "/") {
		found := c.findFile(from, ".", name)
		if found.State == Missing && !strings.HasPrefix(name, "/") {
			found = c.findFile(from, folder, name)
		}
		if found.State != Missing {
			return found
		}
	}
	in := func(documents map[string][]*Document) func(string) ([]*Document, error) {
		return func(key string) ([]*Document, error) { return documents[key], nil }
	}
	t := Target{Path: strings.TrimPrefix(name, "/")}
	d, err := wikilink.Find(wikilink.Link{Name: name}, in(c.byName), in(c.byID))
	switch {
	case err == nil:
		return Target{Document: d, Path: d.Path}
	case errors.Is(err, wikilink.ErrAmbiguous):
		t.State = Ambiguous
	default:
		t.State = from.place.otherFile(name)
	}
	return t
}

// findFile takes the name as a path from a folder in the source of the note. The path
// names one place, so an id, an alias and the same path in another source do not fit.
func (c *Corpus) findFile(from *Document, folder, name string) Target {
	file := norm.NFC.String(path.Join(folder, name))
	if strings.HasPrefix(file+"/", "../") {
		return Target{State: Missing, Path: name}
	}
	switch name[strings.LastIndexByte(name, '/')+1:] {
	case "", ".", "..":
		file += "/" // The name is that of a folder. Join drops this, and then a note would fit.
	}
	// Sources can lie in each other, so another one can show what the own one leaves
	// out. As for a path, a file that one of them has wins over the word of the innermost.
	t, innermost := Target{State: Missing, Path: file}, 0
	absolute := strings.TrimSuffix(from.place.root, "/") + "/" + file
	for _, p := range slices.Concat([]*place{from.place}, c.places) {
		relative, inside := p.relative(absolute)
		if !inside {
			continue
		}
		var found *Document
		for _, d := range c.byName[wikilink.Link{Name: "/" + relative}.File()] {
			if d.place != p {
				continue
			}
			if found != nil {
				return Target{State: Ambiguous, Path: file}
			}
			found = d
		}
		if found != nil {
			return Target{Document: found, Path: found.Path}
		}
		state := p.otherFile("/" + relative)
		if state == Resolved || t.State != Resolved && len(p.root) > innermost {
			innermost, t.State = len(p.root), state
		}
	}
	return t
}

// otherFile says what is known about a name in a wikilink that fits no document.
func (p *place) otherFile(name string) State {
	switch {
	case p.names.Attachment(name):
		return Resolved
	case p.names.OpaqueName(name):
		return Unchecked
	}
	return Missing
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
