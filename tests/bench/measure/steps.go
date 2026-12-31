//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	processes = 10
	// minAnswers is the number of answers of each reader before the rebuilds stop.
	minAnswers = 20
	// maxProbes bounds the searches for the identifiers of hidden documents.
	maxProbes = 200
)

type query struct {
	Query string `json:"query"`
	Kind  string `json:"kind"`
}

// needsResult is true when a visible document holds exactly the text of the
// query. A small corpus does not hold each inflected form, and the words of one
// query can stand in different documents.
func (q query) needsResult() bool {
	return !slices.Contains([]string{"no hit", "inflected form", "several words"}, q.Kind)
}

type measurement struct {
	program  program
	config   string // the configuration file of the generated corpus
	contract string // the directory tests/contract
	queries  []query
	hidden   []hiddenDocument
	report   *report

	mu   sync.Mutex
	seen hiddenValues
}

// search returns a valid answer and the hidden documents that it shows. It
// looks for them before it checks the answer, so an invalid answer counts too.
func (m *measurement) search(ctx context.Context, s *server, query string, hidden []hiddenDocument) (answer, []string, time.Duration, error) {
	fail := func(err error) (answer, []string, time.Duration, error) {
		return answer{}, nil, 0, fmt.Errorf("search %q: %w", query, err)
	}
	reply, took, err := s.call(ctx, "search_knowledge", map[string]any{"query": query})
	if err != nil {
		return fail(err)
	}
	shown, err := leaks(query, reply, hidden)
	if err != nil {
		return fail(err)
	}
	m.record(shown)
	if reply.IsError {
		return fail(fmt.Errorf("%w: the tool reports an error", errInvalid))
	}
	a, err := parseAnswer(query, reply.StructuredContent)
	if err != nil {
		return fail(err)
	}
	a.textBytes = textBytes(reply)
	return a, shown, took, nil
}

func (m *measurement) record(leaks []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seen.Answers++
	if len(leaks) > 0 {
		m.seen.Leaks++
	}
	for _, id := range leaks {
		if !slices.Contains(m.seen.Documents, id) {
			m.seen.Documents = append(m.seen.Documents, id)
		}
	}
}

// searchGenerated searches the generated corpus. An index that lost documents
// would give good numbers, so an incomplete index fails.
func (m *measurement) searchGenerated(ctx context.Context, s *server, text string) (answer, time.Duration, error) {
	a, _, took, err := m.search(ctx, s, text, m.hidden)
	if err == nil && a.incomplete {
		err = fmt.Errorf("search %q: %w: index_incomplete is true", text, errInvalid)
	}
	return a, took, err
}

// ask also fails for a query without a result that it must have.
func (m *measurement) ask(ctx context.Context, s *server, q query) (answer, time.Duration, error) {
	a, took, err := m.searchGenerated(ctx, s, q.Query)
	if err == nil && len(a.results) == 0 && q.needsResult() {
		err = fmt.Errorf("search %q (%s): %w: no result", q.Query, q.Kind, errInvalid)
	}
	return a, took, err
}

func (m *measurement) buildIndex(ctx context.Context, file string) error {
	// An old index would make the build shorter.
	old, err := indexFiles(file)
	if err != nil {
		return err
	}
	for _, name := range old {
		if err := os.Remove(name); err != nil {
			return err
		}
	}
	run, err := m.program.index(ctx, m.config)
	if err != nil {
		return err
	}
	written, err := indexFiles(file)
	if err != nil {
		return err
	}
	values := indexValues{indexRun: run}
	for _, name := range written {
		info, err := os.Stat(name)
		if err != nil {
			return err
		}
		values.SizeBytes += info.Size()
	}
	if values.SizeBytes == 0 {
		return errors.New("index wrote no index file")
	}
	m.report.Index = &values
	return nil
}

func (m *measurement) checkDocuments(ctx context.Context) error {
	run, err := m.program.check(ctx, m.config)
	if err != nil {
		return err
	}
	m.report.Check = &run
	return nil
}

