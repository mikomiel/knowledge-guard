//go:build linux

package main

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestReferenceQuality is the gate of the required CI job for the search quality.
func TestReferenceQuality(t *testing.T) {
	for _, dir := range []string{"cmd", "internal", filepath.Join("tests", "contract")} {
		// "go test" caches a pass by the files that the test itself looks at.
		err := filepath.WalkDir(filepath.Join("..", "..", "..", dir), func(_ string, _ fs.DirEntry, err error) error { return err })
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		if _, err := os.Stat(filepath.Join("..", "..", "..", name)); err != nil {
			t.Fatal(err)
		}
	}
	binary := filepath.Join(t.TempDir(), "knowledge-guard")
	if output, err := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", binary, "../../../cmd/knowledge-guard").CombinedOutput(); err != nil {
		t.Fatalf("build the program: %v\n%s", err, output)
	}
	contract, err := filepath.Abs(filepath.Join("..", "..", "contract"))
	if err != nil {
		t.Fatal(err)
	}
	m := &measurement{
		program: program{path: binary, env: []string{"PATH=" + os.Getenv("PATH")},
			timeouts: timeouts{index: 20 * time.Second, start: 20 * time.Second, call: 20 * time.Second, stop: 5 * time.Second}},
		contract: contract, report: &report{},
	}
	if err := m.searchContract(t.Context()); err != nil {
		t.Fatal(err)
	}
	m.report.judge()
	for _, x := range m.report.Rows {
		if (x.Measure == recall || x.Measure == exact) && x.Verdict != ok && x.Verdict != aboveTarget {
			t.Errorf("%s: %s (%s)", x.Measure, x.Verdict, x.shownValue())
		}
	}
	v := m.report.Contract
	t.Logf("recall@5 %v, MRR %v, below the baseline: %s; wrong identifiers: %s", v.Recall, v.MRR, v.below(), v.wrong())
}
