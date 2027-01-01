//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mikomiel/lorecite/internal/stall"
)

// The test binary is also the program under test: with FAKE_MODE it behaves
// like LoreCite. FAKE_CONTRACT is the directory of the reference data.
func TestMain(m *testing.M) {
	stall.Limit()
	if mode, isFake := os.LookupEnv("FAKE_MODE"); isFake {
		if err := fake(mode, os.Args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, "fake:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fake(mode string, args []string) error {
	if len(args) == 1 && args[0] == "--version" {
		fmt.Println("lorecite fake")
		return nil
	}
	if len(args) != 3 || args[0] != "--config" {
		return fmt.Errorf("arguments %q", args)
	}
	index := filepath.Join(filepath.Dir(args[1]), "index.db")
	switch args[2] {
	case "index":
		if mode == "index hangs" {
			return hang()
		}
		if mode == "" {
			if err := useMemory(index); err != nil {
				return err
			}
		}
		time.Sleep(20 * time.Millisecond)
		// The size of the file is the number of the builds.
		old, err := os.ReadFile(index)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err := os.WriteFile(index+".new", append(old, 'x'), 0o600); err != nil {
			return err
		}
		return os.Rename(index+".new", index)
	case "check":
		switch mode {
		case "":
			return useMemory(index)
		case "check finds problems":
			os.Exit(1)
		case "check gives no verdict":
			os.Exit(3)
		}
		return nil
	case "mcp":
		if mode == "mcp hangs" {
			return hang()
		}
		server := mcp.NewServer(&mcp.Implementation{Name: "fake", Version: "1"}, nil)
		searches := 0
		atStart, err := os.ReadFile(index)
		if err != nil {
			return err
		}
		mcp.AddTool(server, &mcp.Tool{Name: "search_knowledge"}, func(_ context.Context, _ *mcp.CallToolRequest, in struct {
			Query string `json:"query"`
		}) (*mcp.CallToolResult, any, error) {
			searches++
			if mode == "search hangs" {
				return nil, nil, hang()
			}
			if mode == "exits early" && searches > 3 {
				os.Exit(3)
			}
			if mode == "" && searches == 1 {
				if err := useMemory(index); err != nil {
					return nil, nil, err
				}
			}
			builds, err := os.ReadFile(index)
			if err != nil {
				return nil, nil, err
			}
			if mode == "dies in a rebuild" && len(builds) > len(atStart) {
				os.Exit(4)
			}
			answer, err := fakeAnswer(mode, len(builds) > 1, in.Query)
			if mode == "leaks in the text" && in.Query == "word7" {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "see BX-0007"}}}, answer, err
			}
			return nil, answer, err
		})
		mcp.AddTool(server, &mcp.Tool{Name: "get_document"}, func(_ context.Context, _ *mcp.CallToolRequest, in struct {
			Document string `json:"document"`
			Offset   int    `json:"offset,omitempty"`
		}) (*mcp.CallToolResult, any, error) {
			if mode == "no sections" {
				return nil, nil, errors.New("section not found")
			}
			answer := map[string]any{"text": "ten bytes.", "truncated": in.Offset == 0}
			if in.Offset == 0 {
				answer["next_offset"] = 10
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ten bytes."}}}, answer, nil
		})
		return server.Run(context.Background(), &mcp.StdioTransport{})
	}
	return fmt.Errorf("arguments %q", args)
}

// hang also starts a child, which must end together with its parent.
func hang() error {
	if err := exec.Command("sleep", "600").Start(); err != nil {
		return err
	}
	time.Sleep(10 * time.Minute)
	return nil
}

// sharedBytes is the size of a file that all fakes of one test map together. A
// process counts all of it in its RSS, but only its share in its PSS.
const sharedBytes = 64 << 20

func useMemory(index string) error {
	file, err := os.Open(filepath.Join(filepath.Dir(index), "shared"))
	if os.IsNotExist(err) {
		return nil // the index of the reference data
	}
	if err != nil {
		return err
	}
	defer file.Close()
	// The mapping stays until the process ends.
	data, err := syscall.Mmap(int(file.Fd()), 0, sharedBytes, syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		return err
	}
	for i := 0; i < len(data); i += 4096 {
		if data[i] != 0 {
			return fmt.Errorf("%s is not empty", file.Name())
		}
	}
	return nil
}

