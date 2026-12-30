// Package config reads knowledge-guard.yaml.
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/mikomiel/knowledge-guard/internal/policy"
)

// Config holds absolute paths.
type Config struct {
	Index   string
	Sources []Source
	Policy  policy.Config
}

type Source struct {
	Name, Path string
	// Git means that the documents come from the commit of HEAD.
	Git bool
}

var sourceName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Load reads the file. A relative path in it starts at the directory of the file.
func Load(file string) (*Config, error) {
	text, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("read the configuration: %w", err)
	}
	absolute, err := filepath.Abs(file)
	if err != nil {
		return nil, fmt.Errorf("find the configuration: %w", err)
	}
	c, err := parse(text, filepath.Dir(absolute))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	if err := checkReplace(c.Index, absolute); err != nil {
		return nil, fmt.Errorf("%s: index: %w", file, err)
	}
	return c, nil
}

// checkReplace refuses an index path where a build would destroy something else.
func checkReplace(index, file string) error {
	old, err := os.Stat(index)
	if err != nil {
		return nil // Usually there is no index yet. The build reports other errors.
	}
	if !old.Mode().IsRegular() {
		return errors.New("not a regular file")
	}
	if own, err := os.Stat(file); err != nil {
		return err
	} else if os.SameFile(old, own) {
		return errors.New("the file is this configuration")
	}
	return nil
}

func parse(text []byte, dir string) (*Config, error) {
	var document yaml.Node
	// Load refuses an empty file and more than one document.
	if err := yaml.Load(text, &document); err != nil {
		return nil, err
	}
	root := &document
	if root.Kind == yaml.DocumentNode {
		root = root.Content[0]
	}
	c := &Config{}
	err := readMapping(root, "", map[string]reader{
		"index":   pathReader(&c.Index, dir),
		"sources": c.sourcesReader(dir),
		"policy": mappingReader(map[string]reader{
			"allow_audiences": listReader(&c.Policy.AllowAudiences),
			"status":          filterReader(&c.Policy.Status),
			"sensitivity":     filterReader(&c.Policy.Sensitivity),
			"source_class":    filterReader(&c.Policy.SourceClass),
		}),
	})
	if err != nil {
		return nil, err
	}
	if c.Index == "" {
		return nil, errors.New("index: the key is missing")
	}
	if len(c.Sources) == 0 {
		return nil, errors.New("sources: the key is missing")
	}
	for _, s := range c.Sources {
		if indexesItself(s.Path, c.Index) {
			return nil, fmt.Errorf("index: the file would be a document of the source %s: use another ending, such as .db", s.Name)
		}
	}
	return c, nil
}

// A reader takes over the value of one key. The key is for messages.
type reader func(value *yaml.Node, key string) error

// readMapping reads the nodes and not a struct, because a decoder takes a null
// as "not there" and names Go types in its messages.
func readMapping(n *yaml.Node, key string, readers map[string]reader) error {
	n = target(n)
	if n.Kind != yaml.MappingNode {
		return problem(n, key, "must be a mapping")
	}
	seen := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		name := target(n.Content[i])
		full := name.Value
		if key != "" {
			full = key + "." + full
		}
		read, known := readers[name.Value]
		if name.Kind != yaml.ScalarNode || !known {
			return problem(n.Content[i], full, "unknown key")
		}
		if seen[name.Value] {
			return problem(n.Content[i], full, "duplicate key")
		}
		seen[name.Value] = true
		if err := read(n.Content[i+1], full); err != nil {
			return err
		}
	}
	return nil
}

func mappingReader(readers map[string]reader) reader {
	return func(n *yaml.Node, key string) error { return readMapping(n, key, readers) }
}

func filterReader(f *policy.Filter) reader {
	return mappingReader(map[string]reader{
		"allow":    listReader(&f.Allow),
		"required": boolReader(&f.Required),
	})
}

