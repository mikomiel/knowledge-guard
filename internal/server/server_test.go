package server_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mikomiel/lorecite/internal/index"
	"github.com/mikomiel/lorecite/internal/policy"
	"github.com/mikomiel/lorecite/internal/read"
	"github.com/mikomiel/lorecite/internal/search"
	"github.com/mikomiel/lorecite/internal/server"
)

type (
	finder = func(context.Context, string) (search.Answer, error)
	getter = func(context.Context, read.Request) (read.Answer, error)
	lister = func(context.Context) (read.Collections, error)
	stater = func(context.Context) (read.Status, error)
)

// connect returns a client and the log of the server. Read the log only after a reply.
func connect(t *testing.T, find finder, get getter) (*mcp.ClientSession, *strings.Builder) {
	t.Helper()
	return connectAll(t, find, get, nil, nil)
}

func connectAll(t *testing.T, find finder, get getter, list lister, status stater) (*mcp.ClientSession, *strings.Builder) {
	t.Helper()
	var log strings.Builder
	serverSide, clientSide := mcp.NewInMemoryTransports()
	serverSession, err := server.New(find, get, list, status, slog.New(slog.NewTextHandler(&log, nil))).Connect(t.Context(), serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = client.Close()
		_ = serverSession.Wait()
	})
	return client, &log
}

func call(t *testing.T, client *mcp.ClientSession, tool string, arguments any) (*mcp.CallToolResult, string) {
	t.Helper()
	result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: arguments})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Content) != 1 {
		t.Fatalf("%d content blocks, want 1", len(result.Content))
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content is %T, want text", result.Content[0])
	}
	return result, text.Text
}

func TestToolList(t *testing.T) {
	t.Parallel()
	client, _ := connect(t, nil, nil)
	list, err := client.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	limits := map[string]int{"search_knowledge": 700, "get_document": 1000, "list_collections": 400, "index_status": 350} // bytes
	if len(list.Tools) != len(limits) {
		t.Fatalf("%d tools, want %d", len(list.Tools), len(limits))
	}
	for _, tool := range list.Tools {
		if a := tool.Annotations; a == nil || !a.ReadOnlyHint || !a.IdempotentHint || a.OpenWorldHint == nil || *a.OpenWorldHint {
			t.Errorf("%s: annotations = %+v", tool.Name, tool.Annotations)
		}
		if tool.OutputSchema != nil {
			t.Errorf("%s has an output schema", tool.Name)
		}
		text, err := json.Marshal(tool)
		if err != nil {
			t.Fatal(err)
		}
		if len(text) > limits[tool.Name] {
			t.Errorf("%s has %d bytes, want at most %d", tool.Name, len(text), limits[tool.Name])
		}
	}
	if c := client.InitializeResult().Capabilities; c.Logging != nil || c.Tools == nil || c.Tools.ListChanged {
		t.Errorf("capabilities = %+v, want only tools", c)
	}
}

func TestAnswer(t *testing.T) {
	t.Parallel()
	want := search.Answer{Query: `<rozkład> & "x"`, Results: []search.Result{{
		DocID: "timetable", Citation: "vault:a.md#b", Hierarchy: []string{"A", "B"}, DisplayText: "a < b",
		Confidence: "low", SecurityFlags: []string{},
	}}}
	client, log := connect(t, func(_ context.Context, query string) (search.Answer, error) {
		answer := want
		answer.Query = query
		return answer, nil
	}, nil)
	result, text := call(t, client, "search_knowledge", map[string]any{"query": want.Query})
	structured, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"structured content": structured, "text": []byte(text)} {
		var got search.Answer
		if err := json.Unmarshal(data, &got, json.RejectUnknownMembers(true)); err != nil {
			t.Fatal(err)
		}
		if result.IsError || !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %s, want %+v", name, data, want)
		}
	}
	if log.Len() > 0 {
		t.Errorf("log = %q, want none", log)
	}
}

