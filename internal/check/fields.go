package check

import (
	"slices"

	"github.com/mikomiel/lorecite/internal/config"
	"github.com/mikomiel/lorecite/internal/doc"
)

// checkFields checks the front matter of one document. A finding never has a value,
// because that can be private text.
func checkFields(entries []config.FrontMatter, path string, properties []doc.Property) []Finding {
	var found []Finding
	var byKey map[string][]doc.Property // by doc.NameKey, because a file can have two spellings
	for _, entry := range entries {
		if !entry.Selects(path) {
			continue
		}
		if byKey == nil {
			byKey = map[string][]doc.Property{}
			for _, p := range properties {
				key := doc.NameKey(p.Name)
				byKey[key] = append(byKey[key], p)
			}
		}
		for _, rule := range entry.Fields {
			if f := checkField(rule, byKey[doc.NameKey(rule.Name)]); f.Rule != "" {
				f.Subject = rule.Name
				found = append(found, f)
			}
		}
	}
	slices.SortFunc(found, compare)
	return slices.Compact(found) // Two entries can give the same finding.
}

// checkField returns the first problem of a field, or a Finding without a rule. The
// properties are all spellings of its key.
func checkField(rule config.FieldRule, properties []doc.Property) Finding {
	line, empty := 1, true
	// Aliases can give many keys one long list, and many lists one long text. Each is
	// judged once, or a small file could take minutes.
	lists, texts := map[*string]bool{}, map[string]bool{}
	for i, p := range properties {
		if i == 0 {
			line = p.Line
		}
		if !p.Plain {
			return Finding{Rule: "field-value", Line: p.Line, Message: "the value is not a text or a list of texts"}
		}
		if len(p.Values) == 0 {
			continue
		}
		empty = false
		if lists[&p.Values[0]] {
			continue
		}
		lists[&p.Values[0]] = true
		for _, text := range p.Values {
			if texts[text] {
				continue
			}
			texts[text] = true
			if rule.Allow != nil && !slices.Contains(rule.Allow, text) {
				return Finding{Rule: "field-value", Line: p.Line, Message: "the value is not one of the allowed values"}
			}
			if rule.Pattern != nil && !rule.Pattern.MatchString(text) {
				return Finding{Rule: "field-value", Line: p.Line, Message: "the value does not match the pattern"}
			}
		}
	}
	if empty && rule.Required {
		return Finding{Rule: "field-required", Line: line, Message: "the field is missing or empty"}
	}
	return Finding{}
}
