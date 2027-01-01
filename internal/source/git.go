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
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mikomiel/lorecite/internal/config"
)

func readGit(ctx context.Context, s config.Source) (string, iter.Seq2[File, error], error) {
	dir, commit, tree, err := findTree(ctx, s, "HEAD")
	if err != nil {
		return "", nil, err
	}
	return commit, func(yield func(File, error) bool) {
		if err := readTree(ctx, s, dir, tree, yield); err != nil {
			yield(File{}, err)
		}
	}, nil
}

// findTree returns the real path of the source, the commit that revision names,
// and the object of the tree that the source has in this commit.
func findTree(ctx context.Context, s config.Source, revision string) (dir, commit, tree string, err error) {
	dir, err = config.RealPath(s.Path)
	if err != nil {
		return "", "", "", err
	}
	place, err := gitLine(ctx, dir, "rev-parse", "--is-inside-work-tree", "--show-prefix")
	if errors.Is(err, exec.ErrNotFound) {
		return "", "", "", errors.New("the program git is missing: a source with git: true needs it")
	}
	if err != nil {
		return "", "", "", fmt.Errorf("open the Git repository: %w", err)
	}
	// The prefix is empty at the top of the work tree, else it ends with a
	// slash. Outside a work tree it is empty too, which would mean every file.
	prefix, inside := strings.CutPrefix(place, "true\n")
	if !inside {
		return "", "", "", errors.New("the directory is not in a Git work tree")
	}
	commit, err = gitLine(ctx, dir, "rev-parse", "--verify", revision+"^{commit}")
	if err != nil {
		return "", "", "", fmt.Errorf("the Git repository has no commit %s: %w", revision, err)
	}
	if len(commit) != 40 {
		return "", "", "", errors.New("the Git repository uses SHA-256 object names, which a citation cannot hold")
	}
	tree, err = gitLine(ctx, dir, "rev-parse", "--verify", commit+":"+strings.TrimSuffix(prefix, "/"))
	if err != nil {
		return "", "", "", fmt.Errorf("the directory is not in the commit %s: %w", commit, err)
	}
	// For a submodule, the name stands for a commit of another repository.
	if kind, err := gitLine(ctx, dir, "cat-file", "-t", tree); err != nil {
		return "", "", "", fmt.Errorf("read the directory in the commit %s: %w", commit, err)
	} else if kind != "tree" {
		return "", "", "", fmt.Errorf("the path is no directory in the commit %s, but a %s", commit, kind)
	}
	return dir, commit, tree, nil
}

// Uncommitted counts the documents of a Git source that "git status" reports as
// changed, new or deleted since the last commit. It does not count a file that
// Git ignores. The number holds hidden documents, so it is for the operator only.
// With a warning of Git, the number and an error come together.
func Uncommitted(ctx context.Context, s config.Source) (int, error) {
	dir, changes, err := gitChanges(ctx, s)
	// A file that left the index but not the disk has two entries.
	changed := map[string]bool{}
	for _, c := range changes {
		if !config.IsDocument(c.path) || !s.Selects(c.path) {
			continue
		}
		file := c.file
		if c.untracked {
			info, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(c.path)))
			file = err == nil && info.Mode().IsRegular()
		}
		if file {
			changed[c.path] = true
		}
	}
	return len(changed), err
}

// HasChanges says if "git status" reports any change in a Git source, also of a link
// or of a file that is no document: a link can lead to it. It does not count a file
// that Git ignores or a submodule. With a warning of Git, true and an error can come
// together.
func HasChanges(ctx context.Context, s config.Source) (bool, error) {
	_, changes, err := gitChanges(ctx, s)
	return len(changes) > 0, err
}

// change is one entry of "git status". For an untracked one, file says nothing.
type change struct {
	path            string // from the root of the source
	file, untracked bool
}

