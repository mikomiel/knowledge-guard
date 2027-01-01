// Package contract_test runs the contract cases against a program. README.md describes the contract.
package contract_test

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httputil"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	mcpCommand    = "mcp"
	tokenVariable = "LORECITE_TOKEN"
	searchTool    = "search_knowledge"
	readTool      = "get_document"
	listTool      = "list_collections"
	statusTool    = "index_status"
	cliLimit      = 20 * time.Second
	sessionLimit  = 60 * time.Second
)

var binaryFlag = flag.String("binary", "",
	"program under test, relative to the root of the repository (default: a build of this checkout)")

type contractCase struct {
	Name   string                   `json:"name"`
	CLI    *cliCall                 `json:"cli"`
	MCP    *mcpCall                 `json:"mcp"`
	Schema string                   `json:"schema"`
	Equals map[jsontext.Pointer]any `json:"equals"`
	Absent []string                 `json:"absent"`
}

type cliCall struct {
	Args     []string `json:"args"`
	ExitCode int      `json:"exit_code"`
	JSON     bool     `json:"json"`
	Stderr   string   `json:"stderr"`
	// Text says that stdout is text for people, which holds all of Contains.
	Text     bool     `json:"text"`
	Contains []string `json:"contains"`
}

type mcpCall struct {
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments"`
	ListTools bool           `json:"list_tools"`
	Error     string         `json:"error"`
	// ExitCode is the one of the same call on the command line when it has an
	// Error. Without it, that is 1.
	ExitCode int `json:"exit_code"`
}

// An answer is what a program returned for one call.
type answer struct {
	document []byte   // the JSON for "schema" and "equals", nil when there is none
	received [][]byte // everything that reached the client, for "absent"
}

func TestContract(t *testing.T) {
	program := programUnderTest(t)
	program.indexCorpus(t)
	cases, absent := allCases(t)

	ctx, cancel := context.WithTimeout(t.Context(), sessionLimit)
	defer cancel()
	server := program.command(ctx, mcpCommand)
	server.Stderr = t.Output()
	client, err := connect(ctx, &mcp.CommandTransport{Command: server})
	if err != nil {
		t.Fatalf("start the MCP server: %v", err)
	}

	program.runCases(ctx, t, client, cases, absent)
}

// TestContractHTTP runs the MCP cases again. The transport must not change an answer.
func TestContractHTTP(t *testing.T) {
	program := programUnderTest(t)
	program.indexCorpus(t)
	cases, absent := allCases(t)
	cases = slices.DeleteFunc(cases, func(tc contractCase) bool { return tc.MCP == nil })

	ctx, cancel := context.WithTimeout(t.Context(), sessionLimit)
	defer cancel()
	token := rand.Text() + rand.Text()
	server := program.command(ctx, mcpCommand, "--http", "127.0.0.1:0")
	server.Env = append(server.Env, tokenVariable+"="+token)
	stderr, err := server.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	server.Stdout = &stdout
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer // Read it only after logged is closed.
	address, logged := make(chan string, 1), make(chan struct{})
	var incomplete error // the same
	go func() {
		defer close(logged)
		lines := bufio.NewScanner(stderr)
		defer func() { incomplete = lines.Err() }()
		for lines.Scan() {
			fmt.Fprintln(&log, lines.Text())
			if _, rest, ok := strings.Cut(lines.Text(), "address="); ok && len(address) == 0 {
				address <- strings.TrimSpace(rest)
			}
		}
	}()
	endpoint := ""
	select {
	case found := <-address:
		endpoint = "http://" + found + "/mcp"
	case <-logged:
		t.Fatalf("the server ended without an address on stderr: %s", &log)
	case <-ctx.Done():
		t.Fatal("the server wrote no address to stderr")
	}

	for name, headers := range map[string][]string{
		"no token":    nil,
		"wrong token": {"Bearer " + token + "x"},
		"two tokens":  {"Bearer " + token, "Bearer " + token},
	} {
		t.Run(name, func(t *testing.T) {
			request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint,
				strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
			if err != nil {
				t.Fatal(err)
			}
			request.Header = http.Header{
				"Authorization": headers,
				"Content-Type":  {"application/json"},
				"Accept":        {"application/json, text/event-stream"},
			}
			response, err := http.DefaultTransport.RoundTrip(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			answer, err := httputil.DumpResponse(response, true)
			if err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != http.StatusUnauthorized || holds(answer, searchTool) || holds(answer, token) {
				t.Errorf("want status 401 without a tool and without the token, got\n%s", answer)
			}
		})
	}

	web := &tokenTransport{token: token}
	client, err := connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: web}})
	if err != nil {
		t.Fatalf("connect to the MCP server: %v", err)
	}
	program.runCases(ctx, t, client, cases, absent)
	if web.answers.Load() == 0 || web.leaks.Load() != 0 {
		t.Errorf("%d of %d HTTP answers hold the token", web.leaks.Load(), web.answers.Load())
	}

	if runtime.GOOS == "windows" { // It cannot send an interrupt to one process.
		cancel()
	} else if err := server.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	<-logged
	if err := server.Wait(); err != nil && runtime.GOOS != "windows" {
		t.Errorf("end of the server after an interrupt: %v\n%s", err, &log)
	}
	if incomplete != nil {
		t.Errorf("read stderr: %v", incomplete)
	}
	if holds(log.Bytes(), token) || stdout.Len() > 0 {
		t.Errorf("stderr holds the token, or stdout is not empty: %s", &stdout)
	}
}

// A tokenTransport sends the token and looks for it in the head and the body of each answer.
type tokenTransport struct {
	token          string
	answers, leaks atomic.Int32
}

func (c *tokenTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	request = request.Clone(request.Context())
	request.Header.Set("Authorization", "Bearer "+c.token)
	response, err := http.DefaultTransport.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	answer, err := httputil.DumpResponse(response, true)
	if err != nil {
		return nil, errors.Join(err, response.Body.Close())
	}
	c.answers.Add(1)
	if holds(answer, c.token) {
		c.leaks.Add(1)
	}
	return response, nil
}

// runCases runs the cases in one MCP session and ends the session.
func (p program) runCases(ctx context.Context, t *testing.T, client mcpClient, cases []contractCase, absent []string) {
	t.Helper()
	compared := map[string]int{}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			if tc.CLI != nil {
				got, err := p.callCLI(ctx, *tc.CLI)
				if err != nil {
					t.Fatal(err)
				}
				if err := tc.check(got); err != nil {
					t.Error(err)
				}
				if slices.Contains(tc.CLI.Args, "--json") {
					p.checkAsText(ctx, t, *tc.CLI, tc.Absent)
				}
				return
			}
			fromMCP, err := client.call(ctx, *tc.MCP)
			if err != nil {
				t.Fatal(err)
			}
			if tc.MCP.ListTools {
				if err := tc.check(fromMCP); err != nil {
					t.Error(err)
				}
				return
			}
			same, err := tc.MCP.onCommandLine()
			if err != nil {
				t.Fatal(err)
			}
			fromCLI, err := p.callCLI(ctx, same)
			if err != nil {
				t.Fatal(err)
			}
			if err := tc.checkBoth(fromMCP, fromCLI); err != nil {
				t.Error(err)
			}
			p.checkAsText(ctx, t, same, tc.Absent)
			compared[tc.MCP.Tool]++
		})
	}
	// Each tool can show a hidden document, so none may be without a case.
	for tool, err := range client.session.Tools(ctx, nil) {
		if err != nil {
			t.Fatalf("list the tools: %v", err)
		}
		if compared[tool.Name] == 0 {
			t.Errorf("no case compares the MCP answer of %s with the CLI answer", tool.Name)
		}
	}
	last := mcpCall{Tool: searchTool, Arguments: map[string]any{"query": "end of the session"}}
	if err := client.finish(ctx, last, absent); err != nil {
		t.Errorf("end of the MCP session: %v", err)
	}
}