// indexFiles returns the index file and the files that SQLite keeps beside it.
func indexFiles(file string) ([]string, error) {
	var names []string
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		info, err := os.Lstat(file + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular file", file+suffix)
		}
		names = append(names, file+suffix)
	}
	return names, nil
}

func (m *measurement) oneProcess(ctx context.Context) error {
	s, err := m.program.start(ctx, m.config)
	if err != nil {
		return err
	}
	defer s.stop()
	rss := func() (int64, error) { return processMemory(s.cmd.Process.Pid, "status", "VmRSS") }

	var values searchValues
	if values.IdleBytes, err = settle(ctx, m.program.timeouts.settle, rss); err != nil {
		return err
	}
	for _, query := range m.queries {
		_, took, err := m.ask(ctx, s, query)
		if err != nil {
			return err
		}
		values.Milliseconds = append(values.Milliseconds, float64(took)/float64(time.Millisecond))
	}
	if values.AfterBytes, err = rss(); err != nil {
		return err
	}
	m.report.Searches = &values
	return nil
}

// each runs work for every number below n at the same time. The first error
// ends the others.
func each(ctx context.Context, n int, work func(context.Context, int) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var group sync.WaitGroup
	for i := range n {
		group.Go(func() {
			if err := work(ctx, i); err != nil {
				cancel(err)
			}
		})
	}
	group.Wait()
	return context.Cause(ctx)
}

func (m *measurement) startAll(ctx context.Context) ([]*server, error) {
	servers := make([]*server, processes)
	// A server must outlive the start, so it gets the ctx of the caller.
	err := each(ctx, processes, func(_ context.Context, i int) (err error) {
		servers[i], err = m.program.start(ctx, m.config)
		return err
	})
	if err != nil {
		stopAll(servers)
		return nil, err
	}
	return servers, nil
}

func stopAll(servers []*server) {
	var group sync.WaitGroup
	for _, s := range servers {
		if s != nil {
			group.Go(s.stop)
		}
	}
	group.Wait()
}

func (m *measurement) manyProcesses(ctx context.Context) error {
	servers, err := m.startAll(ctx)
	if err != nil {
		return err
	}
	defer stopAll(servers)
	err = each(ctx, len(servers), func(ctx context.Context, i int) error {
		for _, query := range m.queries {
			if _, _, err := m.ask(ctx, servers[i], query); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	var values processValues
	for _, s := range servers {
		pss, err := processMemory(s.cmd.Process.Pid, "smaps_rollup", "Pss")
		if err != nil {
			return err
		}
		values.PSSBytes = append(values.PSSBytes, pss)
	}
	m.report.Processes = &values
	return nil
}

func (m *measurement) rebuild(ctx context.Context, log func(error)) error {
	ctx, cancel := context.WithTimeout(ctx, m.program.timeouts.rebuild)
	defer cancel()
	servers, err := m.startAll(ctx)
	if err != nil {
		return err
	}
	defer stopAll(servers)
	var before []string
	for _, query := range m.queries {
		a, _, err := m.ask(ctx, servers[0], query)
		if err != nil {
			return err
		}
		before = append(before, a.canonical)
	}

	var (
		finished    atomic.Bool
		broken      atomic.Bool
		answers     [processes]atomic.Int64
		errorCount  atomic.Int64
		differences atomic.Int64
		logOnce     sync.Once
		readers     sync.WaitGroup
	)
	for reader, s := range servers {
		readers.Go(func() {
			for i := reader * len(m.queries) / processes; ; i++ {
				// Read before the search: the last search runs after the last rebuild.
				last := finished.Load()
				at := i % len(m.queries)
				a, _, err := m.ask(ctx, s, m.queries[at])
				switch {
				case err != nil:
					errorCount.Add(1)
					logOnce.Do(func() { log(fmt.Errorf("a reader during the rebuild: %w", err)) })
					if !errors.Is(err, errInvalid) {
						broken.Store(true)
						return
					}
				case a.canonical != before[at]:
					differences.Add(1)
				}
				answers[reader].Add(1)
				if last {
					return
				}
			}
		})
	}
	enough := func() bool {
		for i := range answers {
			if answers[i].Load() < minAnswers {
				return broken.Load()
			}
		}
		return true
	}
	var values rebuildValues
	for err == nil && (len(values.Runs) < 2 || !enough()) {
		var run indexRun
		if run, err = m.program.index(ctx, m.config); err == nil {
			values.Runs = append(values.Runs, run)
		}
	}
	finished.Store(true)
	readers.Wait()
	if err := errors.Join(err, ctx.Err()); err != nil {
		return err
	}
	for i := range answers {
		values.Searches += int(answers[i].Load())
	}
	values.Errors, values.Differences = int(errorCount.Load()), int(differences.Load())
	m.report.Rebuild = &values
	return nil
}

// probeHidden searches for the identifiers of the hidden documents.
func (m *measurement) probeHidden(ctx context.Context) error {
	s, err := m.program.start(ctx, m.config)
	if err != nil {
		return err
	}
	defer s.stop()
	var names []string
	for _, d := range m.hidden {
		names = append(append(names, d.DocID), d.Aliases...)
	}
	for _, name := range names[:min(len(names), maxProbes)] {
		if _, _, err := m.searchGenerated(ctx, s, name); err != nil {
			return err
		}
	}
	return nil
}

// checkCommitted refuses a changed handbook: the program reads it from the
// commit, but the questions and golden files belong to the text on the disk.
func checkCommitted(ctx context.Context, contract string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "status", "--porcelain", "--", "corpus/handbook")
	cmd.Dir = contract
	// Inside a hook, GIT_DIR and others name another repository.
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(variable string) bool { return strings.HasPrefix(variable, "GIT_") }),
		"GIT_OPTIONAL_LOCKS=0")
	cmd.WaitDelay = time.Second
	changed, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git status of the corpus: %w\n%s", err, changed)
	}
	if len(changed) > 0 {
		return fmt.Errorf("commit the change of the corpus first, because the program reads it from the commit:\n%s", changed)
	}
	return nil
}

