package doc

import (
	"slices"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// The policy fields are the last ones.
var (
	fieldNames   = []string{"id", "title", "aliases", "audience", "status", "sensitivity", "source_class"}
	policyFields = fieldNames[3:]
)

// Fields maps a field of the program to its name in the front matter. A field
// that is not in it has its own name there. The zero value changes no name.
type Fields map[string]string

// FieldNames returns the fields of the program.
func FieldNames() []string { return slices.Clone(fieldNames) }

// Name returns the name of the field in the front matter.
func (f Fields) Name(field string) string {
	if name, ok := f[field]; ok {
		return name
	}
	return field
}

// field returns the field that the key names, or "".
func (f Fields) field(key string) string {
	at := slices.IndexFunc(fieldNames, func(field string) bool { return f.Name(field) == key })
	if at < 0 {
		return ""
	}
	return fieldNames[at]
}

// SameName reports whether two names differ only in the case of letters, in
// invisible characters and in the Unicode form of accented letters.
func SameName(a, b string) bool { return NameKey(a) == NameKey(b) }

// NameKey returns a text that is equal for two names when SameName says yes.
func NameKey(name string) string {
	// strings.EqualFold does not know that SS is a capital form of ß.
	return norm.NFD.String(cases.Fold().String(norm.NFD.String(withoutInvisible(name))))
}
