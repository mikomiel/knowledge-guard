package check

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/mikomiel/lorecite/internal/doc"
	"github.com/mikomiel/lorecite/internal/index"
	"github.com/mikomiel/lorecite/internal/policy"
)

// Graph says which documents link to which. The settings of a check do not change
// it, so that two runs can be compared.
type Graph struct {
	// Incomplete is the one of the Corpus.
	Incomplete bool    `json:"incomplete"`
	Metrics    Metrics `json:"metrics"`
	Documents  []Node  `json:"documents"` // sorted by Source
}

// Metrics are the numbers of a Graph.
type Metrics struct {
	Documents       int        `json:"documents"`
	Links           LinkCounts `json:"links"`
	WithoutOutgoing int        `json:"without_outgoing"`
	WithoutIncoming int        `json:"without_incoming"`
}

// LinkCounts counts links and not pairs of documents. External links are in none.
type LinkCounts struct {
	Resolved  int `json:"resolved"`
	Broken    int `json:"broken"`
	Unchecked int `json:"unchecked"`
}

// Node is one document of a Graph.
type Node struct {
	Source     string   `json:"source"` // a citation without a commit
	DocID      string   `json:"doc_id"`
	LinksTo    []string `json:"links_to"`
	LinkedFrom []string `json:"linked_from"`
	Broken     int      `json:"broken"`
	// Incomplete is on each node, so that a reader of one node does not miss it.
	Incomplete bool `json:"incomplete,omitzero"`
}

// Graph returns the graph of the documents. The rules are those of Read.
func (c *Corpus) Graph(ctx context.Context, rules policy.Rules) (Graph, error) {
	citation := func(d *Document) string { return index.Citation(d.Source, "", d.Path, "") }
	documents := slices.SortedFunc(slices.Values(c.Documents), func(a, b *Document) int {
		return cmp.Compare(citation(a), citation(b))
	})
	g := Graph{Incomplete: c.Incomplete, Metrics: Metrics{Documents: len(documents)}, Documents: make([]Node, len(documents))}
	at := make(map[*Document]int, len(documents))
	for i, d := range documents {
		source, err := rules[d.Source].Release(d.Meta, d.Flagged, citation(d))
		if err != nil {
			return Graph{}, err
		}
		id, err := rules[d.Source].Release(d.Meta, d.Flagged, d.ID)
		if err != nil {
			return Graph{}, err
		}
		g.Documents[i] = Node{Source: source.Text(), DocID: id.Text(), Incomplete: c.Incomplete}
		at[d] = i
	}
	links := &g.Metrics.Links
	for i, d := range documents {
		if ctx.Err() != nil {
			break
		}
		node, targets := &g.Documents[i], map[int]bool{}
		// Many references can share one long target, so each target is resolved once.
		resolved := map[doc.Link]Target{}
		for _, link := range d.Links {
			link.Line = 0
			t, known := resolved[link]
			if !known {
				t = c.Resolve(d, link)
				resolved[link] = t
			}
			switch {
			case t.State == External:
			case t.State == Unchecked:
				links.Unchecked++
			case t.State == Missing || t.State == Ambiguous || t.NoAnchor:
				links.Broken++
				node.Broken++
			default:
				links.Resolved++
			}
			// A wrong anchor keeps the edge, because the document exists.
			if t.Document != nil && t.Document != d {
				targets[at[t.Document]] = true
			}
		}
		// The order of the documents is that of the citations, so both lists are sorted.
		for _, to := range slices.Sorted(maps.Keys(targets)) {
			node.LinksTo = append(node.LinksTo, g.Documents[to].Source)
			g.Documents[to].LinkedFrom = append(g.Documents[to].LinkedFrom, node.Source)
		}
	}
	for _, node := range g.Documents {
		if len(node.LinksTo) == 0 {
			g.Metrics.WithoutOutgoing++
		}
		if len(node.LinkedFrom) == 0 {
			g.Metrics.WithoutIncoming++
		}
	}
	return g, ctx.Err()
}
