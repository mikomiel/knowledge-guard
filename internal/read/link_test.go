package read_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mikomiel/knowledge-guard/internal/config"
	"github.com/mikomiel/knowledge-guard/internal/index"
	"github.com/mikomiel/knowledge-guard/internal/policy"
	"github.com/mikomiel/knowledge-guard/internal/read"
	"github.com/mikomiel/knowledge-guard/internal/source"
)

// After the index, a document and the directory of another one become links that
// lead out of the source. No read and no later index takes the text behind them.
func TestLinkAfterTheIndex(t *testing.T) {
	t.Parallel()
	root, outside := t.TempDir(), t.TempDir()
	dir, path := filepath.Join(root, "source"), filepath.Join(root, "index.db")
	for name, text := range map[string]string{
		filepath.Join(dir, "a.md"): "insidefile\n", filepath.Join(dir, "sub", "b.md"): "insidedirectory\n",
		filepath.Join(outside, "a.md"): "outsidetext\n", filepath.Join(outside, "b.md"): "outsidetext\n",
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rules := newPolicy(t)
	build := func() []byte {
		t.Helper()
		_, files, err := source.Read(t.Context(), config.Source{Path: dir})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := index.Build(t.Context(), path, fingerprint, time.Now(), rules, []index.Source{{Name: "vault", Files: files}}); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if data := build(); !bytes.Contains(data, []byte("insidefile")) {
		t.Fatal("the index file does not hold the text as it is, so a search of its bytes shows nothing")
	}

	for link, target := range map[string]string{"a.md": filepath.Join(outside, "a.md"), "sub": outside} {
		if err := os.RemoveAll(filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Skipf("no symbolic links here: %v", err)
		}
	}
	r := read.New(path, fingerprint, rules)
	documents := map[string]string{"vault/a.md": "insidefile\n", "vault/sub/b.md": "insidedirectory\n"}
	for document, want := range documents {
		if got := *mustRead(t, r, read.Request{Document: document, Mode: "full"}).Text; got != want {
			t.Errorf("%s before the next index: %q, want %q", document, got, want)
		}
	}

	if data := build(); bytes.Contains(data, []byte("outsidetext")) {
		t.Error("the index file holds text from outside the source")
	}
	for document := range documents {
		if _, err := r.Read(t.Context(), read.Request{Document: document}); !errors.Is(err, policy.ErrNotFound) {
			t.Errorf("%s after the next index: error %v, want ErrNotFound", document, err)
		}
	}
}
