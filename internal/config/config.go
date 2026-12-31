// Package config reads lorecite.yaml.
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/mikomiel/lorecite/internal/doc"
	"github.com/mikomiel/lorecite/internal/policy"
)

// Config holds absolute paths.
type Config struct {
	Index   string
	Sources []Source
	// Policy is the policy of the file. Each source has its own one in Source.Policy.
	Policy policy.Config
}

type Source struct {
	Name, Path string
	// Git means that the documents come from the commit of HEAD.
	Git bool
	// Obsidian means that the documents are notes of Obsidian.
	Obsidian bool
	// Fields are the names in the front matter that the profile changes.
	Fields doc.Fields
	// Include and Exclude are patterns, see [Source.Selects].
	Include, Exclude []string
	// Policy is the own policy of the source, or else that of the file.
	Policy policy.Config
	// Drift is not in the fingerprint, because it changes nothing in a search.
	Drift Drift
	// Check is not in the fingerprint either, see [Check].
	Check Check
}

// Drift is the change of the number of documents that a build accepts, see index.Limit.
type Drift struct{ Percent, Minimum int }

// A policyRef is the policy key of one source. Its node is nil without one.
type policyRef struct {
	key  string
	node *yaml.Node
}

type profile struct {
	name, key string
	node      *yaml.Node
	fields    doc.Fields
	used      bool
}

// A profileRef is the profile key of one source. Its node is nil without one.
type profileRef struct {
	name, key string
	node      *yaml.Node
}

// UnknownProfile is an error whose text repeats a value of the file that means
// nothing to the program. It can be anything, also a secret in the wrong place.
type UnknownProfile struct{ error }

var sourceName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// page is a full address: an installed program comes without this file.
const page = "https://github.com/mikomiel/lorecite/blob/main/docs/configuration.md"

// Load reads the file. A relative path in it starts at the directory of the file.
// When the only problem is the directory of a source, it returns the configuration
// together with the error.
func Load(file string) (*Config, error) {
	text, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read the configuration: %w. Write this file or name another one with --config, see %s", err, page)
	}
	if err != nil {
		return nil, fmt.Errorf("read the configuration: %w", err)
	}
	absolute, err := filepath.Abs(file)
	if err != nil {
		return nil, fmt.Errorf("find the configuration: %w", err)
	}
	c, err := parse(text, absolute)
	if err != nil {
		return c, fmt.Errorf("%s: %w", file, err)
	}
	return c, nil
}