func (m *measurement) searchContract(ctx context.Context) error {
	if err := checkCommitted(ctx, m.contract); err != nil {
		return err
	}
	var questions []struct {
		ID       string   `json:"id"`
		Question string   `json:"question"`
		DocIDs   []string `json:"doc_ids"`
	}
	var identifiers []struct {
		Identifier string  `json:"identifier"`
		DocID      *string `json:"doc_id"`
	}
	var visibility []struct {
		DocID   string `json:"doc_id"`
		Path    string `json:"path"`
		Visible bool   `json:"visible"`
	}
	var baseline struct {
		Recall    float64 `json:"recall_at_5"`
		MRR       float64 `json:"mrr"`
		Questions []struct {
			ID   string `json:"id"`
			Rank *int   `json:"rank"`
		} `json:"questions"`
	}
	err := errors.Join(
		readJSON(filepath.Join(m.contract, "questions.json"), &questions),
		readJSON(filepath.Join(m.contract, "golden", "identifiers.json"), &identifiers),
		readJSON(filepath.Join(m.contract, "golden", "visibility.json"), &visibility),
		readJSON(filepath.Join(m.contract, "baseline", "baseline.json"), &baseline))
	if err != nil {
		return err
	}
	if len(questions) == 0 || len(identifiers) == 0 || len(questions) != len(baseline.Questions) {
		return errors.New("the reference data has no questions or identifiers, or the baseline has other questions")
	}
	var hidden []hiddenDocument
	paths := map[string]string{}
	for _, d := range visibility {
		paths[d.DocID] = d.Path
		if !d.Visible {
			hidden = append(hidden, hiddenDocument{DocID: d.DocID, Path: d.Path})
		}
	}
	for _, id := range identifiers {
		if id.DocID == nil {
			// Only hidden documents hold it, so the identifier stands for them.
			hidden = append(hidden, hiddenDocument{DocID: id.Identifier})
		}
	}

	dir, err := os.MkdirTemp("", "lorecite-measure-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	config, err := writeContractConfig(dir, m.contract)
	if err != nil {
		return err
	}
	if _, err := m.program.index(ctx, config); err != nil {
		return err
	}
	s, err := m.program.start(ctx, config)
	if err != nil {
		return err
	}
	defer s.stop()

	values := contractValues{BaselineRecall: baseline.Recall, BaselineMRR: baseline.MRR, WrongIdentifiers: []wrongIdentifier{}}
	var answers []answer
	for i, q := range questions {
		if q.ID != baseline.Questions[i].ID || len(q.DocIDs) == 0 {
			return fmt.Errorf("question %s has no baseline or no expected document", q.ID)
		}
		a, _, _, err := m.search(ctx, s, q.Question, hidden)
		if err != nil {
			return err
		}
		rank, recall := score(a.documents(), q.DocIDs)
		values.Recall += recall / float64(len(questions))
		if rank != nil {
			values.MRR += 1 / float64(*rank) / float64(len(questions))
		}
		values.Questions = append(values.Questions, questionRank{q.ID, rank, baseline.Questions[i].Rank})
		answers = append(answers, a)
	}
	values.Recall, values.MRR = round(values.Recall), round(values.MRR)

	for _, id := range identifiers {
		a, leaks, _, err := m.search(ctx, s, id.Identifier, hidden)
		if err != nil {
			return err
		}
		wrong := wrongIdentifier{Identifier: id.Identifier, Want: id.DocID}
		if len(a.results) > 0 {
			wrong.Got = &a.results[0].DocID
		}
		if id.DocID == nil && len(leaks) > 0 {
			wrong.Got = &leaks[0]
			values.WrongIdentifiers = append(values.WrongIdentifiers, wrong)
		}
		if id.DocID != nil && (wrong.Got == nil || *wrong.Got != *id.DocID) {
			values.WrongIdentifiers = append(values.WrongIdentifiers, wrong)
		}
	}
	m.report.Contract = &values

	saved := contextValues{Group: "reference corpus"}
	for i, q := range questions {
		a := answers[i]
		// The first hit of an expected document. Without one, the agent reads the file.
		at := slices.IndexFunc(a.results, func(r result) bool { return slices.Contains(q.DocIDs, r.DocID) })
		id := q.DocIDs[0]
		if at >= 0 {
			id = a.results[at].DocID
		}
		info, err := os.Stat(filepath.Join(m.contract, "corpus", filepath.FromSlash(paths[id])))
		if err != nil {
			return err
		}
		section := info.Size()
		if at >= 0 {
			if section, err = m.readSection(ctx, s, a.results[at].Citation); err != nil {
				return err
			}
		}
		saved.add(info.Size(), a.textBytes, section)
	}
	m.report.Context = append(m.report.Context, saved)
	return nil
}

// score returns the rank of the first expected document and the share of the
// expected documents in the first five, in the same way as the baseline.
func score(documents, expected []string) (*int, float64) {
	var rank *int
	found := 0
	for i, id := range documents {
		if !slices.Contains(expected, id) {
			continue
		}
		if rank == nil {
			rank = new(i + 1)
		}
		if i < 5 {
			found++
		}
	}
	return rank, float64(found) / float64(len(expected))
}

func writeContractConfig(dir, contract string) (string, error) {
	// A relative path across a symbolic link would point to another place.
	from, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	to, err := filepath.EvalSymlinks(filepath.Join(contract, "corpus"))
	if err != nil {
		return "", err
	}
	corpus, err := filepath.Rel(from, to)
	if err != nil {
		return "", err
	}
	quote := func(name string) string {
		return "'" + strings.ReplaceAll(filepath.Join(corpus, name), "'", "''") + "'"
	}
	file := filepath.Join(from, "lorecite.yaml")
	return file, os.WriteFile(file, fmt.Appendf(nil, `index: index.db
sources:
  - name: handbook
    path: %s
    git: true
  - name: vault
    path: %s
    syntax: obsidian
policy:
  audience: {allow: []}
  status: {allow: [active], required: false}
  sensitivity: {allow: [public], required: false}
  source_class: {allow: [curated], required: false}
`, quote("handbook"), quote("vault")), 0o600)
}
