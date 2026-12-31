//go:build race

package doc_test

import "time"

// The race detector makes the code more than 10 times slower.
func init() { timeLimit = 30 * time.Second }
