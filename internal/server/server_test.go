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

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mikomiel/knowledge-guard/internal/search"
	"github.com/mikomiel/knowledge-guard/internal/server"
)

type finder = func(context.Context, string) (search.Answer, error)

// connect returns a client and the log of the server. Read the log only after a reply.
func connect(t *testing.T, find finder) (*mcp.ClientSession, *strings.Builder) {
	t.Helper()
	var log strings.Builder
	serverSide, clientSide := mcp.NewInMemoryTransports()
	serverSession, err := server.New(find, slog.New(slog.NewTextHandler(&log, nil))).Connect(t.Context(), serverSide, nil)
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

func call(t *testing.T, client *mcp.ClientSession, arguments any) (*mcp.CallToolResult, string) {
	t.Helper()
	result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "search_knowledge", Arguments: arguments})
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
	client, _ := connect(t, nil)
	list, err := client.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Tools) != 1 || list.Tools[0].Name != "search_knowledge" {
		t.Fatalf("tools = %+v, want only search_knowledge", list.Tools)
	}
	tool := list.Tools[0]
	if a := tool.Annotations; a == nil || !a.ReadOnlyHint || !a.IdempotentHint || a.OpenWorldHint == nil || *a.OpenWorldHint {
		t.Errorf("annotations = %+v", tool.Annotations)
	}
	if tool.OutputSchema != nil {
		t.Error("the tool has an output schema")
	}
	text, err := json.Marshal(tool)
	if err != nil {
		t.Fatal(err)
	}
	if len(text) > 700 {
		t.Errorf("the tool has %d bytes, want at most 700", len(text))
	}
	if c := client.InitializeResult().Capabilities; c.Logging != nil || c.Tools == nil || c.Tools.ListChanged {
		t.Errorf("capabilities = %+v, want only tools", c)
	}
}

func TestAnswer(t *testing.T) {
	t.Parallel()
	want := search.Answer{Query: `<rozkład> & "x"`, Results: []search.Result{{
		DocID: "timetable", Source: "vault:a.md#b", DisplayText: "a < b", Score: 1.5, LexicalScore: new(1.5),
		MatchType: "lexical", Confidence: "low", SecurityFlags: []string{},
	}}}
	client, log := connect(t, func(_ context.Context, query string) (search.Answer, error) {
		answer := want
		answer.Query = query
		return answer, nil
	})
	result, text := call(t, client, map[string]any{"query": want.Query})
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
		{"index", broken(fmt.Errorf("%w: %s", search.ErrIndex, detail)), "The index is not ready. Run knowledge-guard index with the same --config as this server."},
		{"query", broken(fmt.Errorf("%w: %s: %q and %s", search.ErrQuery, detail, query, query)), "The query is not valid"},
		{"other", broken(errors.New(detail)), "The search failed"},
		{"panic", func(context.Context, string) (search.Answer, error) { panic(detail + query) }, "The search failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, log := connect(t, tc.find)
			for range 2 { // The server must live on after an error.
				result, text := call(t, client, map[string]any{"query": query})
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
	})
	for _, arguments := range []any{
		nil, map[string]any{}, map[string]any{"query": " \n"}, map[string]any{"query": 7}, map[string]any{"query": nil},
		map[string]any{"query": "a", "ferry": 1}, []string{"ferry"},
	} {
		result, text := call(t, client, arguments)
		if !result.IsError || !strings.HasPrefix(text, "The arguments are not valid") || strings.Contains(text, "ferry") {
			t.Errorf("arguments %v: %q, error %t", arguments, text, result.IsError)
		}
	}
}
