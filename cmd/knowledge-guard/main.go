// Command knowledge-guard reads Markdown knowledge for AI agents.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/mikomiel/knowledge-guard/internal/buildinfo"
)

const usage = "usage: knowledge-guard --version"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "--version" {
		fmt.Fprintf(stdout, "knowledge-guard %s\n", buildinfo.Version())
		return 0
	}
	fmt.Fprintln(stderr, usage)
	return 2
}
