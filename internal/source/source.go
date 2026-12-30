package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/mikomiel/knowledge-guard/internal/config"
)

const (
	maxSize  = 4 << 20
	tooLarge = "larger than 4 MiB"
)

// Read lists the documents of a source, sorted by path, and reads each one when
// the caller asks for it. The commit is empty for a source without Git. An error
// in the sequence is its last element: the source as a whole could not be read.
func Read(ctx context.Context, s config.Source) (commit string, files iter.Seq2[File, error], err error) {
	if s.Git {
		return readGit(ctx, s.Path)
	}
	return "", readDirectory(ctx, s.Path), nil
}

// realPath returns the path without links. It refuses a link that lies in a Git
// checkout: a commit could put it there and lead the program to other files.
// The user made the other links, for example one from the home directory.
func realPath(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	const root = string(filepath.Separator)
	split := func(path string) []string {
		return strings.FieldsFunc(path, func(r rune) bool { return r < utf8.RuneSelf && os.IsPathSeparator(uint8(r)) })
	}
	volume := filepath.VolumeName(path)
	real, parts := volume+root, split(path[len(volume):])
	for links := 0; len(parts) > 0; {
		part := parts[0]
		parts = parts[1:]
		if part == "." || part == ".." { // Only the target of a link has these.
			real = filepath.Join(real, part)
			continue
		}
		next := filepath.Join(real, part)
		info, err := os.Lstat(next)
		if err != nil {
			return "", err
		}
		if info.IsDir() {
			real = next
			continue
		}
		// This can also be a Windows junction, which has no mode of its own.
		target, err := os.Readlink(next)
		if err != nil {
			return "", fmt.Errorf("%s is not a directory", next)
		}
		if inCheckout(real) {
			return "", fmt.Errorf("%s is a link in a Git checkout: write the path of the directory that you mean", next)
		}
		if links++; links > 100 {
			return "", fmt.Errorf("%s: too many links", next)
		}
		volume := filepath.VolumeName(target)
		if filepath.IsAbs(target) {
			real = volume + root
		}
		parts = slices.Concat(split(target[len(volume):]), parts)
	}
	return real, nil
}

func inCheckout(dir string) bool {
	for {
		// Any error but a missing file could hide a checkout.
		if _, err := os.Lstat(filepath.Join(dir, ".git")); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// openRoot checks the path after the open, so that no link can come in between.
func openRoot(dir string) (*os.Root, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if err := checkRoot(root, dir); err != nil {
		root.Close() // It was only read.
		return nil, err
	}
	return root, nil
}

func checkRoot(root *os.Root, dir string) error {
	opened, err := root.Stat(".")
	if err != nil {
		return err
	}
	real, err := realPath(dir)
	if err != nil {
		return err
	}
	if info, err := os.Lstat(real); err != nil {
		return err
	} else if !os.SameFile(info, opened) {
		return errors.New("the directory was replaced while it was opened")
	}
	return nil
}

func readDirectory(ctx context.Context, dir string) iter.Seq2[File, error] {
	return func(yield func(File, error) bool) {
		// A root refuses a path that leaves the directory, also through a link.
		root, err := openRoot(dir)
		if err != nil {
			yield(File{}, err)
			return
		}
		defer root.Close() // It was only read.
		files, err := list(ctx, root)
		if err != nil {
			yield(File{}, err)
			return
		}
		for _, file := range files {
			if err := ctx.Err(); err != nil {
				yield(File{}, err)
				return
			}
			if file.Problem == "" {
				if file.Text, err = readFile(root, file.Path); err != nil {
					file.Problem = err.Error()
				}
			}
			if !yield(file, nil) {
				return
			}
		}
	}
}

// list returns the documents without their text, and each directory that cannot
// be read as a File with a Problem.
func list(ctx context.Context, root *os.Root) ([]File, error) {
	var files []File
	err := fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		switch {
		case path == ".":
			return err
		case strings.HasPrefix(entry.Name(), "."):
			if entry.IsDir() {
				return fs.SkipDir
			}
		case err != nil:
			files = append(files, File{Path: path, Problem: err.Error()})
		case entry.Type().IsRegular() && config.IsDocument(path):
			files = append(files, File{Path: path, Problem: pathProblem(path)})
		}
		return nil
	})
	// WalkDir sorts each directory, which is another order than that of whole paths.
	slices.SortFunc(files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	return files, err
}

func readFile(root *os.Root, path string) ([]byte, error) {
	listed, err := root.Lstat(path)
	if err != nil {
		return nil, err
	}
	// Another program can put a FIFO here after the check. Without O_NONBLOCK,
	// the open would then wait for a writer.
	file, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close() // It was only read.
	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(listed, opened) {
		return nil, errors.New("the file was replaced while it was read")
	}
	if opened.Size() > maxSize {
		return nil, errors.New(tooLarge)
	}
	// A link in place of a parent directory could lead to a directory that the
	// list left out.
	for dir := pathpkg.Dir(path); dir != "."; dir = pathpkg.Dir(dir) {
		if info, err := root.Lstat(dir); err != nil {
			return nil, err
		} else if !info.IsDir() {
			return nil, errors.New("a directory of the path was replaced")
		}
	}
	text, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil {
		return nil, err
	}
	if len(text) > maxSize {
		return nil, errors.New(tooLarge)
	}
	return text, nil
}

// pathProblem says why a path cannot stand in a citation, see
// tests/contract/schema/search.schema.json.
func pathProblem(path string) string {
	if !utf8.ValidString(path) {
		return "the path is not UTF-8"
	}
	if !fs.ValidPath(path) {
		return "the path starts with a slash or has an empty part"
	}
	if i := strings.IndexFunc(path, func(r rune) bool { return r < ' ' || r == '#' || r == '\\' }); i >= 0 {
		return fmt.Sprintf("a citation cannot hold the character %q of the path", path[i])
	}
	return ""
}