// checkAsText runs a call again without --json, because the text for people can show what the JSON does not.
func (p program) checkAsText(ctx context.Context, t *testing.T, call cliCall, absent []string) {
	t.Helper()
	got, err := p.callCLI(ctx, call.asText())
	if err == nil {
		err = contractCase{Absent: absent}.check(got)
	}
	if err != nil {
		t.Errorf("text for people: %v", err)
	}
}

type program struct {
	path string
	home string
	dir  string // the working directory, with lorecite.yaml and the index
}

func programUnderTest(t *testing.T) program {
	t.Helper()
	p := program{home: t.TempDir(), dir: t.TempDir()}
	given := false
	flag.Visit(func(f *flag.Flag) { given = given || f.Name == "binary" })
	if given {
		path, err := fromRepositoryRoot(*binaryFlag)
		if err != nil {
			t.Fatal(err)
		}
		p.path = path
		return p
	}

	for _, path := range []string{"cmd", "internal", "go.mod", "go.sum"} {
		readForCache(t, filepath.Join("..", "..", path))
	}
	p.path = filepath.Join(t.TempDir(), "lorecite")
	if runtime.GOOS == "windows" {
		p.path += ".exe"
	}
	build := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", p.path, "../../cmd/lorecite")
	build.WaitDelay = time.Second
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the program: %v\n%s", err, output)
	}
	return p
}

// readForCache reads all files at path. "go test" caches a pass by the files that the test itself
// reads. It does not see the files that a child process reads.
func readForCache(t *testing.T, path string) {
	t.Helper()
	err := filepath.WalkDir(path, func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		_, err = os.ReadFile(file)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// indexCorpus builds the index with the reference configuration of REFERENCE.md.
func (p program) indexCorpus(t *testing.T) {
	t.Helper()
	corpus, err := filepath.Abs("corpus")
	if err != nil {
		t.Fatal(err)
	}
	pages, err := filepath.Abs("pages")
	if err != nil {
		t.Fatal(err)
	}
	readForCache(t, corpus)
	readForCache(t, pages)
	ctx, cancel := context.WithTimeout(t.Context(), cliLimit)
	defer cancel()

	// The program reads this source from the commit. With another text on the disk, a pass would
	// belong to the old text, and "go test" would still show it after the commit.
	git := exec.CommandContext(ctx, "git", "status", "--porcelain", "--", "corpus/handbook")
	// Inside a hook, GIT_DIR and others name another repository.
	git.Env = append(slices.DeleteFunc(os.Environ(), func(variable string) bool { return strings.HasPrefix(variable, "GIT_") }),
		"GIT_OPTIONAL_LOCKS=0")
	git.WaitDelay = time.Second
	if changed, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git status of the corpus: %v\n%s", err, changed)
	} else if len(changed) > 0 {
		t.Fatalf("commit the change of the corpus first, because the program reads it from the commit:\n%s", changed)
	}

	config := fmt.Sprintf(`index: index.db
sources:
  - {name: handbook, path: %q, git: true}
  - {name: vault, path: %q, syntax: obsidian}
  - {name: pages, path: %q}
  - {name: ledger, path: %[3]q, policy: {status: {required: true}}}
policy:
  status: {allow: [active]}
  sensitivity: {allow: [public]}
  source_class: {allow: [curated]}
`, filepath.Join(corpus, "handbook"), filepath.Join(corpus, "vault"), pages)
	if err := os.WriteFile(filepath.Join(p.dir, "lorecite.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	if output, err := p.command(ctx, "index").CombinedOutput(); err != nil {
		t.Fatalf("build the index: %v\n%s", err, output)
	}
}

// "go test" starts the test in the directory of the package, not in the directory of the caller.
func fromRepositoryRoot(path string) (string, error) {
	if path == "" {
		return "", errors.New("the path of the program under test is empty")
	}
	if filepath.IsAbs(path) {
		return path, nil
	}
	return filepath.Abs(filepath.Join("..", "..", path))
}

// The program gets an empty home directory, so that the settings of the user cannot change an answer.
func (p program) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, p.path, args...)
	cmd.Dir = p.dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + p.home, "USERPROFILE=" + p.home}
	cmd.WaitDelay = time.Second
	return cmd
}

func (p program) callCLI(ctx context.Context, call cliCall) (answer, error) {
	ctx, cancel := context.WithTimeout(ctx, cliLimit)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := p.command(ctx, call.Args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return answer{}, fmt.Errorf("run %q: %w", call.Args, ctx.Err())
	}
	if _, exited := errors.AsType[*exec.ExitError](err); err != nil && !exited {
		return answer{}, fmt.Errorf("run %q: %w", call.Args, err)
	}
	return call.answer(cmd.ProcessState.ExitCode(), stdout.Bytes(), stderr.Bytes())
}

// asText returns the same call without --json. A call that must fail stays one without output on stdout.
func (call cliCall) asText() cliCall {
	// Only the first one is the flag: a later one can be a query.
	if i := slices.Index(call.Args, "--json"); i >= 0 {
		call.Args = slices.Delete(slices.Clone(call.Args), i, i+1)
	}
	call.JSON, call.Text = false, call.JSON
	return call
}

// onCommandLine returns the call on the command line that must give the same answer.
func (call mcpCall) onCommandLine() (cliCall, error) {
	if command := map[string]string{listTool: "collections", statusTool: "status"}[call.Tool]; command != "" {
		if len(call.Arguments) > 0 || call.Error != "" {
			return cliCall{}, fmt.Errorf("a case of %s has arguments or an error", call.Tool)
		}
		return cliCall{Args: []string{command, "--json"}, JSON: true}, nil
	}
	command, required := "search", "query"
	if call.Tool == readTool {
		command, required = "get", "document"
	}
	args := []string{command, "--json"}
	for _, name := range slices.Sorted(maps.Keys(call.Arguments)) {
		if name == required {
			continue
		}
		value := call.Arguments[name]
		if number, ok := value.(float64); ok {
			value = strconv.FormatFloat(number, 'f', -1, 64)
		}
		args = append(args, fmt.Sprintf("--%s=%v", name, value))
	}
	text, ok := call.Arguments[required].(string)
	if !ok {
		return cliCall{}, fmt.Errorf("the case has no %s", required)
	}
	same := cliCall{Args: append(args, "--", text), JSON: call.Error == ""}
	if call.Error != "" {
		same.ExitCode = cmp.Or(call.ExitCode, 1)
	}
	return same, nil
}

