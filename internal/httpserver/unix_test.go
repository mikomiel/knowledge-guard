//go:build unix

package httpserver

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mikomiel/lorecite/internal/server"
)

func TestTokenFileWithoutAWriter(t *testing.T) {
	t.Parallel()
	name := filepath.Join(t.TempDir(), "token")
	if err := syscall.Mkfifo(name, 0o600); err != nil {
		t.Skip("no FIFO here: ", err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	serve := func() <-chan error {
		log := slog.New(slog.DiscardHandler)
		ended := make(chan error, 1)
		go func() { ended <- Serve(ctx, server.New(nil, nil, nil, nil, log), Options{TokenFile: name}, log) }()
		return ended
	}
	wait := func(ended <-chan error) error {
		select {
		case err := <-ended:
			return err
		case <-time.After(10 * time.Second):
			t.Fatal("the server still waits")
			return nil
		}
	}

	// A writer can come late, as in <(pass show token).
	ended := serve()
	select {
	case err := <-ended:
		t.Fatalf("Serve() = %v before there is a writer", err)
	case <-time.After(50 * time.Millisecond):
	}
	if err := os.WriteFile(name, []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := wait(ended); err == nil || !strings.Contains(err.Error(), "fewer than 32") {
		t.Errorf("Serve() = %v, want the error about the token of the writer", err)
	}

	ended = serve()
	stop()
	if err := wait(ended); err != nil {
		t.Errorf("Serve() = %v after a signal, want nil", err)
	}
}
