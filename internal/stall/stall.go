// Package stall limits the effect of a defect in Go 1.26 and 1.27:
// https://go.dev/issue/81759.
//
// The garbage collector stops all goroutines for a moment. It can miss one that
// just enters a system call, and then it waits for the end of that call. An MCP
// server reads its next message in a system call, and the client sends none
// before it has the answer, so both wait. After up to a minute, a thread of the
// Go runtime wakes up and ends this.
//
// Remove this package when go.mod needs a release of Go with the correction.
package stall

import "time"

// Limit keeps a timer pending until the program ends. The thread of the runtime
// sleeps no longer than to the next timer, so a stall ends after about 0.1 s.
func Limit() {
	go func() {
		for range time.Tick(100 * time.Millisecond) {
		}
	}()
}