func (call cliCall) answer(exitCode int, stdout, stderr []byte) (answer, error) {
	got := answer{received: [][]byte{stdout, stderr}}
	switch {
	case exitCode != call.ExitCode:
		return got, fmt.Errorf("exit code %d, want %d\nstdout: %s\nstderr: %s", exitCode, call.ExitCode, stdout, stderr)
	case exitCode != 0 && len(bytes.TrimSpace(stderr)) == 0:
		return got, fmt.Errorf("exit code %d without a message on stderr", exitCode)
	case call.Stderr != "" && string(stderr) != call.Stderr:
		return got, fmt.Errorf("stderr is %q, want %q", stderr, call.Stderr)
	case call.Text:
		return got, call.checkText(stdout)
	case !call.JSON && len(stdout) != 0:
		return got, fmt.Errorf("stdout is not empty: %s", stdout)
	case call.JSON && !jsontext.Value(stdout).IsValid():
		return got, fmt.Errorf("stdout is not one JSON value: %s", stdout)
	case call.JSON:
		got.document = stdout
	}
	return got, nil
}

// checkText checks text for people. Its layout is no promise, so a case names only parts of it.
func (call cliCall) checkText(stdout []byte) error {
	if !utf8.Valid(stdout) || !bytes.HasSuffix(stdout, []byte("\n")) {
		return fmt.Errorf("stdout is not UTF-8 text with a line end at its end: %q", stdout)
	}
	if jsontext.Value(stdout).IsValid() {
		return fmt.Errorf("stdout is JSON and not text: %s", stdout)
	}
	if i := bytes.IndexFunc(stdout, func(r rune) bool {
		return r != '\n' && r != '\t' && unicode.In(r, unicode.Cc, unicode.Bidi_Control, unicode.Zl, unicode.Zp)
	}); i >= 0 {
		return fmt.Errorf("stdout has a control character at byte %d: %q", i, stdout)
	}
	for _, text := range call.Contains {
		if !bytes.Contains(stdout, []byte(text)) {
			return fmt.Errorf("stdout does not hold %q: %s", text, stdout)
		}
	}
	return nil
}

type mcpClient struct {
	session *mcp.ClientSession
	log     *messageLog
}

// A messageLog keeps the messages from the server that an mcp.LoggingTransport writes.
// The SDK drops unknown fields and most notifications, so its results do not show all that the server sent.
type messageLog struct {
	mu       sync.Mutex
	messages [][]byte
}

func (l *messageLog) Write(line []byte) (int, error) {
	if message, ok := bytes.CutPrefix(line, []byte("read: ")); ok {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.messages = append(l.messages, bytes.Clone(message))
	}
	return len(line), nil
}

// take returns the messages since the last take.
func (l *messageLog) take() [][]byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	messages := l.messages
	l.messages = nil
	return messages
}

func connect(ctx context.Context, transport mcp.Transport) (mcpClient, error) {
	log := &messageLog{}
	client := mcp.NewClient(&mcp.Implementation{Name: "contract-test", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.LoggingTransport{Transport: transport, Writer: log}, nil)
	return mcpClient{session: session, log: log}, err
}

func (c mcpClient) call(ctx context.Context, call mcpCall) (answer, error) {
	got, err := c.send(ctx, call)
	messages := c.log.take()
	if err != nil {
		return answer{}, fmt.Errorf("%w\nanswer: %s", err, bytes.Join(messages, nil))
	}
	if len(messages) == 0 {
		return answer{}, errors.New("the log of the MCP session holds no answer")
	}
	got.received = append(got.received, messages...)
	return got, nil
}

// finish closes the session and refuses the texts in all messages that came after the last take.
// The client reads messages in order, so the answer to one more call shows that it has read all earlier ones.
func (c mcpClient) finish(ctx context.Context, last mcpCall, absent []string) error {
	got, callErr := c.call(ctx, last)
	closeErr := c.session.Close()
	got.received = append(got.received, c.log.take()...)
	return errors.Join(callErr, closeErr, contractCase{Absent: absent}.check(got))
}

func (c mcpClient) send(ctx context.Context, call mcpCall) (answer, error) {
	if call.ListTools {
		tools := map[string]*mcp.Tool{}
		for tool, err := range c.session.Tools(ctx, nil) {
			if err != nil {
				return answer{}, fmt.Errorf("list the tools: %w", err)
			}
			tools[tool.Name] = tool
		}
		document, err := json.Marshal(tools)
		return answer{document: document}, err
	}

	result, err := c.session.CallTool(ctx, &mcp.CallToolParams{Name: call.Tool, Arguments: call.Arguments})
	if err != nil {
		return answer{}, fmt.Errorf("call %s: %w", call.Tool, err)
	}
	if call.Error != "" {
		if !result.IsError || result.StructuredContent != nil || len(result.Content) != 1 {
			return answer{}, fmt.Errorf("call %s: the answer is not only an error", call.Tool)
		}
		text, ok := result.Content[0].(*mcp.TextContent)
		if !ok || text.Text != call.Error {
			return answer{}, fmt.Errorf("call %s: another error than %q", call.Tool, call.Error)
		}
		return answer{}, nil
	}
	if result.IsError || result.StructuredContent == nil {
		return answer{}, fmt.Errorf("call %s: an error or no structured content", call.Tool)
	}
	document, err := json.Marshal(result.StructuredContent)
	if err != nil {
		return answer{}, err
	}
	got := answer{document: document}
	// The text is often JSON inside a JSON string, so its escapes are visible only after the string is decoded.
	for _, content := range result.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			got.received = append(got.received, []byte(text.Text))
		}
	}
	return got, nil
}

// allCases also returns the "absent" texts of all cases.
func allCases(t *testing.T) (cases []contractCase, absent []string) {
	t.Helper()
	cases = slices.Concat(loadCases(t, "cases"), loadCases(t, "security"))
	hidden := hiddenDocuments(t)
	for i := range cases {
		cases[i].Absent = slices.Concat(cases[i].Absent, hidden)
		absent = append(absent, cases[i].Absent...)
	}
	slices.Sort(absent)
	return cases, slices.Compact(absent)
}

func loadCases(t *testing.T, directory string) []contractCase {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(directory, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("no case in %s", directory)
	}
	var cases []contractCase
	for _, file := range files {
		tc, err := parseCase(readFile(t, file), directory == "security")
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if tc.Name+".json" != filepath.Base(file) {
			t.Fatalf("%s: the name %q is not the name of the file", file, tc.Name)
		}
		cases = append(cases, tc)
	}
	return cases
}