// checkReplace refuses an index path where a build would destroy something else.
func checkReplace(index, file string) error {
	// A build replaces a link and not its target, so a link is refused too.
	old, err := os.Lstat(index)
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

func parse(text []byte, file string) (*Config, error) {
	dir := filepath.Dir(file)
	var document yaml.Node
	// Load refuses an empty file and more than one document.
	if err := yaml.Load(text, &document); err != nil {
		if strings.HasSuffix(err.Error(), "no documents in stream") {
			return nil, fmt.Errorf("the file has no settings: write index and sources, see %s", page)
		}
		return nil, doc.YAMLError(err)
	}
	root := &document
	if root.Kind == yaml.DocumentNode {
		root = root.Content[0]
	}
	c := &Config{}
	var profiles []profile
	var references []profileRef // one for each source
	var policies []policyRef    // the same
	var nodes []*yaml.Node      // the same
	err := readMapping(root, "", map[string]reader{
		"index":    pathReader(&c.Index, dir),
		"profiles": profilesReader(&profiles),
		"sources":  c.sourcesReader(dir, &references, &policies, &nodes),
		"policy":   policyReader(&c.Policy),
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
	if err := c.useProfiles(profiles, references); err != nil {
		return nil, err
	}
	if err := c.usePolicies(policies); err != nil {
		return nil, err
	}
	index, err := realIndex(c.Index)
	if err != nil {
		return nil, fmt.Errorf("index: %w", err)
	}
	c.Index = index
	for _, s := range c.Sources {
		if indexesItself(s.Path, c.Index) {
			return nil, fmt.Errorf("index: the file would be a document of the source %s: use another ending, such as .db", s.Name)
		}
	}
	if err := checkReplace(c.Index, file); err != nil {
		return nil, fmt.Errorf("index: %w", err)
	}
	// The last check, because its caller can use the path of the index.
	for i, s := range c.Sources {
		key := fmt.Sprintf("sources[%d].path", i)
		if info, err := os.Stat(s.Path); err != nil {
			return c, problem(nodes[i], key, err.Error())
		} else if !info.IsDir() {
			return c, problem(nodes[i], key, "not a directory")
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

func policyReader(p *policy.Config) reader {
	return mappingReader(map[string]reader{
		"audience": mappingReader(map[string]reader{
			"allow": listReader(&p.AllowAudiences),
			// The filters have this key, so a writer can expect it here too.
			"required": func(n *yaml.Node, key string) error {
				return problem(n, key, "no such setting: a document without an audience is not limited")
			},
		}),
		"status":       filterReader(&p.Status),
		"sensitivity":  filterReader(&p.Sensitivity),
		"source_class": filterReader(&p.SourceClass),
	})
}

// usePolicies gives each source its policy. An own policy replaces that of the
// file. What it leaves out must not show more documents: it allows no value, and
// a value that the file requires stays required.
func (c *Config) usePolicies(policies []policyRef) error {
	for i, r := range policies {
		if r.node == nil {
			c.Sources[i].Policy = c.Policy
			continue
		}
		own := policy.Config{
			Status:      policy.Filter{Required: c.Policy.Status.Required},
			Sensitivity: policy.Filter{Required: c.Policy.Sensitivity.Required},
			SourceClass: policy.Filter{Required: c.Policy.SourceClass.Required},
		}
		if err := policyReader(&own)(r.node, r.key); err != nil {
			return err
		}
		c.Sources[i].Policy = own
	}
	return nil
}

func filterReader(f *policy.Filter) reader {
	return mappingReader(map[string]reader{
		"allow":    listReader(&f.Allow),
		"required": boolReader(&f.Required),
	})
}

func profilesReader(to *[]profile) reader {
	return func(n *yaml.Node, key string) error {
		n = target(n)
		if n.Kind != yaml.SequenceNode {
			return problem(n, key, "must be a list")
		}
		for i, item := range n.Content {
			p := profile{key: fmt.Sprintf("%s[%d]", key, i), node: item}
			err := readMapping(item, p.key, map[string]reader{
				"name":   stringReader(&p.name),
				"fields": fieldsReader(&p.fields),
			})
			if err != nil {
				return err
			}
			if p.name == "" {
				return problem(item, p.key+".name", "the key is missing")
			}
			if slices.ContainsFunc(*to, func(other profile) bool { return other.name == p.name }) {
				return problem(item, p.key+".name", fmt.Sprintf("two profiles have the name %s", p.name))
			}
			if len(p.fields) == 0 {
				return problem(item, p.key+".fields", "must name at least one field")
			}
			*to = append(*to, p)
		}
		return nil
	}
}

func fieldsReader(to *doc.Fields) reader {
	return func(n *yaml.Node, key string) error {
		fields, values := doc.Fields{}, map[string]*yaml.Node{}
		readers := map[string]reader{}
		for _, field := range doc.FieldNames() {
			readers[field] = func(n *yaml.Node, key string) error {
				name, err := text(n, key)
				if err != nil {
					return err
				}
				if doc.SameName(name, "") {
					return problem(n, key, "must not be empty")
				}
				fields[field], values[field] = name, n
				return nil
			}
		}
		if err := readMapping(n, key, readers); err != nil {
			return err
		}
		// Two names that look the same would make a key ambiguous.
		for _, field := range doc.FieldNames() {
			name, listed := fields[field]
			if !listed {
				continue
			}
			for _, other := range doc.FieldNames() {
				if other != field && doc.SameName(name, fields.Name(other)) {
					return problem(values[field], key+"."+field,
						fmt.Sprintf("the field %s has the name %q in the front matter too", other, fields.Name(other)))
				}
			}
		}
		*to = fields
		return nil
	}
}

// useProfiles gives each source the fields of its profile.
func (c *Config) useProfiles(profiles []profile, references []profileRef) error {
	for i, r := range references {
		if r.node == nil {
			continue
		}
		at := slices.IndexFunc(profiles, func(p profile) bool { return p.name == r.name })
		if at < 0 {
			return UnknownProfile{problem(r.node, r.key, fmt.Sprintf("no profile has the name %s", r.name))}
		}
		profiles[at].used = true
		c.Sources[i].Fields = profiles[at].fields
	}
	for _, p := range profiles {
		if !p.used {
			return problem(p.node, p.key, fmt.Sprintf("no source uses the profile %s", p.name))
		}
	}
	return nil
}

func patternsReader(to *[]string) reader {
	return func(n *yaml.Node, key string) error {
		if err := listReader(to)(n, key); err != nil {
			return err
		}
		n = target(n)
		if len(*to) == 0 {
			return problem(n, key, "must have at least one pattern")
		}
		for i, pattern := range *to {
			if err := checkPattern(pattern); err != nil {
				return problem(n.Content[i], fmt.Sprintf("%s[%d]", key, i), err.Error())
			}
		}
		return nil
	}
}

func (c *Config) sourcesReader(dir string, references *[]profileRef, policies *[]policyRef, nodes *[]*yaml.Node) reader {
	return func(n *yaml.Node, key string) error {
		n = target(n)
		if n.Kind != yaml.SequenceNode || len(n.Content) == 0 {
			return problem(n, key, "must be a list with at least one source")
		}
		for i, item := range n.Content {
			key := fmt.Sprintf("%s[%d]", key, i)
			s := Source{Drift: Drift{Percent: 30, Minimum: 20}}
			var r profileRef
			var p policyRef
			err := readMapping(item, key, map[string]reader{
				"name": stringReader(&s.Name),
				"path": pathReader(&s.Path, dir),
				"git":  boolReader(&s.Git),
				"syntax": func(n *yaml.Node, key string) error {
					if name, err := text(n, key); err != nil {
						return err
					} else if name != "obsidian" {
						return problem(n, key, "must be obsidian")
					}
					s.Obsidian = true
					return nil
				},
				"profile": func(n *yaml.Node, key string) (err error) {
					r.node, r.key = n, key
					r.name, err = text(n, key)
					return err
				},
				"policy": func(n *yaml.Node, key string) error {
					p = policyRef{key, n}
					return nil
				},
				"include": patternsReader(&s.Include),
				"exclude": patternsReader(&s.Exclude),
				"check":   checkReader(&s.Check),
				"drift": mappingReader(map[string]reader{
					"percent": numberReader(&s.Drift.Percent),
					"minimum": numberReader(&s.Drift.Minimum),
				}),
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
			c.Sources = append(c.Sources, s)
			*references = append(*references, r)
			*policies = append(*policies, p)
			*nodes = append(*nodes, item)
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

func numberReader(to *int) reader {
	const largest = 1_000_000
	return func(n *yaml.Node, key string) error {
		n = target(n)
		if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!int" || n.Decode(to) != nil || *to < 0 || *to > largest {
			return problem(n, key, fmt.Sprintf("must be a whole number from 0 to %d", largest))
		}
		return nil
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
	shared := policyValues(c.Policy)
	for _, s := range c.Sources {
		add(s.Name, s.Path, fmt.Sprint(s.Git))
		var names []string
		for _, field := range doc.FieldNames() {
			names = append(names, s.Fields.Name(field))
		}
		// A source without these options keeps the bytes of an older version.
		if len(s.Include)+len(s.Exclude) > 0 || !slices.Equal(names, doc.FieldNames()) {
			add() // No other group is empty.
			add(names...)
			add(slices.Sorted(slices.Values(s.Include))...)
			add(slices.Sorted(slices.Values(s.Exclude))...)
		}
		if s.Obsidian {
			add("obsidian")
		}
		if own := policyValues(s.Policy); !slices.EqualFunc(own, shared, slices.Equal) {
			add("policy of the source") // No other group with this text stands here.
			for _, values := range own {
				add(values...)
			}
		}
	}
	add("policy")
	for _, values := range shared {
		add(values...)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// policyValues returns the same values for two policies that decide the same.
func policyValues(p policy.Config) [][]string {
	list := [][]string{slices.Sorted(slices.Values(p.AllowAudiences))}
	for _, f := range []policy.Filter{p.Status, p.Sensitivity, p.SourceClass} {
		list = append(list, slices.Sorted(slices.Values(f.Allow)), []string{fmt.Sprint(f.Required)})
	}
	return list
}
