//go:build race

package check_test

import "time"

// The race detector makes the code more than 10 times slower.
func init() { timeLimit = 100 * time.Second }