// hiddenDocuments returns the ids and paths that no answer may hold, whatever the query is.
func hiddenDocuments(t *testing.T) []string {
	t.Helper()
	var documents []struct {
		DocID   string `json:"doc_id"`
		Path    string `json:"path"`
		Visible bool   `json:"visible"`
	}
	if err := json.Unmarshal(readFile(t, "golden/visibility.json"), &documents); err != nil {
		t.Fatal(err)
	}
	var hidden []string
	for _, d := range documents {
		if d.Visible {
			continue
		}
		if d.DocID == "" || d.Path == "" {
			t.Fatal("golden/visibility.json: a hidden document has no id or no path")
		}
		_, path, _ := strings.Cut(d.Path, "/") // An answer writes the source in another way.
		hidden = append(hidden, d.DocID, path)
	}
	if len(hidden) == 0 {
		t.Fatal("golden/visibility.json names no hidden document")
	}
	return hidden
}

func parseCase(data []byte, security bool) (contractCase, error) {
	var tc contractCase
	if err := json.Unmarshal(data, &tc, json.RejectUnknownMembers(true)); err != nil {
		return tc, err
	}
	if (tc.CLI == nil) == (tc.MCP == nil) {
		return tc, errors.New(`want either "cli" or "mcp"`)
	}
	if tc.MCP != nil && tc.MCP.ListTools == (tc.MCP.Tool != "") {
		return tc, errors.New(`want either "tool" or "list_tools" in "mcp"`)
	}
	if tc.MCP != nil && tc.MCP.Error == "" && tc.Schema == "" && len(tc.Equals) == 0 && len(tc.Absent) == 0 {
		return tc, errors.New(`want "schema", "equals", "absent" or "error" with "mcp"`)
	}
	if tc.MCP != nil && tc.MCP.Error != "" && (tc.MCP.ListTools || tc.Schema != "" || len(tc.Equals) != 0) {
		return tc, errors.New(`want "error" only with "tool", and without "schema" and "equals"`)
	}
	if tc.CLI != nil && tc.CLI.JSON && tc.CLI.Text {
		return tc, errors.New(`want either "json" or "text" in "cli"`)
	}
	if tc.CLI != nil && !tc.CLI.Text && len(tc.CLI.Contains) != 0 {
		return tc, errors.New(`want "contains" only with "text"`)
	}
	if tc.CLI != nil && tc.CLI.Text && (tc.Schema != "" || len(tc.Equals) != 0) {
		return tc, errors.New(`want "text" without "schema" and "equals"`)
	}
	if security && len(tc.Absent) == 0 {
		return tc, errors.New(`want "absent" in a security case`)
	}
	for pointer := range tc.Equals {
		if !pointer.IsValid() {
			return tc, fmt.Errorf("%q is not a JSON pointer", pointer)
		}
	}
	return tc, nil
}

// check compares an answer with the schema and the expectations of the case.
func (tc contractCase) check(got answer) error {
	var problems []error
	if tc.Schema != "" || len(tc.Equals) != 0 {
		var document any
		if err := json.Unmarshal(got.document, &document); err != nil {
			return fmt.Errorf("the answer is not JSON: %w", err)
		}
		if tc.Schema != "" {
			problems = append(problems, checkSchema(tc.Schema, document))
			problems = append(problems, checkCitations(document))
		}
		for pointer, want := range tc.Equals {
			value, err := lookup(document, pointer)
			if err != nil {
				problems = append(problems, err)
			} else if !reflect.DeepEqual(value, want) {
				problems = append(problems, fmt.Errorf("%s = %v, want %v", pointer, value, want))
			}
		}
	}
	for _, text := range tc.Absent {
		if slices.ContainsFunc(got.received, func(raw []byte) bool { return holds(raw, text) }) {
			problems = append(problems, fmt.Errorf("the answer holds %q", text))
		}
	}
	if err := errors.Join(problems...); err != nil {
		return fmt.Errorf("%w\nanswer: %s", err, bytes.Join(got.received, []byte("\n")))
	}
	return nil
}

// checkBoth compares two answers to one query. Each must also be right on its own, because a leak can be outside the JSON.
func (tc contractCase) checkBoth(fromMCP, fromCLI answer) error {
	var problems []error
	if err := tc.check(fromMCP); err != nil {
		problems = append(problems, fmt.Errorf("MCP: %w", err))
	}
	if err := tc.check(fromCLI); err != nil {
		problems = append(problems, fmt.Errorf("command line: %w", err))
	}
	if tc.MCP != nil && tc.MCP.Error != "" {
		return errors.Join(problems...) // The two write an error in different ways.
	}
	if err := equalJSON(fromMCP.document, fromCLI.document); err != nil {
		problems = append(problems, fmt.Errorf("compare MCP with the command line: %w", err))
	}
	return errors.Join(problems...)
}

