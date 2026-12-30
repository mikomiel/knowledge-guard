package main

import (
	"strings"
	"testing"

	"github.com/mikomiel/knowledge-guard/internal/buildinfo"
)

func TestRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		args   []string
		code   int
		stdout string
		stderr string
	}{
		{name: "version", args: []string{"--version"}, stdout: "knowledge-guard " + buildinfo.Version() + "\n"},
		{name: "no arguments", code: 2, stderr: usage + "\n"},
		{name: "unknown command", args: []string{"serve"}, code: 2, stderr: usage + "\n"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr strings.Builder
			if code := run(tc.args, &stdout, &stderr); code != tc.code {
				t.Errorf("run() = %d, want %d", code, tc.code)
			}
			if got := stdout.String(); got != tc.stdout {
				t.Errorf("stdout = %q, want %q", got, tc.stdout)
			}
			if got := stderr.String(); got != tc.stderr {
				t.Errorf("stderr = %q, want %q", got, tc.stderr)
			}
		})
	}
}