// gitChanges also returns the directory of the source. With a warning of Git, the
// changes and an error come together.
func gitChanges(ctx context.Context, s config.Source) (string, []change, error) {
	dir, err := config.RealPath(s.Path)
	if err != nil {
		return "", nil, err
	}
	prefix, err := gitLine(ctx, dir, "rev-parse", "--show-prefix")
	if err != nil {
		return "", nil, err
	}
	// The paths start at the top of the work tree, also in a subdirectory.
	// A change of only the file mode leaves the text of the index as it is.
	cmd := gitCommand(ctx, dir, "-c", "core.fileMode=false",
		"status", "--porcelain=v2", "-z", "--no-renames", "--untracked-files=all", "--ignore-submodules=all", "--", ".")
	var warnings bytes.Buffer
	cmd.Stderr = &warnings
	status, err := cmd.Output()
	if err != nil {
		return "", nil, gitError("status", err, warnings.Bytes())
	}
	var changes []change
	for entry := range strings.SplitSeq(string(status), "\x00") {
		name, file := changedFile(entry)
		path, inside := strings.CutPrefix(name, prefix)
		if inside && path != "" {
			changes = append(changes, change{path, file, strings.HasPrefix(entry, "? ")})
		}
	}
	// Git can leave out a directory that it cannot read, and still exit with 0.
	if message := bytes.TrimSpace(warnings.Bytes()); len(message) > 0 {
		return dir, changes, fmt.Errorf("git status: %s", message)
	}
	return dir, changes, nil
}

// changedFile reads one entry of "git status --porcelain=v2 -z". It says if a file
// with content was changed, added or deleted. A change of a link or of only the
// mode is none, because the index has no links and no modes. For a new file, the
// entry has only the name.
func changedFile(entry string) (name string, changed bool) {
	kind, rest, _ := strings.Cut(entry, " ")
	switch kind {
	case "1": // XY SUBMODULE MODE-HEAD MODE-INDEX MODE-DISK HASH-HEAD HASH-INDEX PATH
		f := strings.SplitN(rest, " ", 8)
		if len(f) < 8 {
			return "", false
		}
		head, index, disk := isFile(f[2]), isFile(f[3]), isFile(f[4])
		staged := head != index || head && f[5] != f[6]
		return f[7], staged || index != disk || index && !strings.HasSuffix(f[0], ".")
	case "u": // a conflict: XY SUBMODULE, four modes, three hashes, PATH
		f := strings.SplitN(rest, " ", 10)
		if len(f) < 10 {
			return "", false
		}
		return f[9], slices.ContainsFunc(f[2:6], isFile)
	case "?":
		return rest, false
	}
	return "", false
}

// isFile says if a mode of Git is that of a file and not of a link or a submodule.
func isFile(mode string) bool { return strings.HasPrefix(mode, "100") }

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
	// The name of the subcommand follows "git -c NAME=VALUE".
	return gitError(p.cmd.Args[3], err, p.stderr.Bytes())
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

// gitVariables are the variables of the caller that Git gets. A repository can name
// a program that Git starts, such as a clean filter, and that program sees them
// all. So a variable that can hold a secret does not belong here. LANG and LC_*
// are not here, because LC_ALL=C below wins over them.
var gitVariables = []string{
	"PATH", "USER", "TMPDIR",
	// Git looks here for the configuration of the user, for example safe.directory.
	"HOME", "XDG_CONFIG_HOME",
	// Under sudo, Git also trusts a repository of the user who called sudo.
	"SUDO_UID",
	// On macOS, it says which developer tools the git of the system starts.
	"DEVELOPER_DIR",
	// Windows: the places of the configuration. Git makes HOME from the first
	// three, and older versions read the system configuration in PROGRAMDATA.
	"HOMEDRIVE", "HOMEPATH", "USERPROFILE", "APPDATA", "PROGRAMDATA",
	// Windows: what Git or a filter needs to start and to write a temporary file.
	"SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT", "TEMP", "TMP",
}

func gitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	// The repository can name a program in core.fsmonitor, which "git status"
	// would start. An older Git ignores GIT_CONFIG_COUNT, but knows -c.
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.fsmonitor=false"}, args...)...)
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	// Inside a hook, GIT_DIR and others name another repository, so they are not in
	// the list either. Windows has names in any case, such as Path.
	for _, variable := range os.Environ() {
		name, _, _ := strings.Cut(variable, "=")
		if slices.ContainsFunc(gitVariables, func(known string) bool { return strings.EqualFold(known, name) }) {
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