func checkSchema(name string, document any) error {
	data, err := os.ReadFile(filepath.Join("schema", name+".schema.json"))
	if err != nil {
		return err
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(data, &schema); err != nil {
		return fmt.Errorf("schema %s: %w", name, err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return fmt.Errorf("schema %s: %w", name, err)
	}
	return resolved.Validate(document)
}

// checkCitations refuses what the pattern in the schema cannot express in all regular expression dialects.
func checkCitations(document any) error {
	pointers := []jsontext.Pointer{"/citation"} // of a document answer
	if results, err := lookup(document, "/results"); err == nil {
		list, _ := results.([]any)
		for i := range list {
			pointers = append(pointers, jsontext.Pointer(fmt.Sprintf("/results/%d/citation", i)))
		}
	}
	for _, pointer := range pointers {
		value, err := lookup(document, pointer)
		if err != nil {
			continue // The schema reports a missing field.
		}
		citation, _ := value.(string)
		_, target, _ := strings.Cut(citation, ":")
		path, section, _ := strings.Cut(target, "#")
		if path == "." || !fs.ValidPath(path) {
			return fmt.Errorf("%q: the path is not a clean relative path", citation)
		}
		if strings.ContainsFunc(section, func(r rune) bool {
			return r != '-' && !unicode.IsLetter(r) && !unicode.IsDigit(r) || r != unicode.ToLower(r)
		}) {
			return fmt.Errorf("%q: the section holds more than lower-case letters, digits and -", citation)
		}
	}
	return nil
}

func equalJSON(a, b []byte) error {
	var values [2]any
	for i, data := range [][]byte{a, b} {
		if err := json.Unmarshal(data, &values[i]); err != nil {
			return err
		}
	}
	if !reflect.DeepEqual(values[0], values[1]) {
		return fmt.Errorf("the answers differ\n%s\n%s", a, b)
	}
	return nil
}

func lookup(value any, pointer jsontext.Pointer) (any, error) {
	for token := range pointer.Tokens() {
		found := false
		switch parent := value.(type) {
		case map[string]any:
			value, found = parent[token]
		case []any:
			index, err := strconv.Atoi(token)
			if err == nil && index >= 0 && index < len(parent) {
				value, found = parent[index], true
			}
		}
		if !found {
			return nil, fmt.Errorf("%s does not exist", pointer)
		}
	}
	return value, nil
}

// holds ignores case. JSON can write a character as an escape such as \u002e, so holds also searches the decoded form.
func holds(raw []byte, text string) bool {
	text = strings.ToLower(text)
	if strings.Contains(strings.ToLower(string(raw)), text) {
		return true
	}
	decoded := jsontext.Value(bytes.Clone(raw))
	return decoded.Canonicalize() == nil && strings.Contains(strings.ToLower(string(decoded)), text)
}

func TestCheckRefusesChangedAnswers(t *testing.T) {
	const recorded = `{
		"query": "rozkład awaryjny",
		"index_incomplete": false,
		"results": [{
			"doc_id": "runbook.rozklad-awaryjny",
			"citation": "handbook@0123456789abcdef0123456789abcdef01234567:runbooks/rozklad-awaryjny.md#kiedy-zmieniamy-rozkład",
			"hierarchy": ["Rozkład awaryjny", "Kiedy zmieniamy rozkład"],
			"display_text": "Decyzję podejmuje dyspozytor dyżurny.",
			"exact_id_match": false,
			"confidence": "high",
			"security_flags": []
		}]
	}`
	tc := contractCase{Schema: "search"}
	validate := func(t *testing.T, change func(top, result map[string]any)) error {
		t.Helper()
		top, result := decodeSearch(t, []byte(recorded))
		change(top, result)
		document, err := json.Marshal(top)
		if err != nil {
			t.Fatal(err)
		}
		return tc.check(answer{document: document})
	}

	results := func(count int) func(top, result map[string]any) {
		return func(top, result map[string]any) { top["results"] = slices.Repeat([]any{result}, count) }
	}
	valid := []struct {
		name   string
		change func(top, result map[string]any)
	}{
		{"recorded", func(_, _ map[string]any) {}},
		{"five results", results(5)},
		{"longest text", func(_, r map[string]any) { r["display_text"] = strings.Repeat("ż", 400) }},
		{"all flags", func(_, r map[string]any) { r["security_flags"] = []any{"scan_flagged", "html_sanitized"} }},
		{"medium confidence", func(_, r map[string]any) { r["confidence"] = "medium" }},
		{"path with a space", func(_, r map[string]any) { r["citation"] = "vault:notes/new pier.md#pier-2" }},
		{"Polish section", func(_, r map[string]any) { r["citation"] = "vault:notes/łódź.md#łódź-2" }},
	}
	for _, v := range valid {
		t.Run("valid "+v.name, func(t *testing.T) {
			if err := validate(t, v.change); err != nil {
				t.Errorf("check() = %v, want nil", err)
			}
		})
	}

	top, result := decodeSearch(t, []byte(recorded))
	if len(top) != 3 || len(result) != 7 {
		t.Fatalf("the recorded answer has %d and %d fields, want 3 and 7", len(top), len(result))
	}
	for level, fields := range [][]string{slices.Sorted(maps.Keys(top)), slices.Sorted(maps.Keys(result))} {
		for _, field := range fields {
			object := func(top, result map[string]any) map[string]any { return []map[string]any{top, result}[level] }
			refused(t, "removed "+field, func() error {
				return validate(t, func(top, result map[string]any) { delete(object(top, result), field) })
			})
			refused(t, "renamed "+field, func() error {
				return validate(t, func(top, result map[string]any) {
					o := object(top, result)
					o[field+"_renamed"] = o[field]
					delete(o, field)
				})
			})
		}
	}

	refused(t, "six results", func() error { return validate(t, results(6)) })
	const commit = "0123456789abcdef0123456789abcdef01234567"
	broken := []struct {
		field string // a field of the first result, or of the answer after "/"
		value any
	}{
		{"/query", 7}, {"/index_incomplete", "no"}, {"/results", nil}, {"/results", []any{"text"}}, {"/extra", 1},
		{"extra", 1},
		{"doc_id", ""}, {"doc_id", nil},
		{"citation", 7}, {"citation", ""}, {"citation", "handbook"}, {"citation", "handbook:"}, {"citation", "vault:/guides/a.md"},
		{"citation", "handbook@0123456:guides/a.md"}, {"citation", "handbook@" + strings.ToUpper(commit) + ":guides/a.md"},
		{"citation", "handbook@" + commit + "0:guides/a.md"}, {"citation", "vault:guides\\a.md"},
		{"citation", "vault:a.md#"}, {"citation", "vault:a.md#Pier"}, {"citation", "vault:a.md#-pier"},
		{"citation", "vault:a.md#pier-"}, {"citation", "vault:a.md#two words"}, {"citation", "vault:a.md#a#b"},
		{"citation", "vault:a.md#Łódź"}, {"citation", "vault:a.md#a\u2014b"}, {"citation", "vault:a.md#a\u00a0b"},
		{"citation", "vault:."}, {"citation", "vault:.#pier"}, {"citation", "vault:../a.md"}, {"citation", "vault:a/../b.md"},
		{"hierarchy", nil}, {"hierarchy", "Pier"}, {"hierarchy", []any{nil}},
		{"display_text", 7}, {"display_text", ""}, {"display_text", strings.Repeat("ż", 401)},
		{"score", 1.5},
		{"exact_id_match", "yes"},
		{"confidence", "certain"},
		{"security_flags", nil}, {"security_flags", []any{"unknown"}},
		{"security_flags", []any{"scan_flagged", "scan_flagged"}},
	}
	for _, b := range broken {
		refused(t, fmt.Sprintf("%s is %.60v", b.field, b.value), func() error {
			return validate(t, func(top, result map[string]any) {
				if field, ok := strings.CutPrefix(b.field, "/"); ok {
					top[field] = b.value
				} else {
					result[b.field] = b.value
				}
			})
		})
	}
}

func TestCheckRefusesChangedDocuments(t *testing.T) {
	const fields = `"doc_id": "a", "title": "", "index_incomplete": false, "security_flags": []`
	const outline = `{` + fields + `, "citation": "vault:a.md", "mode": "outline", "truncated": false,
		"outline": [{"level": 1, "title": "", "locator": "pier", "chars": 9}]}`
	const section = `{` + fields + `, "citation": "vault:a.md#pier", "mode": "section", "truncated": true, "text": "a", "next_offset": 1}`
	const summary = `{` + fields + `, "citation": "vault:a.md", "mode": "summary", "truncated": true, "text": "a"}`
	validate := func(recorded string, changes map[string]any) error {
		var document map[string]any
		if err := json.Unmarshal([]byte(recorded), &document); err != nil {
			t.Fatal(err)
		}
		for field, value := range changes {
			if delete(document, field); value != nil {
				document[field] = value
			}
		}
		changed, err := json.Marshal(document)
		if err != nil {
			t.Fatal(err)
		}
		return contractCase{Schema: "document"}.check(answer{document: changed})
	}
	for _, recorded := range []string{outline, section, summary} {
		if err := validate(recorded, nil); err != nil {
			t.Errorf("check() = %v, want nil", err)
		}
		for _, field := range []string{"doc_id", "citation", "title", "mode", "index_incomplete", "security_flags", "truncated"} {
			refused(t, "removed "+field, func() error { return validate(recorded, map[string]any{field: nil}) })
		}
	}
	for _, tt := range []struct {
		name, recorded string
		changes        map[string]any
	}{
		{"unknown field", outline, map[string]any{"extra": 1}},
		{"no outline", outline, map[string]any{"outline": nil}},
		{"preamble of no characters", outline, map[string]any{"preamble_chars": 0}},
		{"preamble outside the outline", section, map[string]any{"preamble_chars": 1}},
		{"outline and text", outline, map[string]any{"text": "a"}},
		{"heading without a locator", outline, map[string]any{"outline": []any{map[string]any{"level": 1, "title": "", "chars": 9}}}},
		{"no text", section, map[string]any{"text": nil}},
		{"section and outline", section, map[string]any{"outline": []any{}}},
		{"section without a name", section, map[string]any{"citation": "vault:a.md"}},
		{"path that is not clean", section, map[string]any{"citation": "vault:../a.md#pier"}},
		{"truncated without the next offset", section, map[string]any{"next_offset": nil}},
		{"next offset at the end", section, map[string]any{"truncated": false}},
		{"next offset of a summary", summary, map[string]any{"next_offset": 1}},
		{"long summary", summary, map[string]any{"text": strings.Repeat("ż", 601)}},
	} {
		refused(t, tt.name, func() error { return validate(tt.recorded, tt.changes) })
	}
}

func TestOnCommandLine(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		call mcpCall
		want cliCall
	}{
		{mcpCall{Tool: searchTool, Arguments: map[string]any{"query": "a"}}, cliCall{Args: []string{"search", "--json", "--", "a"}, JSON: true}},
		{mcpCall{Tool: readTool, Arguments: map[string]any{"document": "a", "section": "b", "offset": 12000000.0}, Error: "gone"},
			cliCall{Args: []string{"get", "--json", "--offset=12000000", "--section=b", "--", "a"}, ExitCode: 1}},
		{mcpCall{Tool: readTool, Arguments: map[string]any{"document": "a"}, Error: "gone", ExitCode: 2},
			cliCall{Args: []string{"get", "--json", "--", "a"}, ExitCode: 2}},
		{mcpCall{Tool: listTool}, cliCall{Args: []string{"collections", "--json"}, JSON: true}},
		{mcpCall{Tool: statusTool}, cliCall{Args: []string{"status", "--json"}, JSON: true}},
	} {
		if got, err := tt.call.onCommandLine(); err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("onCommandLine() = %+v, %v, want %+v", got, err, tt.want)
		}
	}
	refused(t, "no document", func() error {
		_, err := mcpCall{Tool: readTool, Arguments: map[string]any{"query": "a"}}.onCommandLine()
		return err
	})
}

