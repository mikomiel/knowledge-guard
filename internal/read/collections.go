package read

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mikomiel/knowledge-guard/internal/index"
	"github.com/mikomiel/knowledge-guard/internal/policy"
)

// Collections is the answer of list_collections. tests/contract describes it.
type Collections struct {
	IndexIncomplete bool         `json:"index_incomplete"`
	Collections     []Collection `json:"collections"`
}

// A Collection is a source with at least one visible document. The answer leaves
// out a source without one, because its name says that something is hidden.
type Collection struct {
	Name      string `json:"name"`
	Documents int    `json:"documents"` // the visible ones in the index
}

// Status is the answer of index_status. It must say nothing about a document.
type Status struct {
	IndexIncomplete bool   `json:"index_incomplete"`
	BuiltAt         string `json:"built_at"` // RFC 3339 in UTC
}

// Collections lists the sources by name. An error wraps index.ErrNotReady, or it
// is the error of ctx. Its text is for the operator only.
func (r *Reader) Collections(ctx context.Context) (Collections, error) {
	answer, err := r.collections(ctx)
	return answer, notReady(ctx, err)
}

func (r *Reader) collections(ctx context.Context) (Collections, error) {
	file, err := index.Open(ctx, r.path, r.fingerprint)
	if err != nil {
		return Collections{}, err
	}
	defer file.Close() // The file is only read, so there is nothing to lose.
	// The numbers in the table sources can count hidden documents.
	rows, err := file.QueryContext(ctx, "SELECT source, metadata, count(*) FROM documents GROUP BY source, metadata ORDER BY source")
	if err != nil {
		return Collections{}, fmt.Errorf("count the documents: %w", err)
	}
	defer rows.Close()
	list := []Collection{}
	for rows.Next() {
		var name, metadata string
		var count int
		if err := rows.Scan(&name, &metadata, &count); err != nil {
			return Collections{}, fmt.Errorf("count the documents: %w", err)
		}
		var meta policy.Metadata
		if err := json.Unmarshal([]byte(metadata), &meta); err != nil {
			return Collections{}, fmt.Errorf("read the metadata of a document: %w", err)
		}
		if !r.rules[name].Visible(meta) {
			continue
		}
		if len(list) == 0 || list[len(list)-1].Name != name {
			list = append(list, Collection{Name: name})
		}
		list[len(list)-1].Documents += count
	}
	if err := rows.Err(); err != nil {
		return Collections{}, fmt.Errorf("count the documents: %w", err)
	}
	return Collections{IndexIncomplete: file.Incomplete, Collections: list}, nil
}

// Status says when the index was built and whether it is complete. An error is
// as for Collections.
func (r *Reader) Status(ctx context.Context) (Status, error) {
	file, err := index.Open(ctx, r.path, r.fingerprint)
	if err != nil {
		return Status{}, notReady(ctx, err)
	}
	defer file.Close() // The file is only read, so there is nothing to lose.
	return Status{IndexIncomplete: file.Incomplete, BuiltAt: file.Built.Format(time.RFC3339)}, nil
}
