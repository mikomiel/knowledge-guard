//go:build !linux

// Command measure needs the memory data of Linux. See main.go.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "measure: this program runs on Linux only")
	os.Exit(2)
}