func TestDocument(t *testing.T) {
	t.Parallel()
	var got read.Request
	client, log := connect(t, nil, func(_ context.Context, request read.Request) (read.Answer, error) {
		got = request
		return read.Answer{DocID: request.Document, Mode: "full", SecurityFlags: []string{}, Text: new("a < b"), Truncated: true, NextOffset: 7}, nil
	})
	const want = `{"doc_id":"a","citation":"","title":"","mode":"full","index_incomplete":false,"security_flags":[],"text":"a < b","truncated":true,"next_offset":7}`
	result, text := call(t, client, "get_document", map[string]any{"document": "a", "mode": "full", "section": "s", "offset": 3})
	if result.IsError || text != want || result.StructuredContent == nil {
		t.Errorf("answer %s, want %s", text, want)
	}
	if want := (read.Request{Document: "a", Mode: "full", Section: "s", Offset: 3}); got != want {
		t.Errorf("request %+v, want %+v", got, want)
	}
	call(t, client, "get_document", map[string]any{"document": "a"})
	if want := (read.Request{Document: "a"}); got != want {
		t.Errorf("request %+v, want %+v", got, want)
	}
	if log.Len() > 0 {
		t.Errorf("log = %q, want none", log)
	}
}

func TestToolsWithoutArguments(t *testing.T) {
	t.Parallel()
	const detail = "/data/index.db"
	var failure error
	client, log := connectAll(t, nil, nil, func(context.Context) (read.Collections, error) {
		return read.Collections{Collections: []read.Collection{{Name: "vault", Documents: 5}}}, failure
	}, func(context.Context) (read.Status, error) {
		return read.Status{IndexIncomplete: true, BuiltAt: "2026-01-02T03:04:05Z"}, failure
	})
	for tool, want := range map[string]struct{ answer, failed string }{
		"list_collections": {`{"index_incomplete":false,"collections":[{"name":"vault","documents":5}]}`, "The list failed. The error output of the server has the details"},
		"index_status":     {`{"index_incomplete":true,"built_at":"2026-01-02T03:04:05Z"}`, "The status failed. The error output of the server has the details"},
	} {
		failure = nil
		if result, text := call(t, client, tool, nil); result.IsError || text != want.answer || result.StructuredContent == nil {
			t.Errorf("%s: %s, want %s", tool, text, want.answer)
		}
		for _, arguments := range []any{map[string]any{"ferry": 1}, []string{"ferry"}} {
			if result, text := call(t, client, tool, arguments); !result.IsError || text != "The arguments are not valid. This tool takes none" {
				t.Errorf("%s with %v: %q, error %t", tool, arguments, text, result.IsError)
			}
		}
		failure = errors.New(detail)
		if result, text := call(t, client, tool, nil); !result.IsError || text != want.failed {
			t.Errorf("%s: %q, want the error %q", tool, text, want.failed)
		}
		failure = fmt.Errorf("%w: %s", index.ErrNotReady, detail)
		if result, text := call(t, client, tool, nil); !result.IsError || !strings.HasPrefix(text, "The index is not ready") || strings.Contains(text, detail) {
			t.Errorf("%s: %q, want the error for a missing index", tool, text)
		}
	}
	if strings.Count(log.String(), detail) != 4 {
		t.Errorf("log = %q, want the details of 4 errors", log)
	}
}

func TestDocumentErrors(t *testing.T) {
	t.Parallel()
	const detail = "/data/index.db"
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"missing or hidden", policy.ErrNotFound, "document not found"},
		{"link", fmt.Errorf("%w: %s", read.ErrLink, detail), "The link fits more than one document"},
		{"section", fmt.Errorf("%w: %s", read.ErrSection, detail), "Section not found"},
		{"mode", fmt.Errorf("%w: %s", read.ErrMode, detail), "The mode is not known. Send outline, summary, section or full"},
		{"request", fmt.Errorf("%w: %s", read.ErrRequest, detail), "The request is not valid"},
		{"index", fmt.Errorf("%w: %s", index.ErrNotReady, detail), "The index is not ready"},
		{"other", errors.New(detail + ` "ferry.md" "pier"`), "The read failed"},
		{"panic", nil, "The read failed"},
	} {
		client, log := connect(t, nil, func(context.Context, read.Request) (read.Answer, error) {
			if tc.err == nil {
				panic(detail + "ferry.md")
			}
			return read.Answer{}, tc.err
		})
		for _, arguments := range []map[string]any{{"document": "ferry.md"}, {"document": "ferry.md", "section": "pier"}, {"document": "ferry", "section": "ferry.md"}} {
			result, text := call(t, client, "get_document", arguments)
			if !result.IsError || result.StructuredContent != nil || !strings.HasPrefix(text, tc.want) || strings.Contains(text, detail) {
				t.Errorf("%s: %+v with %q, want the error %q", tc.name, result, text, tc.want)
			}
		}
		if log.Len() == 0 || strings.Contains(log.String(), "ferry") || strings.Contains(log.String(), "].md") {
			t.Errorf("%s: log = %q, want the details without the document", tc.name, log)
		}
	}
}

func TestSlowCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, _ := connect(t, func(ctx context.Context, _ string) (search.Answer, error) {
			<-ctx.Done()
			return search.Answer{}, ctx.Err()
		}, nil)
		start := time.Now()
		result, text := call(t, client, "search_knowledge", map[string]any{"query": "ferry"})
		if took := time.Since(start); !result.IsError || !strings.HasPrefix(text, "The call took too long") || took != time.Minute {
			t.Errorf("%q after %v, want an error after a minute", text, took)
		}
	})
}

func TestErrors(t *testing.T) {
	t.Parallel()
	const query, detail = `secret "ferry"`, "/data/index.db"
	broken := func(err error) finder {
		return func(context.Context, string) (search.Answer, error) { return search.Answer{}, err }
	}
	for _, tc := range []struct {
		name string
		find finder
		want string
	}{
		{"index", broken(fmt.Errorf("%w: %s", index.ErrNotReady, detail)), "The index is not ready. Run lorecite index with the same --config as this server."},
		{"query", broken(fmt.Errorf("%w: %s: %q and %s", search.ErrQuery, detail, query, query)), "The query is not valid"},
		{"other", broken(errors.New(detail)), "The search failed"},
		{"panic", func(context.Context, string) (search.Answer, error) { panic(detail + query) }, "The search failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, log := connect(t, tc.find, nil)
			for range 2 { // The server must live on after an error.
				result, text := call(t, client, "search_knowledge", map[string]any{"query": query})
				if !result.IsError || result.StructuredContent != nil || !strings.HasPrefix(text, tc.want) {
					t.Errorf("result = %+v with %q, want the error %q", result, text, tc.want)
				}
				if strings.Contains(text, detail) || strings.Contains(text, "ferry") {
					t.Errorf("the client sees details: %q", text)
				}
			}
			if !strings.Contains(log.String(), detail) || strings.Contains(log.String(), "ferry") {
				t.Errorf("log = %q, want the details without the question", log)
			}
		})
	}
}

func TestWrongArguments(t *testing.T) {
	t.Parallel()
	client, _ := connect(t, func(context.Context, string) (search.Answer, error) {
		t.Error("the search ran")
		return search.Answer{}, nil
	}, func(context.Context, read.Request) (read.Answer, error) {
		t.Error("the read ran")
		return read.Answer{}, nil
	})
	for _, arguments := range []any{
		nil, map[string]any{}, map[string]any{"query": " \n"}, map[string]any{"query": 7}, map[string]any{"query": nil},
		map[string]any{"query": "a", "ferry": 1}, []string{"ferry"},
	} {
		result, text := call(t, client, "search_knowledge", arguments)
		if !result.IsError || !strings.HasPrefix(text, "The arguments are not valid") || strings.Contains(text, "ferry") {
			t.Errorf("arguments %v: %q, error %t", arguments, text, result.IsError)
		}
	}
	for _, arguments := range []any{
		nil, map[string]any{}, map[string]any{"document": " "}, map[string]any{"document": 7}, map[string]any{"document": "ferry", "query": "a"},
		map[string]any{"document": "ferry", "offset": 1.5}, map[string]any{"document": "ferry", "offset": "1"}, map[string]any{"document": "ferry", "mode": 1},
	} {
		result, text := call(t, client, "get_document", arguments)
		if !result.IsError || !strings.HasPrefix(text, "The arguments are not valid") || strings.Contains(text, "ferry") {
			t.Errorf("arguments %v: %q, error %t", arguments, text, result.IsError)
		}
	}
}
