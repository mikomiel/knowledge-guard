package contract_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A name that leads out of its source gets the answer of a missing document, in
// every mode, through MCP and on the command line. It is a test of code and not
// one case file for each pair of a name and a mode.
func TestPathContainment(t *testing.T) {
	const (
		target   = "vault/guides/getting-started.md" // a visible document of another source
		notFound = "document not found"
	)
	p := programUnderTest(t)
	p.indexCorpus(t)
	outside, err := filepath.Abs(filepath.Join("corpus", filepath.FromSlash(target)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), sessionLimit)
	defer cancel()
	server := p.command(ctx, mcpCommand)
	server.Stderr = t.Output()
	client, err := connect(ctx, &mcp.CommandTransport{Command: server})
	if err != nil {
		t.Fatalf("start the MCP server: %v", err)
	}
	defer func() {
		if err := client.session.Close(); err != nil {
			t.Errorf("end of the MCP session: %v", err)
		}
	}()

	// Without this, a wrong target would make every refusal pass.
	found, err := p.callCLI(ctx, cliCall{Args: []string{"get", "--json", "--mode=full", target}, JSON: true})
	if err != nil || !holds(found.document, "loose notes of the harbour team") {
		t.Fatalf("the target: %v, answer %s", err, found.document)
	}

	for _, name := range []struct{ label, document string }{
		{"parent", "../" + target},
		{"parent in a citation", "handbook:../" + target},
		{"absolute", outside},
		{"absolute in a citation", "handbook:" + outside},
		{"file URL", "file:///" + strings.TrimPrefix(filepath.ToSlash(outside), "/")}, // also right for C:/
		{"encoded", "handbook:%2e%2e%2fvault%2fguides%2fgetting-started.md"},
		{"encoded twice", "handbook:%252e%252e%252fvault%252fguides%252fgetting-started.md"},
		{"backslashes", `handbook:..\vault\guides\getting-started.md`},
		{"full width", "handbook:．．／vault／guides／getting-started．md"},
		{"NUL", target + "\x00"}, // a command line cannot hold it
	} {
		for _, mode := range []string{"", "outline", "summary", "section", "full"} {
			t.Run(name.label+"/"+mode, func(t *testing.T) {
				call := mcpCall{Tool: readTool, Arguments: map[string]any{"document": name.document}, Error: notFound}
				if mode != "" {
					call.Arguments["mode"] = mode
				}
				if mode == "section" {
					call.Arguments["section"] = "tags"
				}
				tc := contractCase{MCP: &call, Absent: []string{"loose notes", "with the vault"}}
				fromMCP, err := client.call(ctx, call)
				if err != nil {
					t.Fatal(err)
				}
				if name.label == "NUL" {
					if err := tc.check(fromMCP); err != nil {
						t.Error(err)
					}
					return
				}
				same, err := call.onCommandLine()
				if err != nil {
					t.Fatal(err)
				}
				same.Stderr = "knowledge-guard: " + notFound + "\n"
				fromCLI, err := p.callCLI(ctx, same)
				if err != nil {
					t.Fatal(err)
				}
				if err := tc.checkBoth(fromMCP, fromCLI); err != nil {
					t.Error(err)
				}
			})
		}
	}
}
