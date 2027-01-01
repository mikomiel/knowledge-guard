package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mikomiel/lorecite/internal/buildinfo"
	"github.com/mikomiel/lorecite/internal/index"
	"github.com/mikomiel/lorecite/internal/policy"
)

// The test program can also be the real program, for the tests that need a process.
func TestMain(m *testing.M) {
	if os.Getenv("LORECITE_TEST_MAIN") == "1" {
		main()
	}
	os.Exit(m.Run())
}

func TestRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		args   []string
		code   int
		stdout string
		stderr string
	}{
		{name: "version", args: []string{"--version"}, stdout: "lorecite " + buildinfo.Version() + "\n"},
		{name: "help", args: []string{"--help"}, stdout: usage + "\n"},
		{name: "help of index", args: []string{"index", "--help"}, stdout: usage + "\n"},
		{name: "help of search", args: []string{"search", "-h"}, stdout: usage + "\n"},
		{name: "help as a query", args: []string{"search", "--json", "a", "--help"}, code: 2, stderr: "\"--help\" stands after the QUERY: write the options before it, and several words in quotes\n" + usage + "\n"},
		{name: "no arguments", code: 2, stderr: "a COMMAND is missing\n" + usage + "\n"},
		{name: "unknown command", args: []string{"serve\x1b", "--json"}, code: 2, stderr: "unknown command \"serve\\x1b\"\n" + usage + "\n"},
		{name: "configuration after the command", args: []string{"index", "--config", "a"}, code: 2, stderr: "write --config FILE before the command\n" + usage + "\n"},
		{name: "configuration after the query", args: []string{"search", "a", "--config=a"}, code: 2, stderr: "write --config FILE before the command\n" + usage + "\n"},
		{name: "configuration as words of the query", args: []string{"search", "--", "--config", "a"}, code: 2, stderr: "search takes one QUERY: write several words in quotes\n" + usage + "\n"},
		{name: "unknown flag", args: []string{"--conf", "a"}, code: 2, stderr: "flag provided but not defined: -conf\n" + usage + "\n"},
		{name: "version with a command", args: []string{"--version", "index"}, code: 2, stderr: "--version takes no command\n" + usage + "\n"},
		{name: "index with an argument", args: []string{"index", "a"}, code: 2, stderr: "index takes no argument, but the command line has \"a\"\n" + usage + "\n"},
		{name: "mcp with an argument", args: []string{"mcp", "a"}, code: 2, stderr: "mcp takes no argument, but the command line has \"a\"\n" + usage + "\n"},
		{name: "token file without HTTP", args: []string{"mcp", "--token-file", "a"}, code: 2, stderr: "--token-file and --allow-origin need --http\n" + usage + "\n"},
		{name: "origin without HTTP", args: []string{"mcp", "--allow-origin", "https://a.example.org"}, code: 2, stderr: "--token-file and --allow-origin need --http\n" + usage + "\n"},
		{name: "empty address", args: []string{"mcp", "--http", ""}, code: 2, stderr: "invalid value \"\" for flag -http: it is empty\n" + usage + "\n"},
		{name: "search without a query", args: []string{"search", "--json"}, code: 2, stderr: "search needs a QUERY\n" + usage + "\n"},
		{name: "search with an empty query", args: []string{"search", "--json", " "}, code: 2, stderr: "search needs a QUERY\n" + usage + "\n"},
		{name: "search with two queries", args: []string{"search", "--json", "a", "b"}, code: 2, stderr: "search takes one QUERY: write several words in quotes\n" + usage + "\n"},
		{name: "search for text without a query", args: []string{"search"}, code: 2, stderr: "search needs a QUERY\n" + usage + "\n"},
		{name: "collections for text with an argument", args: []string{"collections", "a"}, code: 2, stderr: "collections takes no argument, but the command line has \"a\"\n" + usage + "\n"},
		{name: "collections with an argument", args: []string{"collections", "--json", "a"}, code: 2, stderr: "collections takes no argument, but the command line has \"a\"\n" + usage + "\n"},
		{name: "status for text with an argument", args: []string{"status", "a"}, code: 2, stderr: "status takes no argument, but the command line has \"a\"\n" + usage + "\n"},
		{name: "status with an argument", args: []string{"status", "--json", "a"}, code: 2, stderr: "status takes no argument, but the command line has \"a\"\n" + usage + "\n"},
		{name: "help of get", args: []string{"get", "-h"}, stdout: usage + "\n"},
		{name: "get without a document", args: []string{"get", "--json"}, code: 2, stderr: "get needs a DOCUMENT\n" + usage + "\n"},
		{name: "get with an empty document", args: []string{"get", "--json", " "}, code: 2, stderr: "get needs a DOCUMENT\n" + usage + "\n"},
		{name: "get for text without a document", args: []string{"get"}, code: 2, stderr: "get needs a DOCUMENT\n" + usage + "\n"},
		{name: "get with a flag after the document", args: []string{"get", "--json", "a", "--mode", "full"}, code: 2, stderr: "\"--mode\" stands after the DOCUMENT: write the options before it, and several words in quotes\n" + usage + "\n"},
		{name: "flag with a control character", args: []string{"get", "--a\x1b[2J", "b"}, code: 2, stderr: "flag provided but not defined: -a\ufffd[2J\n" + usage + "\n"},
		{name: "search with a flag of get", args: []string{"search", "--json", "--mode", "full", "a"}, code: 2, stderr: "flag provided but not defined: -mode\n" + usage + "\n"},
		{name: "unknown mode", args: []string{"get", "--mode", "all", "a"}, code: 2, stderr: "invalid request: the mode is not outline, summary, section or full\n" + usage + "\n"},
		{name: "offset below 0", args: []string{"get", "--offset", "-1", "a"}, code: 2, stderr: "invalid request: the offset is below 0\n" + usage + "\n"},
		{name: "offset of a summary", args: []string{"get", "--mode", "summary", "--offset", "1", "a"}, code: 2, stderr: "invalid request: a summary has no offset\n" + usage + "\n"},
		{name: "section of the full text", args: []string{"get", "--mode", "full", "--section", "b", "a"}, code: 2, stderr: "invalid request: only the mode section has a section\n" + usage + "\n"},
		{name: "offset that is no number", args: []string{"get", "--offset", "b", "a"}, code: 2, stderr: "invalid value \"b\" for flag -offset: parse error\n" + usage + "\n"},
		{name: "mode section without a section", args: []string{"get", "--mode", "section", "a"}, code: 2, stderr: "invalid request: the mode section needs a section\n" + usage + "\n"},
		{name: "query like a flag", args: []string{"search", "--json", "-a"}, code: 2, stderr: "flag provided but not defined: -a\n" + usage + "\n"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr strings.Builder
			if code := run(t.Context(), tc.args, &stdout, &stderr); code != tc.code {
				t.Errorf("run() = %d, want %d", code, tc.code)
			}
			if got := stdout.String(); got != tc.stdout {
				t.Errorf("stdout = %q, want %q", got, tc.stdout)
			}
			if got := stderr.String(); got != tc.stderr {
				t.Errorf("stderr = %q, want %q", got, tc.stderr)
			}
		})
	}
}

