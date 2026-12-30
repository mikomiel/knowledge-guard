// Command baseline measures plain BM25 on the reference corpus. The result is
// the number that a real search has to beat. Run it from the repository root:
//
//	go run ./tests/contract/baseline         # write baseline.json
//	go run ./tests/contract/baseline -check  # exit 1 when it differs
package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

const (
	k1     = 1.2
	b      = 0.75
	cutoff = 5
)

type questionRank struct {
	ID string `json:"id"`
	// Rank is the place of the first expected document, or null when no
	// expected document shares a term with the question.
	Rank *int `json:"rank"`
}

type report struct {
	// Recall is the mean share of the expected documents in the first five.
	Recall float64 `json:"recall_at_5"`
	// MRR is the mean of 1/rank, with 0 for a null rank.
	MRR       float64        `json:"mrr"`
	Questions []questionRank `json:"questions"`
}

type chunk struct {
	docID  string
	counts map[string]int
	length int
}

func main() {
	check := flag.Bool("check", false, "compare baseline.json and do not write it")
	flag.Parse()
	if err := run(filepath.Join("tests", "contract"), *check); err != nil {
		fmt.Fprintln(os.Stderr, "baseline:", err)
		os.Exit(1)
	}
}

func run(dir string, check bool) error {
	result, err := measure(dir)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return fmt.Errorf("encode result: %w", err)
	}
	data = append(data, '\n')
	path := filepath.Join(dir, "baseline", "baseline.json")
	if !check {
		return os.WriteFile(path, data, 0o644)
	}
	committed, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(committed, data) {
		return errors.New("baseline.json differs from the measured result; see REFERENCE.md")
	}
	return nil
}

func measure(dir string) (report, error) {
	chunks, err := loadChunks(dir)
	if err != nil {
		return report{}, err
	}
	var questions []struct {
		ID       string   `json:"id"`
		Question string   `json:"question"`
		DocIDs   []string `json:"doc_ids"`
	}
	if err := readJSON(filepath.Join(dir, "questions.json"), &questions); err != nil {
		return report{}, err
	}
	if len(questions) == 0 {
		return report{}, errors.New("questions.json has no questions")
	}
	var result report
	for _, q := range questions {
		if len(q.DocIDs) == 0 {
			return report{}, fmt.Errorf("question %s expects no document", q.ID)
		}
		row := questionRank{ID: q.ID}
		found := 0
		for i, docID := range rank(chunks, q.Question) {
			if !slices.Contains(q.DocIDs, docID) {
				continue
			}
			if row.Rank == nil {
				row.Rank = new(i + 1)
				result.MRR += 1 / float64(i+1)
			}
			if i < cutoff {
				found++
			}
		}
		result.Recall += float64(found) / float64(len(q.DocIDs))
		result.Questions = append(result.Questions, row)
	}
	result.Recall = round(result.Recall/float64(len(questions)), 6)
	result.MRR = round(result.MRR/float64(len(questions)), 6)
	return result, nil
}

// loadChunks reads the sections of the visible documents. A chunk without a
// term is left out, so it does not count in N or in the mean length.
func loadChunks(dir string) ([]chunk, error) {
	var visibility []struct {
		DocID   string `json:"doc_id"`
		Visible bool   `json:"visible"`
	}
	if err := readJSON(filepath.Join(dir, "golden", "visibility.json"), &visibility); err != nil {
		return nil, err
	}
	visible := map[string]bool{}
	for _, v := range visibility {
		visible[v.DocID] = v.Visible
	}
	var golden struct {
		Documents []struct {
			DocID     string `json:"doc_id"`
			Path      string `json:"path"`
			BodyStart int    `json:"body_start"`
			Sections  []struct {
				Start  int `json:"start"`
				OwnEnd int `json:"own_end"`
			} `json:"sections"`
		} `json:"documents"`
	}
	if err := readJSON(filepath.Join(dir, "golden", "sections.json"), &golden); err != nil {
		return nil, err
	}
	var chunks []chunk
	for _, doc := range golden.Documents {
		if !visible[doc.DocID] {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, "corpus", filepath.FromSlash(doc.Path)))
		if err != nil {
			return nil, err
		}
		preambleEnd := len(raw)
		if len(doc.Sections) > 0 {
			preambleEnd = doc.Sections[0].Start
		}
		spans := [][2]int{{doc.BodyStart, preambleEnd}}
		for _, s := range doc.Sections {
			spans = append(spans, [2]int{s.Start, s.OwnEnd})
		}
		for _, span := range spans {
			if span[0] < 0 || span[0] > span[1] || span[1] > len(raw) {
				return nil, fmt.Errorf("%s: section %v is outside the file", doc.Path, span)
			}
			words := terms(string(raw[span[0]:span[1]]))
			if len(words) == 0 {
				continue
			}
			c := chunk{docID: doc.DocID, counts: map[string]int{}, length: len(words)}
			for _, w := range words {
				c.counts[w]++
			}
			chunks = append(chunks, c)
		}
	}
	return chunks, nil
}

// rank returns the documents that share a term with the query, best first.
//
// Okapi BM25, summed over the distinct terms t of the query:
//
//	idf(t)   = ln(1 + (N - df + 0.5) / (df + 0.5))
//	score(t) = idf(t) * tf * (k1 + 1) / (tf + k1 * (1 - b + b * length / mean))
//
// N is the number of chunks, df the number of chunks that hold t, tf the count
// of t in the chunk, length the number of terms in the chunk and mean the mean
// length. A document has the score of its best chunk.
func rank(chunks []chunk, query string) []string {
	total := 0
	for _, c := range chunks {
		total += c.length
	}
	mean := float64(total) / float64(len(chunks))
	words := terms(query)
	slices.Sort(words)
	words = slices.Compact(words)

	scores := make([]float64, len(chunks))
	for _, w := range words {
		df := 0
		for _, c := range chunks {
			if c.counts[w] > 0 {
				df++
			}
		}
		idf := math.Log(1 + (float64(len(chunks)-df)+0.5)/(float64(df)+0.5))
		for i, c := range chunks {
			tf := float64(c.counts[w])
			scores[i] += idf * tf * (k1 + 1) / (tf + k1*(1-b+b*float64(c.length)/mean))
		}
	}
	best := map[string]float64{}
	for i, c := range chunks {
		// The last bits differ between processors, and a tie must stay a tie.
		if s := round(scores[i], 9); s > best[c.docID] {
			best[c.docID] = s
		}
	}
	docIDs := make([]string, 0, len(best))
	for id := range best {
		docIDs = append(docIDs, id)
	}
	slices.SortFunc(docIDs, func(x, y string) int {
		return cmp.Or(cmp.Compare(best[y], best[x]), cmp.Compare(x, y))
	})
	return docIDs
}

func terms(text string) []string {
	return strings.FieldsFunc(norm.NFC.String(strings.ToLower(text)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

func round(x float64, digits int) float64 {
	scale := math.Pow10(digits)
	return math.Round(x*scale) / scale
}

func readJSON(path string, target any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, target); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}