func TestAsText(t *testing.T) {
	t.Parallel()
	args := []string{"search", "--json", "--", "--json"}
	for _, tt := range []struct{ call, want cliCall }{
		{cliCall{Args: args, JSON: true}, cliCall{Args: []string{"search", "--", "--json"}, Text: true}},
		{cliCall{Args: args, ExitCode: 1}, cliCall{Args: []string{"search", "--", "--json"}, ExitCode: 1}},
	} {
		if got := tt.call.asText(); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("asText() = %+v, want %+v", got, tt.want)
		}
	}
	if args[1] != "--json" {
		t.Errorf("asText() changed the arguments of the call: %q", args)
	}
}

func TestCheckText(t *testing.T) {
	t.Parallel()
	call := cliCall{Text: true, Contains: []string{"results: "}}
	if _, err := call.answer(0, []byte("\tPier\nresults: 1\n"), nil); err != nil {
		t.Errorf("answer() = %v, want nil", err)
	}
	for name, stdout := range map[string]string{
		"escape sequence":     "results: 1\x1b[2J\n",
		"bidirectional mark":  "results: 1\u202e\n",
		"line separator":      "results: 1\u2028\n",
		"not UTF-8":           "results: 1\xff\n",
		"JSON":                `{"a": "results: "}` + "\n",
		"empty":               "",
		"no line end at last": "results: 1",
		"missing text":        "result: 1\n",
	} {
		refused(t, name, func() error {
			_, err := call.answer(0, []byte(stdout), nil)
			return err
		})
	}
}

// The report of doctor and of index names hidden documents for the operator, and
// every case refuses those names. So these two commands cannot be cases.
func TestOperatorCommands(t *testing.T) {
	program := programUnderTest(t)
	program.indexCorpus(t)
	check := func(call cliCall) answer {
		t.Helper()
		got, err := program.callCLI(t.Context(), call)
		if err != nil {
			t.Errorf("%q: %v", call.Args, err)
		}
		return got
	}

	// 12 documents of handbook, 5 of vault and 1 of pages are visible. The 2 unreadable ones are skipped.
	check(cliCall{Args: []string{"index"}, Text: true, Contains: []string{"\ndocuments: 18\n", "\nskipped: 2\n"}})
	check(cliCall{Args: []string{"index", "extra"}, ExitCode: 2})
	check(cliCall{Args: []string{"doctor", "extra"}, ExitCode: 2})
	doctor := func(status string, exitCode int) {
		t.Helper()
		message := "lorecite: the status of doctor is " + status + "\n"
		got := check(cliCall{Args: []string{"doctor", "--json"}, ExitCode: exitCode, JSON: true, Stderr: message})
		if err := (contractCase{Schema: "doctor", Equals: map[jsontext.Pointer]any{"/status": status}}).check(got); err != nil {
			t.Error(err)
		}
		check(cliCall{Args: []string{"doctor"}, ExitCode: exitCode, Text: true, Stderr: message, Contains: []string{"\nstatus: " + status + "\n"}})
	}
	doctor("warning", 3) // for the skipped documents

	if err := os.Remove(filepath.Join(program.dir, "index.db")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"search", "ADR-0007"}, {"get", "decision.signal-relay"}, {"collections"}, {"status"}} {
		check(cliCall{Args: args, ExitCode: 1})
		check(cliCall{Args: slices.Insert(args, 1, "--json"), ExitCode: 1})
	}
	doctor("failure", 1)
}