func (c *Config) sourcesReader(dir string) reader {
	return func(n *yaml.Node, key string) error {
		n = target(n)
		if n.Kind != yaml.SequenceNode || len(n.Content) == 0 {
			return problem(n, key, "must be a list with at least one source")
		}
		for i, item := range n.Content {
			key := fmt.Sprintf("%s[%d]", key, i)
			var s Source
			err := readMapping(item, key, map[string]reader{
				"name": stringReader(&s.Name),
				"path": pathReader(&s.Path, dir),
				"git":  boolReader(&s.Git),
			})
			if err != nil {
				return err
			}
			if !sourceName.MatchString(s.Name) {
				return problem(item, key+".name", "must have only a-z, 0-9, _ and -, and start with a letter or a digit")
			}
			if slices.ContainsFunc(c.Sources, func(other Source) bool { return other.Name == s.Name }) {
				return problem(item, key+".name", fmt.Sprintf("two sources have the name %s", s.Name))
			}
			if s.Path == "" {
				return problem(item, key+".path", "the key is missing")
			}
			if info, err := os.Stat(s.Path); err != nil {
				return problem(item, key+".path", err.Error())
			} else if !info.IsDir() {
				return problem(item, key+".path", "not a directory")
			}
			c.Sources = append(c.Sources, s)
		}
		return nil
	}
}

func stringReader(to *string) reader {
	return func(n *yaml.Node, key string) (err error) {
		*to, err = text(n, key)
		return err
	}
}

func pathReader(to *string, dir string) reader {
	return func(n *yaml.Node, key string) error {
		path, err := text(n, key)
		if err != nil {
			return err
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		*to = filepath.Clean(path)
		return nil
	}
}

func boolReader(to *bool) reader {
	return func(n *yaml.Node, key string) error {
		n = target(n)
		if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!bool" {
			return problem(n, key, "must be true or false")
		}
		return n.Decode(to)
	}
}

func listReader(to *[]string) reader {
	return func(n *yaml.Node, key string) error {
		n = target(n)
		if n.Kind != yaml.SequenceNode {
			return problem(n, key, "must be a list")
		}
		for i, item := range n.Content {
			key := fmt.Sprintf("%s[%d]", key, i)
			value, err := text(item, key)
			if err != nil {
				return err
			}
			if slices.Contains(*to, value) {
				return problem(item, key, "duplicate value")
			}
			*to = append(*to, value)
		}
		return nil
	}
}

func text(n *yaml.Node, key string) (string, error) {
	n = target(n)
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
		return "", problem(n, key, "must be a string: write a number, a date, true or false in quotes")
	}
	if strings.TrimSpace(n.Value) == "" {
		return "", problem(n, key, "must not be empty")
	}
	return n.Value, nil
}

// target follows a YAML alias (*name) to its value.
func target(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode {
		return n.Alias
	}
	return n
}

func problem(n *yaml.Node, key, message string) error {
	if key == "" {
		return fmt.Errorf("line %d: the file %s", n.Line, message)
	}
	return fmt.Errorf("line %d: %s: %s", n.Line, key, message)
}

// IsDocument reports whether a file belongs to a source: it has the ending of a
// document, and no part of its path starts with a dot. The path is relative to
// the source and has slashes.
func IsDocument(path string) bool {
	if strings.HasPrefix(path, ".") || strings.Contains(path, "/.") {
		return false
	}
	path = strings.ToLower(path)
	return slices.ContainsFunc([]string{".md", ".markdown", ".mdx", ".txt"}, func(ending string) bool {
		return strings.HasSuffix(path, ending)
	})
}

func indexesItself(source, index string) bool {
	path, err := filepath.Rel(resolved(source), resolved(index))
	return err == nil && filepath.IsLocal(path) && IsDocument(filepath.ToSlash(path))
}

// resolved returns the path without symbolic links in the part that exists. A
// build makes the missing directories of the index.
func resolved(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(resolved(parent), filepath.Base(path))
}

// Fingerprint stands for everything in the configuration that decides what is
// in the index. The bytes below the hash are written here by hand, so that no
// encoder can change them.
func (c *Config) Fingerprint() string {
	hash := sha256.New()
	// The length before each text keeps two configurations apart whose texts
	// are equal when they are joined. A hash returns no write error.
	add := func(values ...string) {
		fmt.Fprintf(hash, "%d;", len(values))
		for _, value := range values {
			fmt.Fprintf(hash, "%d:%s", len(value), value)
		}
	}
	for _, s := range c.Sources {
		add(s.Name, s.Path, fmt.Sprint(s.Git))
	}
	add("policy")
	add(slices.Sorted(slices.Values(c.Policy.AllowAudiences))...)
	for _, f := range []policy.Filter{c.Policy.Status, c.Policy.Sensitivity, c.Policy.SourceClass} {
		add(slices.Sorted(slices.Values(f.Allow))...)
		add(fmt.Sprint(f.Required))
	}
	return hex.EncodeToString(hash.Sum(nil))
}
