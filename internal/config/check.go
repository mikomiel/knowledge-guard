package config

import (
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"

	"go.yaml.in/yaml/v4"

	"github.com/mikomiel/lorecite/internal/doc"
)

// Check are the settings of a source for the check of its documents. They are
// not in the fingerprint, because they change nothing in a search.
type Check struct {
	// Off holds the rules of CheckRules that are switched off.
	Off map[string]bool
	// IgnoreLinks are patterns, see [Check.Ignores].
	IgnoreLinks []string
	FrontMatter []FrontMatter
}

// FrontMatter are the rules for the front matter of some documents of a source.
type FrontMatter struct {
	// Include and Exclude are patterns, see [FrontMatter.Selects].
	Include, Exclude []string
	// Fields are in the order of the configuration.
	Fields []FieldRule
}

// FieldRule is what one key of a front matter must fulfil.
type FieldRule struct {
	// Name is the key in the file, not the name that a profile gives it.
	Name     string
	Required bool
	Allow    []string
	// Pattern matches only a whole value.
	Pattern *regexp.Regexp
}

// CheckRules are the names of all rules.
var CheckRules = []string{"link-target", "link-anchor", "link-ambiguous", "wikilink-target", "field-required", "field-value"}

// Ignores reports whether a link to this path is not checked. The patterns are
// those of [Source.Selects].
func (c Check) Ignores(path string) bool {
	// selects takes no include pattern as all paths.
	return len(c.IgnoreLinks) > 0 && selects(c.IgnoreLinks, nil, path)
}

// Selects reports whether the rules are for the file, as [Source.Selects] does.
func (f FrontMatter) Selects(file string) bool { return selects(f.Include, f.Exclude, file) }

func checkReader(to *Check) reader {
	rules := map[string]reader{}
	for _, rule := range CheckRules {
		rules[rule] = func(n *yaml.Node, key string) error {
			var on bool
			if err := boolReader(&on)(n, key); err != nil {
				return err
			}
			if !on {
				if to.Off == nil {
					to.Off = map[string]bool{}
				}
				to.Off[rule] = true
			}
			return nil
		}
	}
	return mappingReader(map[string]reader{
		"rules":        mappingReader(rules),
		"ignore_links": patternsReader(&to.IgnoreLinks),
		"front_matter": frontMatterReader(&to.FrontMatter),
	})
}

func frontMatterReader(to *[]FrontMatter) reader {
	return func(n *yaml.Node, key string) error {
		n = target(n)
		if n.Kind != yaml.SequenceNode {
			return problem(n, key, "must be a list")
		}
		for i, item := range n.Content {
			key := fmt.Sprintf("%s[%d]", key, i)
			var f FrontMatter
			err := readMapping(item, key, map[string]reader{
				"include": patternsReader(&f.Include),
				"exclude": patternsReader(&f.Exclude),
				"fields":  fieldRulesReader(&f.Fields),
			})
			if err != nil {
				return err
			}
			if f.Fields == nil {
				return problem(item, key+".fields", "the key is missing")
			}
			*to = append(*to, f)
		}
		return nil
	}
}

// fieldRulesReader reads a mapping whose keys are the names of fields.
func fieldRulesReader(to *[]FieldRule) reader {
	return func(n *yaml.Node, key string) error {
		n = target(n)
		// readMapping takes the keys in their order and refuses one that
		// appears twice.
		readers := map[string]reader{}
		if n.Kind == yaml.MappingNode {
			var names []string
			for i := 0; i+1 < len(n.Content); i += 2 {
				name := target(n.Content[i]).Value
				if doc.SameName(name, "") && target(n.Content[i]).Kind == yaml.ScalarNode {
					return problem(n.Content[i], key, "the name of a field must not be empty")
				}
				for _, other := range names {
					// The front matter of a document has one key for both.
					if name != other && doc.SameName(name, other) {
						return problem(n.Content[i], key+"."+name, fmt.Sprintf("the same field as %q", other))
					}
				}
				names = append(names, name)
				readers[name] = fieldRuleReader(name, to)
			}
		}
		if err := readMapping(n, key, readers); err != nil {
			return err
		}
		if len(*to) == 0 {
			return problem(n, key, "must name at least one field")
		}
		return nil
	}
}

func fieldRuleReader(name string, to *[]FieldRule) reader {
	return func(n *yaml.Node, key string) error {
		rule := FieldRule{Name: name}
		err := readMapping(n, key, map[string]reader{
			"required": boolReader(&rule.Required),
			"allow": func(n *yaml.Node, key string) error {
				if err := listReader(&rule.Allow)(n, key); err != nil {
					return err
				}
				if len(rule.Allow) == 0 {
					return problem(target(n), key, "must have at least one value")
				}
				return nil
			},
			"pattern": regexpReader(&rule.Pattern),
		})
		if err != nil {
			return err
		}
		if len(target(n).Content) == 0 {
			return problem(n, key, "must have required, allow or pattern")
		}
		*to = append(*to, rule)
		return nil
	}
}

// regexpReader compiles an expression that must match a whole value.
func regexpReader(to **regexp.Regexp) reader {
	return func(n *yaml.Node, key string) error {
		expression, err := text(n, key)
		if err != nil {
			return err
		}
		// Alone first: a)|(b is wrong, but it compiles between the brackets.
		if _, err = regexp.Compile(expression); err == nil {
			*to, err = regexp.Compile(`^(?:` + expression + `)$`)
		}
		// The message of the package repeats the expression, its code does not.
		if wrong, ok := errors.AsType[*syntax.Error](err); ok {
			return problem(n, key, "not a regular expression: "+wrong.Code.String())
		}
		return err
	}
}
