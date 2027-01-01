package doc

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v4"
)

const maxFrontMatter = 64 << 10

// readFrontMatter sets the metadata and moves BodyStart behind the front matter.
func (d *Document) readFrontMatter(raw []byte, fields Fields) error {
	line, rest := cutLine(raw[d.BodyStart:])
	if line != "---" {
		if damagedOpening(raw[d.BodyStart:]) {
			return errors.New("the first line is like ---, but front matter starts with exactly --- at the start of the file")
		}
		return nil
	}
	start := len(raw) - len(rest)
	for {
		if len(rest) == 0 {
			// This can also be a thematic break: see damagedOpening.
			return errors.New("the closing line is missing")
		}
		end := len(raw) - len(rest)
		line, rest = cutLine(rest)
		if line == "---" || line == "..." {
			d.BodyStart = len(raw) - len(rest)
			if end-start > maxFrontMatter {
				return fmt.Errorf("%d bytes, the limit is %d", end-start, maxFrontMatter)
			}
			// The line end of the opening line makes the line numbers of YAML
			// those of the file.
			return d.readFields(raw[start-1:end], fields)
		}
	}
}

// damagedOpening reports a text that starts with a line like ---, but not with
// that line: "--- # note", "----", "+++" or a long dash. This can be a thematic
// break. But the text below it can also be front matter whose audience would be
// lost, and nothing tells the two apart in every case.
func damagedOpening(text []byte) bool {
	line, _ := cutLine(bytes.TrimLeftFunc(text, invisible))
	// White space counts here: "- --all" is a list item.
	visible := strings.Map(func(r rune) rune {
		if invisible(r) && !unicode.IsSpace(r) {
			return -1
		}
		return r
	}, line)
	if strings.HasPrefix(visible, "---") || strings.HasPrefix(visible, "+++") {
		return true
	}
	line = withoutInvisible(line)
	return line != "" && line != "-" && !strings.ContainsFunc(line, func(r rune) bool { return !unicode.Is(unicode.Pd, r) })
}

// cutLine returns the first line without white space at its end, and the text
// after the line.
func cutLine(text []byte) (line string, rest []byte) {
	first, rest, _ := bytes.Cut(text, []byte("\n"))
	return string(bytes.TrimRight(first, " \t\r")), rest
}

// invisible reports white space and characters that a reader does not see, such
// as a zero width space, a variation selector or a second byte order mark.
func invisible(r rune) bool {
	return unicode.IsSpace(r) || unicode.In(r, unicode.Cc, unicode.Cf,
		unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}

func withoutInvisible(s string) string {
	return strings.Join(strings.FieldsFunc(s, invisible), "")
}

func (d *Document) readFields(text []byte, fields Fields) error {
	// Front matter that is empty or has only comments is a stream without a
	// document. Load alone refuses it.
	var documents []yaml.Node
	if err := yaml.Load(text, &documents, yaml.WithAllDocuments()); err != nil {
		return YAMLError(err)
	}
	if len(documents) == 0 {
		return nil
	}
	if len(documents) > 1 {
		return errors.New("more than one YAML document")
	}
	mapping := &documents[0]
	if mapping.Kind == yaml.DocumentNode {
		mapping = mapping.Content[0]
	}
	if mapping.Kind != yaml.MappingNode {
		return errors.New("not a mapping")
	}
	seen := map[string]bool{}
	read := map[*yaml.Node]Property{}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		key, value := target(mapping.Content[i]), target(mapping.Content[i+1])
		if key.Kind != yaml.ScalarNode {
			continue
		}
		if key.ShortTag() == "!!merge" {
			return errors.New("a merge key can hide a field")
		}
		if seen[key.Value] {
			return fmt.Errorf("duplicate key %q", key.Value)
		}
		seen[key.Value] = true
		if err := d.setField(fields, key.Value, value); err != nil {
			return fmt.Errorf("line %d: %q: %w", key.Line, key.Value, err)
		}
		p := property(value, read)
		// Not key.Line: for an alias, that is the line of its anchor.
		p.Name, p.Line = key.Value, mapping.Content[i].Line
		d.Properties = append(d.Properties, p)
	}
	return nil
}

