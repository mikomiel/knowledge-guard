package doc

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v4"
)

const maxFrontMatter = 64 << 10

// readFrontMatter sets the metadata and moves BodyStart behind the front matter.
func (d *Document) readFrontMatter(raw []byte) error {
	line, rest := cutLine(raw[d.BodyStart:])
	if line != "---" {
		if damagedOpening(raw[d.BodyStart:]) {
			// An audience below this line would be lost.
			return errors.New("the opening line is not exactly --- at the start of the file")
		}
		return nil
	}
	start := len(raw) - len(rest)
	for {
		if len(rest) == 0 {
			// This can be a thematic break, but it can also be a document whose
			// audience would be lost.
			return errors.New("the closing line is missing")
		}
		end := len(raw) - len(rest)
		line, rest = cutLine(rest)
		if line == "---" || line == "..." {
			d.BodyStart = len(raw) - len(rest)
			return d.readFields(raw[start:end])
		}
	}
}

// damagedOpening reports a text that starts with a line like ---, but not with
// that line. A line such as "--- # note", "----" or "+++" can also be ordinary
// Markdown, so it counts only when a policy field follows.
func damagedOpening(text []byte) bool {
	line, rest := cutLine(bytes.TrimLeftFunc(text, invisible))
	line = withoutInvisible(line)
	if line == "---" {
		return true
	}
	onlyDashes := line != "" && strings.TrimFunc(line, func(r rune) bool { return unicode.Is(unicode.Pd, r) }) == ""
	if !onlyDashes && !strings.HasPrefix(line, "---") && !strings.HasPrefix(line, "+++") {
		return false
	}
	header := rest
	for len(rest) > 0 {
		end := len(header) - len(rest)
		line, rest = cutLine(rest)
		if clean := withoutInvisible(line); clean == "---" || clean == "..." || clean == "+++" {
			header = header[:end]
			break
		}
	}
	return namesPolicyField(header)
}

// namesPolicyField reports a policy field in the lines after a damaged opening
// line. They may be no YAML at all, so it also looks at the text before each
// colon or equals sign.
func namesPolicyField(header []byte) bool {
	var documents []yaml.Node
	if len(header) <= maxFrontMatter && yaml.Load(header, &documents, yaml.WithAllDocuments()) == nil {
		for i := range documents {
			n := &documents[i]
			if n.Kind == yaml.DocumentNode {
				n = n.Content[0]
			}
			if n.Kind != yaml.MappingNode {
				continue
			}
			for i := 0; i < len(n.Content); i += 2 {
				if policyField(target(n.Content[i]).Value) != "" {
					return true
				}
			}
		}
	}
	parts := strings.FieldsFunc(string(header), func(r rune) bool { return strings.ContainsRune("\n{,", r) })
	return slices.ContainsFunc(parts, func(part string) bool {
		end := strings.IndexAny(part, ":=")
		return end >= 0 && policyField(strings.Trim(part[:end], " \t\"'")) != ""
	})
}

// policyField returns the policy field that key names when case and invisible
// characters do not count.
func policyField(key string) string {
	key = withoutInvisible(key)
	for _, field := range []string{"audience", "status", "sensitivity", "source_class"} {
		if strings.EqualFold(key, field) {
			return field
		}
	}
	return ""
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

func (d *Document) readFields(text []byte) error {
	if len(text) > maxFrontMatter {
		return fmt.Errorf("%d bytes, the limit is %d", len(text), maxFrontMatter)
	}
	// Front matter that is empty or has only comments is a stream without a
	// document. Load alone refuses it.
	var documents []yaml.Node
	if err := yaml.Load(text, &documents, yaml.WithAllDocuments()); err != nil {
		return err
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
		if err := d.setField(key.Value, value); err != nil {
			return fmt.Errorf("line %d: %q: %w", key.Line, key.Value, err)
		}
	}
	return nil
}

func (d *Document) setField(name string, value *yaml.Node) (err error) {
	switch name {
	case "id":
		d.ID, err = label(value)
	case "title":
		d.Title, err = label(value)
	case "aliases":
		for _, item := range items(value) {
			alias, err := label(item)
			if err != nil {
				return err
			}
			if alias != "" {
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
		if field := policyField(name); field != "" {
			return fmt.Errorf("write the key exactly as %s", field)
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
	return "", fmt.Errorf("a value of type %s is not allowed", n.ShortTag())
}

// policyValue refuses an empty value, because the policy could not tell it from
// a missing one and would show the document.
func policyValue(n *yaml.Node) (string, error) {
	n = target(n)
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
		return "", fmt.Errorf("a value of type %s is not a string", n.ShortTag())
	}
	text := strings.TrimSpace(n.Value)
	if text == "" {
		return "", errors.New("empty value")
	}
	return text, nil
}
