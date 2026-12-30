// Command stub is a test double for the contract tests, not product code.
// It searches nothing: it returns recorded answers.
package main

import (
	"context"
	"embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const usage = "usage: stub search --json QUERY | stub mcp"

//go:embed answers/*.json
var recorded embed.FS

type searchInput struct {
	Query string `json:"query"`
}

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	var err error
	switch {
	case len(args) == 3 && args[0] == "search" && args[1] == "--json":
		var answer jsontext.Value
		if answer, err = search(args[2]); err == nil {
			_, err = fmt.Fprintln(stdout, string(answer))
		}
	case len(args) == 1 && args[0] == "mcp":
		err = serve(ctx)
	default:
		fmt.Fprintln(stderr, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func serve(ctx context.Context) error {
	server := mcp.NewServer(&mcp.Implementation{Name: "contract-stub", Version: "0"}, nil)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "search_knowledge",
		Description: "Return the recorded answer to a query.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *mcp.CallToolRequest, in searchInput) (*mcp.CallToolResult, any, error) {
		answer, err := search(in.Query)
		return nil, answer, err
	})
	return server.Run(ctx, &mcp.StdioTransport{})
}

func search(query string) (jsontext.Value, error) {
	files, err := fs.Glob(recorded, "answers/*.json")
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		answer, err := recorded.ReadFile(file)
		if err != nil {
			return nil, err
		}
		var question searchInput
		if err := json.Unmarshal(answer, &question); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		if question.Query == query {
			return answer, nil
		}
	}
	return json.Marshal(map[string]any{"query": query, "index_incomplete": false, "results": []any{}})
}
