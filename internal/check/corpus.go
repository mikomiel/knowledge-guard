// Package check reads the visible documents and finds the problems in their links
// and in their front matter.
package check

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/mikomiel/lorecite/internal/config"
	"github.com/mikomiel/lorecite/internal/doc"
	"github.com/mikomiel/lorecite/internal/index"
	"github.com/mikomiel/lorecite/internal/policy"
	"github.com/mikomiel/lorecite/internal/source"
	"github.com/mikomiel/lorecite/internal/wikilink"
	"github.com/mikomiel/lorecite/internal/words"
)

// Document is a visible document without its text.
type Document struct {
	Source, Path, ID, Title string
	Aliases                 []string
	Meta                    policy.Metadata
	Flagged                 bool
	Links                   []doc.Link

	cut      bool      // The parser did not read all the text of a long block.
	fields   []Finding // of the front matter, without the place of the document
	place    *place
	file     string          // the absolute path, in the form of place.root
	anchors  map[string]bool // nil when the document is not Markdown
	sections *wikilink.Sections
}

// place is where a source has its files.
type place struct {
	directory   string // absolute, without links
	root        string // directory with slashes, NFC
	obsidian    bool
	frontMatter []config.FrontMatter
	names       *source.Names
}

// relative returns the path in the source, or false for a file outside.
func (p *place) relative(file string) (string, bool) {
	if file == p.root {
		return ".", true
	}
	return strings.CutPrefix(file, strings.TrimSuffix(p.root, "/")+"/")
}

// Corpus holds all visible documents of a configuration. It knows nothing about a
// hidden one, so no answer can depend on it.
type Corpus struct {
	Documents []*Document // in the order of the configuration, then of the source
	// Incomplete means that a document could not be read, or that its text was cut.
	Incomplete bool

	places      []*place
	byFile      map[string][]*Document // more than one when sources overlap
	directories map[string]bool        // those above the documents, with the root of the source
	byName      map[string][]*Document // by the keys of wikilink.Names
	byID        map[string][]*Document // by the identifiers that the index has too
}

// Read reads the documents that the rules show from the sources, without an index.
func Read(ctx context.Context, c *config.Config, rules policy.Rules) (*Corpus, error) {
	corpus := &Corpus{byFile: map[string][]*Document{}, directories: map[string]bool{},
		byName: map[string][]*Document{}, byID: map[string][]*Document{}}
	places := map[string]*place{}
	var sources []index.Source
	for _, s := range c.Sources {
		commit, files, err := source.Read(ctx, s)
		if err != nil {
			return nil, fmt.Errorf("source %s: %w", s.Name, err)
		}
		names, err := source.ReadNames(ctx, s, commit)
		if err != nil {
			return nil, fmt.Errorf("source %s: %w", s.Name, err)
		}
		root, err := config.RealPath(s.Path)
		if err != nil {
			return nil, fmt.Errorf("source %s: %w", s.Name, err)
		}
		p := &place{root, norm.NFC.String(path.Clean(filepath.ToSlash(root))), s.Obsidian, s.Check.FrontMatter, names}
		places[s.Name] = p
		corpus.places = append(corpus.places, p)
		sources = append(sources, index.Source{Name: s.Name, Commit: commit, Files: files, Fields: s.Fields, Obsidian: s.Obsidian})
	}
	// Nobody may print the path or the reason, so they stay here.
	unreadable := func(index.Skipped) { corpus.Incomplete = true }
	for d, err := range index.Documents(ctx, rules, sources, unreadable) {
		if err != nil {
			return nil, err
		}
		corpus.add(places[d.Source], d)
	}
	return corpus, nil
}

// Cut names the visible documents with a block of text that is too long for the parser.
// They make the corpus incomplete, and the command index does not name them.
func (c *Corpus) Cut(rules policy.Rules) ([]string, error) {
	var names []string
	for _, d := range c.Documents {
		if !d.cut {
			continue
		}
		name, err := rules[d.Source].Release(d.Meta, d.Flagged, d.Source+":"+d.Path)
		if err != nil {
			return nil, err
		}
		names = append(names, name.Text())
	}
	return names, nil
}

func (c *Corpus) add(p *place, from index.Document) {
	links := from.File.Links(p.obsidian)
	c.Incomplete = c.Incomplete || links.Truncated
	d := &Document{
		Source: from.Source, Path: from.Path, ID: from.ID, Title: from.File.Title, Aliases: from.File.Aliases,
		Meta: from.Meta, Flagged: from.Flagged, Links: links.Links, cut: links.Truncated,
		fields: checkFields(p.frontMatter, from.Path, from.File.Properties),
		place:  p, file: norm.NFC.String(path.Join(p.root, from.Path)), anchors: links.Anchors, sections: sections(from.File),
	}
	c.Documents = append(c.Documents, d)
	c.byFile[d.file] = append(c.byFile[d.file], d)
	// No early end at a known directory: it can come from an inner source.
	for dir := d.file; dir != p.root; {
		dir = path.Dir(dir)
		c.directories[dir] = true
	}
	for _, key := range wikilink.Names(d.Path) {
		c.byName[key] = append(c.byName[key], d)
	}
	identifiers := []string{words.Identifier(from.File.ID)}
	for _, alias := range d.Aliases {
		identifiers = append(identifiers, words.Identifier(alias))
	}
	slices.Sort(identifiers)
	for _, identifier := range slices.Compact(identifiers) {
		if identifier != "" {
			c.byID[identifier] = append(c.byID[identifier], d)
		}
	}
}

// sections returns the text before the first heading and then each section. Short
// stays nil: a link with a heading that an answer cut leads nowhere in Obsidian.
func sections(f doc.File) *wikilink.Sections {
	whole := f.Sections
	if slices.ContainsFunc(whole, func(s doc.Section) bool { return strings.HasSuffix(s.Title, "...") }) {
		whole = doc.Sections(f.Text[f.BodyStart:]) // The File has only the start of a long heading.
	}
	end := len(f.Text)
	if len(f.Sections) > 0 {
		end = f.Sections[0].Start
	}
	list := []wikilink.Section{{Blocks: blocks(f.Text[f.BodyStart:end])}}
	for i, s := range f.Sections {
		list = append(list, wikilink.Section{Hierarchy: whole[i].Hierarchy, Blocks: blocks(f.Text[s.Start:s.OwnEnd])})
	}
	return wikilink.NewSections(list)
}

// blocks returns copies, because an id shares the memory of the whole text.
func blocks(text []byte) []string {
	ids := wikilink.Blocks(string(text))
	for i, id := range ids {
		ids[i] = strings.Clone(id)
	}
	return ids
}
