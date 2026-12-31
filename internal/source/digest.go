package source

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"iter"
)

// WithDigest returns the same files and calls done after the last one. The digest
// stands for the paths, the texts and which documents cannot be read. After an
// error, or when the caller stops early, there is no digest.
func WithDigest(files iter.Seq2[File, error], done func(digest string)) iter.Seq2[File, error] {
	return func(yield func(File, error) bool) {
		sum := sha256.New() // A write to it never fails.
		for file, err := range files {
			if err == nil {
				// With the lengths, no two lists of files give the same bytes.
				fmt.Fprintf(sum, "%d:%s %t %d:", len(file.Path), file.Path, file.Problem == "", len(file.Text))
				sum.Write(file.Text)
			}
			if !yield(file, err) || err != nil {
				return
			}
		}
		done(hex.EncodeToString(sum.Sum(nil)))
	}
}
