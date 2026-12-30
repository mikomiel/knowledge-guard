package source

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/mikomiel/knowledge-guard/internal/config"
)

func readGit(ctx context.Context, s config.Source) (string, iter.Seq2[File, error], error) {
	dir, err := config.RealPath(s.Path)
	if err != nil {
		return "", nil, err
	}
	place, err := gitLine(ctx, dir, "rev-parse", "--is-inside-work-tree", "--show-prefix")
	if errors.Is(err, exec.ErrNotFound) {
		return "", nil, errors.New("the program git is missing: a source with git: true needs it")
	}
	if err != nil {
		return "", nil, fmt.Errorf("open the Git repository: %w", err)
	}
	// The prefix is empty at the top of the work tree, else it ends with a
	// slash. Outside a work tree it is empty too, which would mean every file.
	prefix, inside := strings.CutPrefix(place, "true\n")
	if !inside {
		return "", nil, errors.New("the directory is not in a Git work tree")
	}
	commit, err := gitLine(ctx, dir, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", nil, fmt.Errorf("the Git repository has no commit: %w", err)
	}
	if len(commit) != 40 {
		return "", nil, errors.New("the Git repository uses SHA-256 object names, which a citation cannot hold")
	}
	tree, err := gitLine(ctx, dir, "rev-parse", "--verify", commit+":"+strings.TrimSuffix(prefix, "/"))
	if err != nil {
		return "", nil, fmt.Errorf("the directory is not in the commit %s: %w", commit, err)
	}
	// For a submodule, the name stands for a commit of another repository.
	if kind, err := gitLine(ctx, dir, "cat-file", "-t", tree); err != nil {
		return "", nil, fmt.Errorf("read the directory in the commit %s: %w", commit, err)
	} else if kind != "tree" {
		return "", nil, fmt.Errorf("the path is no directory in the commit %s, but a %s", commit, kind)
	}
	return commit, func(yield func(File, error) bool) {
		if err := readTree(ctx, s, dir, tree, yield); err != nil {
			yield(File{}, err)
		}
	}, nil
}

// readTree returns nil when yield wants no more files.
func readTree(ctx context.Context, s config.Source, dir, tree string, yield func(File, error) bool) error {
	names, err := startGit(ctx, dir, "ls-tree", "-r", "-z", "-l", "--full-tree", tree)
	if err != nil {
		return err
	}
	defer names.stop()
	objects, err := startGit(ctx, dir, "cat-file", "--batch")
	if err != nil {
		return err
	}
	defer objects.stop()

	for {
		// The output of ls-tree can still be in the buffer after a cancel.
		if err := ctx.Err(); err != nil {
			return err
		}
		entry, err := names.output.ReadString(0)
		if err == io.EOF && entry == "" {
			return names.wait()
		}
		if err != nil {
			return names.failed(err)
		}
		// MODE SP TYPE SP OBJECT SP+ SIZE TAB PATH NUL
		info, path, _ := strings.Cut(strings.TrimSuffix(entry, "\x00"), "\t")
		fields := strings.Fields(info)
		if len(fields) != 4 {
			return fmt.Errorf("git ls-tree: unknown output %q", entry)
		}
		// 100644 and 100755 are files, 120000 is a symbolic link, 160000 a submodule.
		if !strings.HasPrefix(fields[0], "100") || !config.IsDocument(path) || !s.Selects(path) {
			continue
		}
		file := File{Path: path, Problem: pathProblem(path)}
		if file.Problem == "" {
			if file.Text, file.Problem, err = objects.object(fields[2], fields[3]); err != nil {
				return err
			}
		}
		if !yield(file, nil) {
			return nil
		}
	}
}

type gitProcess struct {
	ctx    context.Context // of the caller, only to explain an error
	cancel context.CancelFunc
	cmd    *exec.Cmd
	input  io.WriteCloser
	output *bufio.Reader
	stderr bytes.Buffer
}

// The caller calls stop. It also ends a process that waits for input or output.
func startGit(ctx context.Context, dir string, args ...string) (*gitProcess, error) {
	processCtx, cancel := context.WithCancel(ctx)
	p := &gitProcess{ctx: ctx, cancel: cancel, cmd: gitCommand(processCtx, dir, args...)}
	p.cmd.Stderr = &p.stderr
	input, err := p.cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	output, err := p.cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	p.input, p.output = input, bufio.NewReader(output)
	if err := p.cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	return p, nil
}

func (p *gitProcess) stop() {
	p.cancel()
	// The process was killed or has ended before, so its result says nothing.
	_ = p.cmd.Wait()
}

func (p *gitProcess) wait() error {
	if err := p.cmd.Wait(); err != nil {
		return p.explain(err)
	}
	return nil
}

// failed ends the process, because its message is complete only then.
func (p *gitProcess) failed(err error) error {
	p.stop()
	return p.explain(err)
}

func (p *gitProcess) explain(err error) error {
	if p.ctx.Err() != nil {
		return p.ctx.Err()
	}
	return gitError(p.cmd.Args[1], err, p.stderr.Bytes())
}

// object reads one file. The size is that of ls-tree.
func (p *gitProcess) object(name, size string) (text []byte, problem string, err error) {
	const missing = "the object is not in the local repository"
	listed, err := strconv.ParseInt(size, 10, 64)
	if err != nil {
		return nil, missing, nil // ls-tree writes BAD.
	}
	if listed > maxSize {
		return nil, tooLarge, nil
	}
	if _, err := io.WriteString(p.input, name+"\n"); err != nil {
		return nil, "", p.failed(err)
	}
	reply, err := p.output.ReadString('\n')
	if err != nil {
		return nil, "", p.failed(err)
	}
	if reply == name+" missing\n" {
		return nil, missing, nil
	}
	if reply != fmt.Sprintf("%s blob %d\n", name, listed) {
		return nil, "", fmt.Errorf("git cat-file: unknown output %q", reply)
	}
	text = make([]byte, listed+1) // The reply ends with a newline.
	if _, err := io.ReadFull(p.output, text); err != nil {
		return nil, "", p.failed(err)
	}
	return text[:listed], "", nil
}

// gitLine returns the output without the newline at its end.
func gitLine(ctx context.Context, dir string, args ...string) (string, error) {
	output, err := gitCommand(ctx, dir, args...).Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return "", gitError(args[0], err, exit.Stderr)
	}
	return strings.TrimSuffix(string(output), "\n"), err
}

func gitError(command string, err error, stderr []byte) error {
	if message := bytes.TrimSpace(stderr); len(message) > 0 {
		return fmt.Errorf("git %s: %w: %s", command, err, message)
	}
	return fmt.Errorf("git %s: %w", command, err)
}

func gitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	// Inside a hook, GIT_DIR and others name another repository.
	for _, variable := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(variable), "GIT_") {
			cmd.Env = append(cmd.Env, variable)
		}
	}
	cmd.Env = append(cmd.Env,
		"LC_ALL=C",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
		// A partial clone would load a missing object from the network. Git
		// before 2.45 knows only the second variable.
		"GIT_NO_LAZY_FETCH=1",
		"GIT_ALLOW_PROTOCOL=none",
		// A replaced object is not what the commit in the citation holds.
		"GIT_NO_REPLACE_OBJECTS=1",
	)
	return cmd
}