func TestCheckRefusesChangedLists(t *testing.T) {
	const list = `{"index_incomplete": true, "collections": [{"name": "vault", "documents": 1}]}`
	const status = `{"index_incomplete": true, "built_at": "2026-01-02T03:04:05Z"}`
	const report = `{"status": "failure", "incomplete": false, "documents": 1, "unchecked": 0, "findings": [` +
		`{"rule": "link-target", "source": "vault", "path": "a.md", "file": "vault/a.md", "line": 1, "subject": "b.md", "message": "none"}]}`
	const compared = `{"status": "pass", "incomplete": false, "documents": 1, "unchecked": 0, "known": 0, "fixed": [` +
		`{"rule": "link-target", "source": "vault", "path": "a.md", "subject": "b.md", "count": 1}], "not_found": 0, "findings": []}`
	check := func(schema, document string) error {
		return contractCase{Schema: schema}.check(answer{document: []byte(document)})
	}
	if err := errors.Join(check("collections", list), check("collections", `{"index_incomplete": false, "collections": []}`), check("status", status), check("check", report), check("check", compared)); err != nil {
		t.Errorf("check() = %v, want nil", err)
	}
	for _, tt := range []struct{ schema, recorded, old, changed string }{
		{"collections", list, `"documents": 1`, `"documents": 0`},
		{"collections", list, `"documents": 1`, `"documents": 1, "hidden": 2`},
		{"collections", list, `, "documents": 1`, ``},
		{"collections", list, `"vault"`, `"vault/a.md"`},
		{"collections", list, `[{"name": "vault", "documents": 1}]`, `null`},
		{"collections", list, `"index_incomplete": true, `, ``},
		{"collections", list, `"index_incomplete": true`, `"index_incomplete": true, "skipped": 2`},
		{"status", status, `true`, `true, "skipped": 2`},
		{"status", status, `"index_incomplete": true, `, ``},
		{"status", status, `, "built_at": "2026-01-02T03:04:05Z"`, ``},
		{"status", status, `05Z`, `05+01:00`},
		{"status", status, `05Z`, `05.123Z`},
		{"check", report, `"failure"`, `"warning"`},
		{"check", report, `"unchecked": 0, `, ``},
		{"check", report, `"unchecked": 0`, `"unchecked": 0, "hidden": 2`},
		{"check", report, `"link-target"`, `"link"`},
		{"check", report, `"line": 1`, `"line": 0`},
		{"check", report, `, "message": "none"`, ``},
		{"check", report, `"message": "none"`, `"message": "none", "title": "A"`},
		{"check", report, `"vault/a.md"`, `"/vault/a.md"`},
		{"check", report, `"vault/a.md"`, `"../vault/a.md"`},
		{"check", compared, `"known": 0, `, ``},
		{"check", compared, `"not_found": 0, `, ``},
		{"check", compared, `"not_found": 0`, `"not_found": -1`},
		{"check", compared, `"known": 0`, `"known": -1`},
		{"check", compared, `[{"rule": "link-target", "source": "vault", "path": "a.md", "subject": "b.md", "count": 1}]`, `null`},
		{"check", compared, `, "count": 1`, ``},
		{"check", compared, `"count": 1`, `"count": 0`},
		{"check", compared, `"count": 1`, `"count": 1, "line": 1`},
		{"check", compared, `"b.md"`, `"` + strings.Repeat("b", 1001) + `"`},
	} {
		refused(t, tt.schema+" with "+tt.changed, func() error {
			return check(tt.schema, strings.Replace(tt.recorded, tt.old, tt.changed, 1))
		})
	}
}

func TestCheckRefusesUnexpectedAnswers(t *testing.T) {
	const document = `{"results": [{"doc_id": "a", "path": "secret\u002emd"}]}`
	tests := []struct {
		name string
		tc   contractCase
	}{
		{"other value", contractCase{Equals: map[jsontext.Pointer]any{"/results/0/doc_id": "b"}}},
		{"no such field", contractCase{Equals: map[jsontext.Pointer]any{"/results/0/title": nil}}},
		{"no such element", contractCase{Equals: map[jsontext.Pointer]any{"/results/1": nil}}},
		{"not empty", contractCase{Equals: map[jsontext.Pointer]any{"/results": []any{}}}},
		{"text in another case", contractCase{Absent: []string{"DOC_ID"}}},
		{"escaped text", contractCase{Absent: []string{"secret.md"}}},
		{"unknown schema", contractCase{Schema: "none"}},
	}
	for _, tt := range tests {
		refused(t, tt.name, func() error {
			return tt.tc.check(answer{document: []byte(document), received: [][]byte{[]byte(document)}})
		})
	}

	good := contractCase{Equals: map[jsontext.Pointer]any{"/results/0/doc_id": "a"}, Absent: []string{"public.md"}}
	if err := good.check(answer{document: []byte(document), received: [][]byte{[]byte(document)}}); err != nil {
		t.Errorf("check() = %v, want nil", err)
	}
	refused(t, "null instead of an empty list", func() error {
		tc := contractCase{Equals: map[jsontext.Pointer]any{"/results": []any{}}}
		return tc.check(answer{document: []byte(`{"results": null}`)})
	})
}

func TestCheckBoth(t *testing.T) {
	t.Parallel()
	const document = `{"query": "a", "results": []}`
	tc := contractCase{Equals: map[jsontext.Pointer]any{"/query": "a"}, Absent: []string{"secret.md"}}
	received := func(document string, texts ...string) answer {
		got := answer{document: []byte(document), received: [][]byte{[]byte(document)}}
		for _, text := range texts {
			got.received = append(got.received, []byte(text))
		}
		return got
	}
	clean := received(document)
	if err := tc.checkBoth(clean, clean); err != nil {
		t.Errorf("checkBoth() = %v, want nil", err)
	}
	for _, tt := range []struct {
		name             string
		fromMCP, fromCLI answer
	}{
		{"text only in a message of the server", received(document, "secret.md"), clean},
		{"text only on stderr", clean, received(document, "secret.md")},
		{"both wrong in the same way", received(`{"query": "", "results": []}`), received(`{"query": "", "results": []}`)},
		{"different answers", clean, received(`{"query": "a", "results": [1]}`)},
	} {
		refused(t, tt.name, func() error { return tc.checkBoth(tt.fromMCP, tt.fromCLI) })
	}
}

func TestEqualJSON(t *testing.T) {
	t.Parallel()
	if err := equalJSON([]byte(`{"a": 1, "b": []}`), []byte(`{"b":[],"a":1}`)); err != nil {
		t.Errorf("equalJSON() = %v, want nil", err)
	}
	refused(t, "other value", func() error { return equalJSON([]byte(`{"a": []}`), []byte(`{"a": null}`)) })
}

// The security cases depend on this: a text must be found wherever the server puts it.
func TestMCPCall(t *testing.T) {
	t.Parallel()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	for name, handler := range map[string]mcp.ToolHandler{
		"clean": func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{StructuredContent: map[string]any{}}, nil
		},
		"error": func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{StructuredContent: map[string]any{}, IsError: true}, nil
		},
		"message": func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "not found"}}}, nil
		},
		"unstructured": func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{}, nil
		},
		"text": func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				StructuredContent: map[string]any{},
				Content:           []mcp.Content{&mcp.TextContent{Text: `{"path": "secret\u002emd"}`}},
			}, nil
		},
		"notification": func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			err := req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{ProgressToken: 1, Message: "secret.md"})
			return &mcp.CallToolResult{StructuredContent: map[string]any{}}, err
		},
	} {
		server.AddTool(&mcp.Tool{Name: name, InputSchema: map[string]any{"type": "object"}}, handler)
	}

	ctx, cancel := context.WithTimeout(t.Context(), cliLimit)
	defer cancel()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close() // The client closes the connection first, so an error here says nothing.
	client, err := connect(ctx, clientSide)
	if err != nil {
		t.Fatal(err)
	}
	defer client.session.Close() // finish reports the error.

	for _, tool := range []string{"error", "unstructured"} {
		refused(t, tool, func() error {
			_, err := client.call(ctx, mcpCall{Tool: tool})
			return err
		})
	}
	for _, call := range []mcpCall{{Tool: "clean", Error: "not found"}, {Tool: "error", Error: "not found"}, {Tool: "message", Error: "found"}} {
		refused(t, call.Tool+" instead of "+call.Error, func() error {
			_, err := client.call(ctx, call)
			return err
		})
	}
	if got, err := client.call(ctx, mcpCall{Tool: "message", Error: "not found"}); err != nil || got.document != nil || len(got.received) == 0 {
		t.Errorf("expected error: %+v, %v", got, err)
	}
	// "clean" is last: it must not see the messages of the calls before it.
	for _, tool := range []string{"text", "notification", "clean"} {
		t.Run(tool, func(t *testing.T) {
			got, err := client.call(ctx, mcpCall{Tool: tool})
			if err != nil {
				t.Fatal(err)
			}
			err = contractCase{Absent: []string{"secret.md"}}.check(got)
			if (err == nil) != (tool == "clean") {
				t.Errorf("check() = %v for %s", err, bytes.Join(got.received, nil))
			}
		})
	}

	err = serverSession.NotifyProgress(ctx, &mcp.ProgressNotificationParams{ProgressToken: 1, Message: "secret.md"})
	if err != nil {
		t.Fatal(err)
	}
	err = client.finish(ctx, mcpCall{Tool: "clean"}, []string{"secret.md"})
	if err == nil || !strings.Contains(err.Error(), `holds "secret.md"`) {
		t.Errorf("finish() = %v, want an error for the message after the last answer", err)
	}
}