func fakeAnswer(mode string, rebuilt bool, query string) (map[string]any, error) {
	text := "A visible text"
	if mode == "changes" && rebuilt {
		text = "Another text"
	}
	ids := []string{"note.visible"}
	if mode == "leaks" && query == "note.hidden" {
		ids = append(ids, "note.hidden")
	}
	if mode == "leaks in an invalid answer" && rebuilt {
		ids, text = []string{"note.hidden"}, strings.Repeat("x", 401)
	}
	if mode == "finds nothing" || mode == "finds one word" && query != "word7" {
		ids = nil
	}
	expected, err := fakeExpectation(mode, query)
	if err != nil {
		return nil, err
	}
	if expected != nil {
		ids = expected
	}
	if mode == "wrong reference answers" && query == "ADR-0015" {
		text = "ADR-0015 is about paper tickets"
	}
	results := []any{}
	for _, id := range ids {
		results = append(results, fakeResult(id, text))
	}
	// The reference corpus has documents that nobody can read.
	incomplete := expected != nil || mode == "incomplete" && rebuilt || mode == "incomplete probe" && query == "note.hidden"
	return map[string]any{"query": query, "index_incomplete": incomplete, "results": results}, nil
}

func fakeResult(id, text string) map[string]any {
	return map[string]any{
		"doc_id": id, "citation": "bench:a/b.md#part", "hierarchy": []string{"Title", "Part"}, "display_text": text,
		"exact_id_match": false, "confidence": "low", "security_flags": []string{},
	}
}

// fakeExpectation returns the right answer of the reference data, or nil when
// the query is not in it. In the mode "wrong reference answers", each second
// question has no result, one question shows a hidden document, and one
// identifier has a wrong first hit.
func fakeExpectation(mode, query string) ([]string, error) {
	var questions []struct {
		Question string   `json:"question"`
		DocIDs   []string `json:"doc_ids"`
	}
	var identifiers []struct {
		Identifier string  `json:"identifier"`
		DocID      *string `json:"doc_id"`
	}
	contract := os.Getenv("FAKE_CONTRACT")
	if err := readJSON(filepath.Join(contract, "questions.json"), &questions); err != nil {
		return nil, err
	}
	if err := readJSON(filepath.Join(contract, "golden", "identifiers.json"), &identifiers); err != nil {
		return nil, err
	}
	wrong := mode == "wrong reference answers"
	for i, q := range questions {
		if q.Question == query {
			if wrong && i%2 == 0 {
				return []string{}, nil
			}
			if wrong && i == 1 {
				return append(slices.Clone(q.DocIDs), "board.fare-review"), nil
			}
			return q.DocIDs, nil
		}
	}
	for _, id := range identifiers {
		if id.Identifier == query && id.DocID != nil {
			if wrong && query == "ADR-0007" {
				return []string{"note.visible", *id.DocID}, nil
			}
			return []string{*id.DocID}, nil
		}
	}
	return nil, nil
}

// setup returns options for the fake and a small corpus.
func setup(t *testing.T, mode string) options {
	t.Helper()
	contract, err := filepath.Abs(filepath.Join("..", "..", "contract"))
	if err != nil {
		t.Fatal(err)
	}
	corpus := t.TempDir()
	var queries []map[string]string
	for i := range 100 {
		queries = append(queries, map[string]string{"query": fmt.Sprintf("word%d", i), "kind": "word"})
	}
	data, err := json.Marshal(map[string]any{"queries": queries, "must_not_be_found": []hiddenDocument{
		{DocID: "note.hidden", Path: "bench/x/hidden.md", Aliases: []string{"BX-0007"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(corpus, "docs", "a"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"docs/a/b.md":  strings.Repeat("x", 1000),
		"queries.json": string(data), "one.md": "# One\n", "lorecite.yaml": "index: index.db\n",
		// An old index must not count.
		"index.db": "xxxxx",
	} {
		if err := os.WriteFile(filepath.Join(corpus, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The file has no blocks, so it takes no space on the disk.
	shared := filepath.Join(corpus, "shared")
	if err := errors.Join(os.WriteFile(shared, nil, 0o600), os.Truncate(shared, sharedBytes)); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := "FAKE_TEST=" + corpus
	t.Cleanup(func() { noProcessWith(t, marker) })
	return options{
		binary: binary, corpus: corpus, contract: contract, json: filepath.Join(t.TempDir(), "result.json"),
		env: []string{"PATH=" + os.Getenv("PATH"), "FAKE_MODE=" + mode, "FAKE_CONTRACT=" + contract, marker},
		timeouts: timeouts{index: 20 * time.Second, start: 20 * time.Second, settle: 20 * time.Second,
			call: 20 * time.Second, stop: 5 * time.Second, rebuild: time.Minute},
	}
}

// noProcessWith fails when a process with this environment is alive.
func noProcessWith(t *testing.T, marker string) {
	files, err := filepath.Glob("/proc/[0-9]*/environ")
	if err != nil || len(files) == 0 {
		t.Fatalf("no process list: %v", err)
	}
	for _, file := range files {
		// Processes of other users and processes that end now cannot be read.
		data, _ := os.ReadFile(file)
		if strings.Contains(string(data), marker) {
			t.Errorf("%s is still alive", filepath.Dir(file))
		}
	}
}
