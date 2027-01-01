package check

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"

	"github.com/mikomiel/lorecite/internal/config"
	"github.com/mikomiel/lorecite/internal/doc"
	"github.com/mikomiel/lorecite/internal/policy"
)

// Finding is one problem of a visible document.
type Finding struct {
	Rule    string `json:"rule"` // one of config.CheckRules
	Source  string `json:"source"`
	Path    string `json:"path"`
	File    string `json:"file,omitzero"` // relative to the current directory, empty when not below it
	Line    int    `json:"line"`          // from 1
	Subject string `json:"subject"`       // the link as written, or the field as the configuration has it
	Message string `json:"message"`

	target string // the target of the link, when Subject shows another text
	digest string // see Entry.Digest
}

// compare is the order of the findings of one document.
func compare(a, b Finding) int {
	return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Rule, b.Rule),
		cmp.Compare(a.Subject, b.Subject), cmp.Compare(a.Message, b.Message))
}

// Report is the result for all documents of a corpus.
type Report struct {
	// Incomplete is that of the Corpus. Then no finding proves nothing.
	Incomplete  bool      `json:"incomplete"`
	Documents   int       `json:"documents"`
	Unchecked   int       `json:"unchecked"` // links whose target nobody can know
	*Comparison           // nil without a baseline
	Findings    []Finding `json:"findings"` // in the order of the corpus, then of compare
	// Visible has the source and the path of each document, as in the findings.
	Visible map[[2]string]bool `json:"-"`
}

// Run checks the documents that Read got with the same configuration and rules.
func Run(corpus *Corpus, c *config.Config, rules policy.Rules) (Report, error) {
	report := Report{Incomplete: corpus.Incomplete, Documents: len(corpus.Documents), Visible: map[[2]string]bool{}}
	settings := map[string]config.Check{}
	for _, s := range c.Sources {
		settings[s.Name] = s.Check
	}
	current := currentDirectory()
	for _, d := range corpus.Documents {
		release := func(text string) (string, error) {
			released, err := rules[d.Source].Release(d.Meta, d.Flagged, text)
			return released.Text(), err
		}
		path, err := release(d.Path)
		if err != nil {
			return Report{}, err
		}
		report.Visible[[2]string{d.Source, path}] = true
		file, err := release(relative(current, d))
		if err != nil {
			return Report{}, err
		}
		found := slices.Clone(d.fields)
		// Many references can share one long target, so each target is judged once.
		judged := map[doc.Link]Finding{}
		for _, link := range d.Links {
			line := link.Line
			link.Line = 0
			f, known := judged[link]
			if !known {
				f = corpus.judge(d, link, settings[d.Source])
				if f.Subject, err = release(link.Target); err != nil {
					return Report{}, err
				}
				if f.Subject != link.Target {
					f.target = link.Target
				}
				judged[link] = f
			}
			switch f.Rule {
			case "":
			case unchecked:
				report.Unchecked++
			default:
				f.Line = line
				found = append(found, f)
			}
		}
		slices.SortFunc(found, compare)
		for _, f := range found {
			if !settings[d.Source].Off[f.Rule] {
				f.Source, f.Path, f.File = d.Source, path, file
				if path != d.Path || f.target != "" {
					f.digest, f.target = digest(d.Path, cmp.Or(f.target, f.Subject)), ""
				}
				report.Findings = append(report.Findings, f)
			}
		}
	}
	return report, nil
}

// unchecked stands for a rule in the result of judge. No finding has it.
const unchecked = "unchecked"

// judge returns the rule and the message for a link, without a rule for a good one.
// A message never says that a target is hidden, or which documents a name fits.
func (c *Corpus) judge(from *Document, link doc.Link, settings config.Check) Finding {
	target := c.Resolve(from, link)
	// A target outside of the sources has no path that a pattern could name.
	if target.Path != "" && settings.Ignores(target.Path) {
		return Finding{}
	}
	wikilink := link.Form == doc.Wikilink || link.Form == doc.Embed
	switch {
	case target.State == Unchecked:
		return Finding{Rule: unchecked}
	case target.State == Missing && wikilink:
		return Finding{Rule: "wikilink-target", Message: "no visible document has this name"}
	case target.State == Missing:
		return Finding{Rule: "link-target", Message: "no visible document or file has this path"}
	case target.State == Ambiguous:
		return Finding{Rule: "link-ambiguous", Message: "more than one document has this name"}
	case target.NoAnchor:
		return Finding{Rule: "link-anchor", Message: "the target has no such heading or anchor"}
	}
	return Finding{}
}

// currentDirectory has no links, as the directory of a source. It is empty when
// nobody can know it: then no finding has a File.
func currentDirectory() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return ""
	}
	return dir
}

// relative returns the path of the document below the directory, or "". A path with
// ".." or an absolute one could show the name of a user or a host.
func relative(directory string, d *Document) string {
	file, err := filepath.Rel(directory, filepath.Join(d.place.directory, filepath.FromSlash(d.Path)))
	if err != nil || !filepath.IsLocal(file) {
		return ""
	}
	return filepath.ToSlash(file)
}