// property returns what a value gives to a Property. It must not change a node:
// an alias can use the same node as a later key. read holds the nodes that were
// read before. Without it, many aliases of one long value would take quadratic
// time and memory.
func property(value *yaml.Node, read map[*yaml.Node]Property) Property {
	if p, ok := read[value]; ok {
		return p
	}
	p := Property{Plain: true}
	if value.Kind == yaml.SequenceNode {
		for _, item := range value.Content {
			item = target(item)
			if item.Kind != yaml.ScalarNode || !property(item, read).Plain {
				p = Property{}
				break
			}
			p.Values = append(p.Values, read[item].Values...)
		}
	} else if text, err := label(value); err != nil {
		p.Plain = false
	} else if text != "" {
		p.Values = []string{text}
	}
	read[value] = p
	return p
}

// YAMLError replaces the only error of yaml.Load that repeats a value of the text.
func YAMLError(err error) error {
	if e, ok := errors.AsType[*yaml.LoadError](err); ok && strings.HasPrefix(e.Message, "unknown anchor ") {
		return fmt.Errorf("line %d: write a value that starts with * in quotes", e.Mark.Line)
	}
	return err
}

func (d *Document) setField(fields Fields, key string, value *yaml.Node) (err error) {
	switch fields.field(key) {
	case "id":
		d.ID, err = label(value)
	case "title":
		d.Title, err = label(value)
	case "aliases":
		// Many YAML aliases can name one long value, and each user of the list
		// makes its own form of an entry.
		seen := map[string]bool{}
		for _, item := range items(value) {
			alias, err := label(item)
			if err != nil {
				return err
			}
			if alias != "" && !seen[alias] {
				seen[alias] = true
				d.Aliases = append(d.Aliases, alias)
			}
		}
	case "audience":
		for _, item := range items(value) {
			name, err := policyValue(item)
			if err != nil {
				return err
			}
			d.Audience = append(d.Audience, name)
		}
		if len(d.Audience) == 0 {
			return errors.New("empty list")
		}
	case "status":
		d.Status, err = policyValue(value)
	case "sensitivity":
		d.Sensitivity, err = policyValue(value)
	case "source_class":
		d.SourceClass, err = policyValue(value)
	default:
		// Without this check, a typing error that is hard to see would show the
		// document.
		for _, field := range policyFields {
			if name := fields.Name(field); SameName(key, name) {
				return fmt.Errorf("write the key exactly as %s", name)
			}
		}
	}
	return err
}

// target follows a YAML alias (*name) to its value.
func target(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode {
		return n.Alias
	}
	return n
}

func items(n *yaml.Node) []*yaml.Node {
	if n.Kind == yaml.SequenceNode {
		return n.Content
	}
	return []*yaml.Node{n}
}

// label returns the source text of a scalar. A null is the same as no value.
func label(n *yaml.Node) (string, error) {
	n = target(n)
	if n.Kind == yaml.ScalarNode {
		switch n.ShortTag() {
		case "!!null":
			return "", nil
		case "!!str", "!!int", "!!float", "!!bool", "!!timestamp":
			return strings.TrimSpace(n.Value), nil
		}
	}
	return "", wrongType(n, "allowed")
}

// wrongType names only a type that YAML knows. Another tag is text of the document:
// !text without quotes is a tag and not a string.
func wrongType(n *yaml.Node, want string) error {
	switch tag := n.ShortTag(); tag {
	case "!!null", "!!bool", "!!int", "!!float", "!!str", "!!timestamp", "!!binary", "!!merge", "!!seq", "!!map":
		return fmt.Errorf("a value of type %s is not %s", tag, want)
	}
	return errors.New("write a value that starts with ! in quotes")
}

// It is for a value of a policy key that is null or has only white space. A template
// often leaves one.
var errNoValue = errors.New("empty value: write a value, or remove the empty key or entry")

// policyValue refuses an empty value, because the policy could not tell it from
// a missing one and would show the document.
func policyValue(n *yaml.Node) (string, error) {
	n = target(n)
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" {
		return "", errNoValue
	}
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
		return "", wrongType(n, "a string")
	}
	text := strings.TrimSpace(n.Value)
	if text == "" {
		return "", errNoValue
	}
	return text, nil
}