func TestCLIAnswer(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		call           cliCall
		exitCode       int
		stdout, stderr string
		ok             bool
	}{
		{name: "JSON", call: cliCall{JSON: true}, stdout: "{}\n", ok: true},
		{name: "usage error", call: cliCall{ExitCode: 2}, exitCode: 2, stderr: "usage", ok: true},
		{name: "other exit code", call: cliCall{JSON: true}, exitCode: 1, stdout: "{}", stderr: "failed"},
		{name: "text instead of JSON", call: cliCall{JSON: true}, stdout: "no result"},
		{name: "two JSON values", call: cliCall{JSON: true}, stdout: "{}\n{}"},
		{name: "error without a message", call: cliCall{ExitCode: 2}, exitCode: 2},
		{name: "expected message", call: cliCall{ExitCode: 1, Stderr: "gone\n"}, exitCode: 1, stderr: "gone\n", ok: true},
		{name: "other message", call: cliCall{ExitCode: 1, Stderr: "gone\n"}, exitCode: 1, stderr: "hidden\n"},
		{name: "error on stdout", call: cliCall{ExitCode: 2}, exitCode: 2, stdout: "usage", stderr: "usage"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.call.answer(tt.exitCode, []byte(tt.stdout), []byte(tt.stderr))
			if (err == nil) != tt.ok {
				t.Errorf("answer() error = %v, want success %t", err, tt.ok)
			}
		})
	}
	for _, output := range [][2]string{{`{"path": "secret.md"}`, ""}, {"{}", "secret.md"}} {
		got, err := cliCall{JSON: true}.answer(0, []byte(output[0]), []byte(output[1]))
		if err != nil {
			t.Fatal(err)
		}
		refused(t, fmt.Sprintf("absent text in %q", output), func() error {
			return contractCase{Absent: []string{"secret.md"}}.check(got)
		})
	}
}

func TestParseCaseRefuses(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, data string }{ // Each has "absent", so that a missing expectation is not the reason.
		{"unknown key", `{"name": "a", "cli": {"args": []}, "absent": ["x"], "equal": {}}`},
		{"unknown key in a call", `{"name": "a", "cli": {"args": [], "stdin": ""}, "absent": ["x"]}`},
		{"no call", `{"name": "a", "absent": ["x"]}`},
		{"two calls", `{"name": "a", "cli": {"args": []}, "mcp": {"tool": "t"}, "absent": ["x"]}`},
		{"no tool", `{"name": "a", "mcp": {}, "absent": ["x"]}`},
		{"tool and list", `{"name": "a", "mcp": {"tool": "t", "list_tools": true}, "absent": ["x"]}`},
		{"error and equals", `{"name": "a", "mcp": {"tool": "t", "error": "e"}, "equals": {"/a": 1}, "absent": ["x"]}`},
		{"no pointer", `{"name": "a", "mcp": {"tool": "t"}, "equals": {"results": 1}, "absent": ["x"]}`},
		{"JSON and text", `{"name": "a", "cli": {"args": [], "json": true, "text": true}, "absent": ["x"]}`},
		{"contains without text", `{"name": "a", "cli": {"args": [], "contains": ["a"]}, "absent": ["x"]}`},
		{"text and schema", `{"name": "a", "cli": {"args": [], "text": true}, "schema": "search", "absent": ["x"]}`},
		{"text and equals", `{"name": "a", "cli": {"args": [], "text": true}, "equals": {"/a": 1}, "absent": ["x"]}`},
	}
	for _, tt := range tests {
		refused(t, tt.name, func() error {
			_, err := parseCase([]byte(tt.data), true)
			return err
		})
	}

	refused(t, "no expectation for MCP", func() error {
		_, err := parseCase([]byte(`{"name": "a", "mcp": {"tool": "t"}, "equals": {}}`), false)
		return err
	})
	const withoutAbsent = `{"name": "a", "mcp": {"tool": "t"}, "schema": "search"}`
	refused(t, "no absent in a security case", func() error {
		_, err := parseCase([]byte(withoutAbsent), true)
		return err
	})
	if _, err := parseCase([]byte(withoutAbsent), false); err != nil {
		t.Errorf("parseCase() = %v, want nil", err)
	}
}

func TestFromRepositoryRoot(t *testing.T) {
	t.Parallel()
	path, err := fromRepositoryRoot("./go.mod")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil || !filepath.IsAbs(path) {
		t.Errorf("fromRepositoryRoot() = %q, want the absolute path of go.mod: %v", path, err)
	}
	// A script with an unset variable must not test the build of this checkout by accident.
	refused(t, "empty path", func() error {
		_, err := fromRepositoryRoot("")
		return err
	})
}

// The runner judges a program from the outside, so it must not share code with the product.
func TestRunnerImportsNoProductCode(t *testing.T) {
	t.Parallel()
	const module = "github.com/mikomiel/lorecite"
	file, err := parser.ParseFile(token.NewFileSet(), "contract_test.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Imports) == 0 {
		t.Error("no imports found")
	}
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			t.Fatal(err)
		}
		if path == module || strings.HasPrefix(path, module+"/") {
			t.Errorf("the runner imports %s", path)
		}
	}
}

func refused(t *testing.T, name string, check func() error) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		if err := check(); err == nil {
			t.Error("got no error")
		}
	})
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// decodeSearch returns a search answer and its first result, both open for changes.
func decodeSearch(t *testing.T, data []byte) (top, result map[string]any) {
	t.Helper()
	if err := json.Unmarshal(data, &top); err != nil {
		t.Fatal(err)
	}
	first, err := lookup(top, "/results/0")
	if err != nil {
		t.Fatal(err)
	}
	result, ok := first.(map[string]any)
	if !ok {
		t.Fatal("the result is not an object")
	}
	return top, result
}
