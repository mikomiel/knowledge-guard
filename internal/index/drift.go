package index

import (
	"context"
	"os"
	"time"

	"github.com/mikomiel/knowledge-guard/internal/policy"
)

// Limit is the change of the number of documents that a build accepts.
type Limit struct {
	// A change is blocked when it is larger than both.
	Percent, Minimum int
	// Accept takes every change once.
	Accept bool
}

func (l Limit) exceeded(before, now int) bool {
	if l.Accept || before == 0 {
		return false
	}
	change := max(now-before, before-now)
	return now == 0 || change > l.Minimum && change*100 > l.Percent*before
}

// Change is a source whose change was over the limit. The index holds only those
// of its documents that are visible now and whose path was in the old index.
type Change struct {
	Source string
	// Before is the last accepted number, Now the one of this build.
	Before, Now, Indexed int
}

// Sources returns the numbers of all sources by name. Before and Now differ only for
// a source that the build blocked. They can count hidden documents, so they are for
// the operator only.
func (r *Reader) Sources(ctx context.Context) ([]Change, error) {
	rows, err := r.QueryContext(ctx, `SELECT s.name, s.accepted, s.found, count(d.id)
		FROM sources s LEFT JOIN documents d ON d.source = s.name GROUP BY s.name ORDER BY s.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sources []Change
	for rows.Next() {
		var c Change
		if err := rows.Scan(&c.Source, &c.Before, &c.Now, &c.Indexed); err != nil {
			return nil, err
		}
		sources = append(sources, c)
	}
	return sources, rows.Err()
}

type oldSource struct {
	accepted int
	paths    map[string]bool // of its documents in the old index
}

// readOld returns nothing for an index that is missing, damaged or without these
// tables, because a build must be able to replace it. Then there is no limit. It
// does not look at the layout: a new program must not accept a change unasked.
func readOld(ctx context.Context, path string) map[string]oldSource {
	r, err := openFile(ctx, path)
	if err != nil {
		return nil
	}
	defer r.Close() // It was only read.
	rows, err := r.QueryContext(ctx, `SELECT s.name, s.accepted, coalesce(d.path, '')
		FROM sources s LEFT JOIN documents d ON d.source = s.name`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	old := map[string]oldSource{}
	for rows.Next() {
		var name, path string
		var accepted int
		if rows.Scan(&name, &accepted, &path) != nil {
			return nil
		}
		if _, seen := old[name]; !seen {
			old[name] = oldSource{accepted, map[string]bool{}}
		}
		old[name].paths[path] = true
	}
	if rows.Err() != nil {
		return nil
	}
	return old
}

// writeGuarded writes the file again when the change of a source is over the
// limit, now without the new documents of this source. The number is known only at
// the end of a source, and the bytes of a deleted row can stay in the file. Each
// pass adds only the first source, because its new documents can have taken the ids
// of a later one.
func writeGuarded(ctx context.Context, file, fingerprint string, start time.Time, rules policy.Rules, sources []Source, old map[string]oldSource) (Report, error) {
	withhold := map[string]bool{}
	for {
		report, err := write(ctx, file, fingerprint, start, rules, sources, old, withhold)
		if err != nil {
			return Report{}, err
		}
		again := false
		for _, change := range report.Blocked {
			if !withhold[change.Source] {
				withhold[change.Source], again = true, true
				break
			}
		}
		if !again {
			return report, nil
		}
		if err := os.Truncate(file, 0); err != nil {
			return Report{}, err
		}
	}
}
