// Command generate writes a large synthetic corpus for tests/bench/measure.
// Run it from the repository root:
//
//	go run ./tests/bench/generate -out DIR [-files 5000] [-bytes 60000000]
package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
)

func main() {
	out := flag.String("out", "", "new or empty directory for the corpus")
	files := flag.Int("files", 5000, "number of Markdown files")
	size := flag.Int("bytes", 60_000_000, "approximate size of all Markdown files together")
	flag.Parse()
	if *out == "" || flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}
	written, err := run(*out, *files, *size)
	if err != nil {
		fmt.Fprintln(os.Stderr, "generate:", err)
		os.Exit(1)
	}
	fmt.Printf("wrote %d files with %d bytes\n", *files, written)
}

func run(out string, files, size int) (int, error) {
	// Fewer or smaller files do not hold enough words and identifiers for the queries.
	if files < 40 || size/files < 2000 {
		return 0, errors.New("the corpus needs at least 40 files and 2000 bytes for each file")
	}
	entries, err := os.ReadDir(out)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	if len(entries) > 0 {
		return 0, fmt.Errorf("%s is not empty", out)
	}
	return newCorpus(files, size).write(out)
}
