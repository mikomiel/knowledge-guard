//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type timeouts struct {
	index   time.Duration // one run of "index"
	start   time.Duration // start of "mcp" with initialisation and tools/list
	settle  time.Duration // wait for a stable RSS
	call    time.Duration // one search
	stop    time.Duration // exit of "mcp" after its input is closed
	rebuild time.Duration // all runs of "index" with the readers
}

// program is the program under test.
type program struct {
	path     string
	env      []string
	timeouts timeouts
}

// command gives the child its own process group, so that the end of ctx also
// ends the processes that the child started.
func (p program) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, p.path, args...)
	cmd.Env = p.env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return killGroup(cmd) }
	cmd.WaitDelay = time.Second
	return cmd
}

func killGroup(cmd *exec.Cmd) error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }

// run waits for the end of the program and returns its output.
func (p program) run(ctx context.Context, limit time.Duration, args ...string) (*exec.Cmd, string, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := p.command(ctx, args...)
	var output tail
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		return nil, "", err
	}
	err := cmd.Wait()
	// An error only says that the program left no child behind.
	_ = killGroup(cmd)
	if err != nil {
		return nil, "", fmt.Errorf("%w%s", errors.Join(ctx.Err(), err), output.suffix())
	}
	return cmd, output.String(), nil
}

type indexRun struct {
	Seconds   float64 `json:"seconds"`
	PeakBytes int64   `json:"peak_rss_bytes"`
}

func (p program) index(ctx context.Context, config string) (indexRun, error) {
	start := time.Now()
	cmd, _, err := p.run(ctx, p.timeouts.index, "--config", config, "index")
	if err != nil {
		return indexRun{}, fmt.Errorf("index: %w", err)
	}
	seconds := time.Since(start).Seconds()
	usage, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage)
	if !ok || usage.Maxrss <= 0 {
		return indexRun{}, errors.New("index: the system gave no maximum RSS")
	}
	return indexRun{Seconds: seconds, PeakBytes: usage.Maxrss * 1024}, nil
}

// server is a running "mcp" process with a client session.
type server struct {
	cmd     *exec.Cmd
	cancel  context.CancelFunc
	stdin   io.Closer
	stderr  *tail
	session *mcp.ClientSession
	program program
}

// start returns after the initialisation and tools/list. The caller calls stop.
func (p program) start(ctx context.Context, config string) (*server, error) {
	processCtx, cancel := context.WithCancel(ctx)
	s := &server{cancel: cancel, stderr: &tail{}, program: p}
	s.cmd = p.command(processCtx, "--config", config, "mcp")
	s.cmd.Stderr = s.stderr
	stdin, err := s.cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	s.stdin = stdin
	stdout, err := s.cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := s.cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("mcp: %w", err)
	}

	ctx, cancelStart := context.WithTimeout(ctx, p.timeouts.start)
	defer cancelStart()
	client := mcp.NewClient(&mcp.Implementation{Name: "knowledge-guard-measure", Version: "1"},
		&mcp.ClientOptions{Capabilities: &mcp.ClientCapabilities{}})
	s.session, err = client.Connect(ctx, &mcp.IOTransport{Reader: stdout, Writer: stdin}, nil)
	if err == nil {
		err = s.checkTool(ctx)
	}
	if err != nil {
		s.stop()
		return nil, fmt.Errorf("start of mcp: %w%s", err, s.stderr.suffix())
	}
	return s, nil
}

func (s *server) checkTool(ctx context.Context) error {
	tools, err := s.session.ListTools(ctx, nil)
	if err != nil {
		return err
	}
	for _, tool := range tools.Tools {
		if tool.Name == "search_knowledge" {
			return nil
		}
	}
	return errors.New("the server has no tool search_knowledge")
}

func (s *server) stop() {
	// The program sees the end of its input and exits. If not, it is killed.
	_ = s.stdin.Close()
	timer := time.AfterFunc(s.program.timeouts.stop, s.cancel)
	// The exit code after the last answer is not a part of any measurement.
	_ = s.cmd.Wait()
	timer.Stop()
	s.cancel()
	_ = killGroup(s.cmd)
	if s.session != nil {
		_ = s.session.Close()
	}
}

// search returns the reply and the time from the request to the decoded reply.
func (s *server) search(ctx context.Context, query string) (*mcp.CallToolResult, time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, s.program.timeouts.call)
	defer cancel()
	start := time.Now()
	reply, err := s.session.CallTool(ctx, &mcp.CallToolParams{
		Name: "search_knowledge", Arguments: map[string]string{"query": query}})
	took := time.Since(start)
	if err != nil {
		return nil, 0, fmt.Errorf("%w%s", err, s.stderr.suffix())
	}
	return reply, took, nil
}

// tail keeps the last bytes of an output.
type tail struct {
	mu   sync.Mutex
	data []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, p...)
	if extra := len(t.data) - 2000; extra > 0 {
		t.data = append([]byte(nil), t.data[extra:]...)
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.data))
}

func (t *tail) suffix() string {
	if s := t.String(); s != "" {
		return "; output: " + s
	}
	return ""
}