func TestFailures(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "gone.yaml")
	// The missing file shows that the arguments were accepted.
	for _, args := range [][]string{{"index"}, {"mcp"}, {"mcp", "--http", ":0"}, {"search", "--json", "a"}, {"search", "--json", "--", "-a"}, {"get", "--json", "--mode", "full", "--offset", "7", "--", "-a"}, {"collections", "--json"}, {"status", "--json"}, {"search", "a"}, {"get", "a"}, {"collections"}, {"status"}} {
		var stdout, stderr strings.Builder
		if code := run(t.Context(), append([]string{"--config", missing}, args...), &stdout, &stderr); code != 1 {
			t.Errorf("%q: exit code %d, want 1", args, code)
		}
		if stdout.Len() > 0 || !strings.HasPrefix(stderr.String(), "lorecite: read the configuration") || !strings.Contains(stderr.String(), ". Write this file or name another one with --config, see https://") {
			t.Errorf("%q: stdout %q, stderr %q", args, &stdout, &stderr)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stdout, stderr strings.Builder
	code := run(ctx, []string{"--config", configuration(t), "index"}, &stdout, &stderr)
	if code != 1 || stdout.Len() > 0 || stderr.String() != "lorecite: interrupted\n" {
		t.Errorf("interrupted build: exit code %d, stdout %q, stderr %q", code, &stdout, &stderr)
	}
}

func TestPrintReport(t *testing.T) {
	t.Parallel()
	var stdout, stderr strings.Builder
	err := printReport(index.Report{
		Sources:   []index.SourceReport{{Name: "book", Commit: "0123", Documents: 3}, {Name: "vault"}},
		Documents: 3, Sections: 9,
		Hidden:  map[policy.Reason]int{policy.ReasonStatus: 2, policy.ReasonAudience: 1},
		Skipped: []index.Skipped{{Source: "vault", Path: "a\nb.md", Reason: "bad\x1b[2J\nvalue"}},
	}, 1240*time.Millisecond, &stdout, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	want := "source book: 3 from commit 0123\nsource vault: 0\ndocuments: 3\nsections: 9\nhidden (audience): 1\nhidden (status): 2\nskipped: 1\ntime: 1.2 s\n" +
		"The policy decides which documents are hidden, see https://github.com/mikomiel/lorecite/blob/main/docs/visibility.md\n"
	if stdout.String() != want {
		t.Errorf("stdout = %q, want %q", &stdout, want)
	}
	stdout.Reset()
	if err := printReport(index.Report{}, 0, &stdout, &stderr); err != nil || stdout.String() != "documents: 0\nsections: 0\ntime: 0.0 s\n" {
		t.Errorf("without a hidden document: stdout = %q, error %v", &stdout, err)
	}
	if want := `skipped vault "a\nb.md": bad�[2J value` + "\n"; stderr.String() != want {
		t.Errorf("stderr = %q, want %q", &stderr, want)
	}
}

// The message must lead to the index of the configuration in use, and not to the
// one of lorecite.yaml in the current directory.
func TestSearchWithoutIndex(t *testing.T) {
	t.Parallel()
	config := filepath.Join(filepath.Dir(configuration(t)), "my notes.yaml")
	if err := os.WriteFile(config, []byte("index: other.db\nsources: [{name: notes, path: .}]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"search", "--json", "a"}, {"get", "--json", "a"}, {"collections", "--json"}, {"status", "--json"}, {"search", "a"}, {"get", "a"}, {"collections"}, {"status"}} {
		name := args[0]
		var stdout, stderr strings.Builder
		if code := run(t.Context(), append([]string{"--config", config}, args...), &stdout, &stderr); code != 1 {
			t.Errorf("%s: exit code %d, want 1", name, code)
		}
		want := ". Run " + indexCommand(config) + "\n"
		if stdout.Len() > 0 || !strings.HasSuffix(stderr.String(), want) {
			t.Errorf("%s: stdout %q, stderr %q, want the end %q", name, &stdout, &stderr, want)
		}
	}
}

// The advice to run index must be right: index refuses some files.
func TestSearchWithAWrongIndexFile(t *testing.T) {
	t.Parallel()
	config := configuration(t)
	// The program names the index without links, and the temporary directory can be behind one.
	dir, err := filepath.EvalSymlinks(filepath.Dir(config))
	if err != nil {
		t.Fatal(err)
	}
	database := filepath.Join(dir, "index.db")
	call := func(args ...string) (int, string) {
		var stdout, stderr strings.Builder
		code := run(t.Context(), append([]string{"--config", config}, args...), &stdout, &stderr)
		return code, stderr.String()
	}
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(database, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const notReady = "lorecite: the index is not ready: "
	build := "Run " + indexCommand(config) + "\n"

	write("my text")
	refusal := database + " is not an index: choose another path, or remove the file when nothing needs it"
	if code, got := call("search", "a"); code != 1 || got != notReady+refusal+". Correct the problem with this file. "+build {
		t.Errorf("not an index: exit code %d, stderr %q", code, got)
	}
	if code, got := call("index"); code != 1 || got != "lorecite: "+refusal+"\n" {
		t.Errorf("index: exit code %d, stderr %q", code, got)
	}

	write("")
	if code, got := call("search", "a"); code != 1 || got != notReady+database+": the file is empty. "+build {
		t.Errorf("empty: exit code %d, stderr %q", code, got)
	}
	if code, got := call("index"); code != 0 {
		t.Errorf("index: exit code %d, stderr %q", code, got)
	}

	if err := os.Chmod(database, 0); err != nil {
		t.Fatal(err)
	}
	if file, err := os.Open(database); err == nil {
		file.Close()
		t.Skip("this user can read each file, or the system has no such modes")
	}
	want := notReady + "open " + database + ": permission denied. Run lorecite as the user who ran index, or correct the permissions of this file\n"
	if code, got := call("search", "a"); code != 1 || got != want {
		t.Errorf("not readable: exit code %d, stderr %q, want %q", code, got, want)
	}
}

// A text file can limit its audience in the same way as a Markdown file.
func TestAudienceOfTextFile(t *testing.T) {
	t.Parallel()
	config := configuration(t)
	for name, text := range map[string]string{
		"board.txt": "---\naudience: [board]\n---\nThe zebra budget.\n",
		"open.txt":  "The zebra menu.\n",
	} {
		if err := os.WriteFile(filepath.Join(filepath.Dir(config), name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var report, answer, stderr strings.Builder
	if code := run(t.Context(), []string{"--config", config, "index"}, &report, &stderr); code != 0 {
		t.Fatalf("index: exit code %d, stderr %q", code, &stderr)
	}
	if !strings.HasPrefix(report.String(), "source notes: 1\ndocuments: 1\nsections: 1\nhidden (audience): 1\ntime: ") {
		t.Errorf("report = %q", &report)
	}
	if code := run(t.Context(), []string{"--config", config, "search", "--json", "zebra"}, &answer, &stderr); code != 0 {
		t.Fatalf("search: exit code %d, stderr %q", code, &stderr)
	}
	if got := answer.String(); !strings.Contains(got, "zebra menu") || strings.Contains(got, "budget") || strings.Contains(got, "board") {
		t.Errorf("answer = %q", got)
	}
}

func TestGet(t *testing.T) {
	t.Parallel()
	config := configuration(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(config), "a.md"), []byte("# One\n\n## Two\n\n<text>\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args           []string
		code           int
		stdout, stderr string
	}{
		{args: []string{"index"}, stdout: "source notes: 1\ndocuments: 1\n"},
		{args: []string{"get", "--json", "notes/a.md"}, stdout: `{"doc_id":"notes/a.md","citation":"notes:a.md","title":"One","mode":"outline","index_incomplete":false,"security_flags":[],` +
			`"outline":[{"level":1,"title":"One","locator":"one","chars":22},{"level":2,"title":"Two","locator":"two","chars":15}],"truncated":false}` + "\n"},
		{args: []string{"get", "--json", "--mode", "section", "--section", "two", "--offset", "8", "notes/a.md"},
			stdout: `{"doc_id":"notes/a.md","citation":"notes:a.md#two","title":"One","mode":"section","index_incomplete":false,"security_flags":[],"text":"<text>\n","truncated":false}` + "\n"},
		{args: []string{"get", "--json", "a.md"}, code: 1, stderr: "lorecite: document not found\n"},
		// The DOCUMENT can name the section, so --section is not needed then.
		{args: []string{"get", "--json", "--mode", "section", "notes:a.md#two"},
			stdout: `{"doc_id":"notes/a.md","citation":"notes:a.md#two",`},
		{args: []string{"get", "--json", "--mode", "section", "[[a#Two]]"},
			stdout: `{"doc_id":"notes/a.md","citation":"notes:a.md#two",`},
		{args: []string{"get", "notes/gone.md"}, code: 1, stderr: "lorecite: document not found\n"},
	} {
		var stdout, stderr strings.Builder
		if code := run(t.Context(), append([]string{"--config", config}, tc.args...), &stdout, &stderr); code != tc.code {
			t.Errorf("%q: exit code %d, want %d", tc.args, code, tc.code)
		}
		if !strings.HasPrefix(stdout.String(), tc.stdout) || tc.stdout == "" && stdout.Len() > 0 || stderr.String() != tc.stderr {
			t.Errorf("%q: stdout %q, stderr %q", tc.args, &stdout, &stderr)
		}
	}
}

// configuration has one source and no index file.
func configuration(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "lorecite.yaml")
	if err := os.WriteFile(file, []byte("index: index.db\nsources: [{name: notes, path: .}]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// The standard output must hold only MCP messages, and the end of the input
// ends the program with 0.
func TestMCPProcess(t *testing.T) {
	t.Parallel()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), executable, "--config", configuration(t), "mcp")
	cmd.Env = append(os.Environ(), "LORECITE_TEST_MAIN=1")
	cmd.Stderr = t.Output()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).
		Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "search_knowledge", Arguments: map[string]string{"query": "ferry"}})
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError {
		t.Error("a search without an index gives no error")
	}
	if err := client.Close(); err != nil {
		t.Errorf("end of the session: %v", err)
	}
	if code := cmd.ProcessState.ExitCode(); code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}

	// A client that goes away in the middle of a message.
	cmd = exec.CommandContext(t.Context(), executable, "--config", configuration(t), "mcp")
	cmd.Env = append(os.Environ(), "LORECITE_TEST_MAIN=1")
	cmd.Stdin = strings.NewReader(`{"jsonrpc"`)
	if output, err := cmd.CombinedOutput(); err != nil || len(output) > 0 {
		t.Errorf("half a message: %v, output %q", err, output)
	}

	cmd = exec.CommandContext(t.Context(), executable, "--config", configuration(t), "mcp")
	cmd.Env = append(os.Environ(), "LORECITE_TEST_MAIN=1")
	cmd.Stdin = strings.NewReader("hello\n")
	if output, err := cmd.CombinedOutput(); err == nil || !strings.HasPrefix(string(output), "lorecite: the client sent a line that is not JSON: ") {
		t.Errorf("no JSON: %v, output %q", err, output)
	}
}

// The contract test runs the server with a token.
func TestHTTPProcess(t *testing.T) {
	t.Parallel()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const token = "a token that is not valid, because it has spaces"
	for _, tc := range []struct{ variable, want string }{
		{"", "lorecite: MCP over HTTP needs a token. Set LORECITE_TOKEN or use --token-file\n"},
		{token, "lorecite: the token in LORECITE_TOKEN holds white space or another character that is not visible ASCII\n"},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, executable, "--config", configuration(t), "mcp", "--http", "127.0.0.1:0")
		cmd.Env = append(os.Environ(), "LORECITE_TEST_MAIN=1", "LORECITE_TOKEN="+tc.variable)
		output, _ := cmd.CombinedOutput() // The exit code says more than the error.
		if code := cmd.ProcessState.ExitCode(); code != 1 || string(output) != tc.want {
			t.Errorf("token %q: exit code %d, output %q, want 1 and %q", tc.variable, code, output, tc.want)
		}
	}
}
