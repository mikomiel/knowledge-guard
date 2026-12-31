package source

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	pathpkg "path"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/mikomiel/lorecite/internal/config"
	"github.com/mikomiel/lorecite/internal/words"
)

// Names holds the names of the files of a source that are no documents. Paths are
// relative to the source, have slashes and are compared as NFC. The path "." is
// the source itself.
type Names struct {
	paths       map[string]bool // the files, and the directories above files and links
	attachments map[string]bool // the paths and base names of the files, in lower case
	opaque      map[string]bool
}

// ReadNames lists the directory of s, or the commit when s.Git is true. It takes
// every file, also one that include and exclude leave out. It opens no file.
func ReadNames(ctx context.Context, s config.Source, commit string) (*Names, error) {
	n := &Names{paths: map[string]bool{".": true}, attachments: map[string]bool{}, opaque: map[string]bool{}}
	var err error
	if s.Git {
		err = n.listCommit(ctx, s, commit)
	} else {
		err = n.listDirectory(ctx, s)
	}
	if err != nil {
		return nil, err
	}
	return n, nil
}

// Has reports whether a file has this path, or a directory with a file or a link
// below it. It says no for a document or a link with the ending of a document, and
// for a directory that has only these or directories that cannot be read.
func (n *Names) Has(path string) bool { return n.paths[norm.NFC.String(path)] }

// Opaque reports whether the path is or goes through a symbolic link, a submodule
// or a directory that cannot be read. Nothing is known about what is behind it.
func (n *Names) Opaque(path string) bool {
	path = norm.NFC.String(path)
	for !n.opaque[path] {
		i := strings.LastIndexByte(path, '/')
		if i < 0 {
			return false
		}
		path = path[:i]
	}
	return true
}

// Attachment reports whether a file has this whole path, or this base name when
// the name has no folder. It ignores case.
func (n *Names) Attachment(name string) bool { return n.attachments[words.Lower(name)] }

func (n *Names) addFile(path string) {
	if hasDocumentEnding(path) {
		return
	}
	n.paths[norm.NFC.String(path)] = true
	n.addParents(path)
	n.attachments[words.Lower(path)] = true
	n.attachments[words.Lower(pathpkg.Base(path))] = true
}

// addLink takes a symbolic link, a submodule or another entry that is neither a
// file nor a directory.
func (n *Names) addLink(path string) {
	n.opaque[norm.NFC.String(path)] = true
	if !hasDocumentEnding(path) {
		n.addParents(path)
	}
}

func (n *Names) addParents(path string) {
	for dir := pathpkg.Dir(norm.NFC.String(path)); dir != "."; dir = pathpkg.Dir(dir) {
		n.paths[dir] = true
	}
}

// hasDocumentEnding decides what stays out of the list. A hidden, excluded or
// skipped document must not be found through it, not even as the reason that its
// directory exists. IsDocument gets only the ending, because it says no for a path
// with a part that starts with a dot, and such a document is skipped too.
func hasDocumentEnding(path string) bool { return config.IsDocument("any" + pathpkg.Ext(path)) }

func (n *Names) listDirectory(ctx context.Context, s config.Source) error {
	root, err := openRoot(s.Path)
	if err != nil {
		return err
	}
	defer root.Close() // It was only read.
	return fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		switch {
		case path == ".":
			return err
		case entry.Name() == ".git": // A linked work tree has a file of this name.
			if entry.IsDir() {
				return fs.SkipDir
			}
		case err != nil:
			// The directory above it gets no name, because there can be only
			// documents in here.
			n.opaque[norm.NFC.String(path)] = true
		case entry.Type().IsRegular():
			n.addFile(path)
		case !entry.IsDir(): // Also a junction of Windows, which has the type irregular.
			n.addLink(path)
		}
		return nil
	})
}

func (n *Names) listCommit(ctx context.Context, s config.Source, commit string) error {
	dir, _, tree, err := findTree(ctx, s, commit)
	if err != nil {
		return err
	}
	list, err := startGit(ctx, dir, "ls-tree", "-r", "-z", "--full-tree", tree)
	if err != nil {
		return err
	}
	defer list.stop()
	for {
		// The output of ls-tree can still be in the buffer after a cancel.
		if err := ctx.Err(); err != nil {
			return err
		}
		entry, err := list.output.ReadString(0)
		if err == io.EOF && entry == "" {
			return list.wait()
		}
		if err != nil {
			return list.failed(err)
		}
		// MODE SP TYPE SP OBJECT TAB PATH NUL
		mode, path, found := strings.Cut(strings.TrimSuffix(entry, "\x00"), "\t")
		if !found {
			return fmt.Errorf("git ls-tree: unknown output %q", entry)
		}
		if !fs.ValidPath(path) { // Such as /data/a.png: no link in a document leads there.
			continue
		}
		if isFile(mode) {
			n.addFile(path)
		} else { // With -r, only links and submodules are left.
			n.addLink(path)
		}
	}
}
