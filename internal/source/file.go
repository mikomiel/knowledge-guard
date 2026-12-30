// Package source lists and reads the documents of a configured source.
package source

// File is one document as the source holds it.
type File struct {
	Path string // relative to the source, with slashes
	Text []byte
	// Problem says why Text could not be read. It is for the operator only.
	Problem string
}
