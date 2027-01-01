// Package httpserver serves MCP over HTTP to callers that know the token.
package httpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	path         = "/mcp"
	maxBody      = 1 << 20
	maxRequests  = 16 // Each search opens the index, so this bounds the memory.
	shutdownTime = 5 * time.Second
)

// Options say where to listen and whom to serve.
type Options struct {
	Address   string   // host:port. An empty host is 127.0.0.1.
	Token     string   // the token itself
	TokenFile string   // the file with the token, which wins over Token
	Origins   []string // the browser origins that may call, such as https://example.org
}

// Serve answers MCP requests until ctx ends, which is not an error.
func Serve(ctx context.Context, server *mcp.Server, options Options, log *slog.Logger) error {
	token, err := options.waitForToken(ctx)
	if err != nil {
		return err
	}
	if token == "" {
		return nil // ctx has ended.
	}
	for _, origin := range options.Origins {
		if !validOrigin(origin) {
			return fmt.Errorf("the origin %q is not valid. Write it as a browser sends it, such as https://example.org or http://localhost:3000, without a default port", origin)
		}
	}
	host, port, err := net.SplitHostPort(options.Address)
	if err != nil {
		return err
	}
	if port == "" {
		return errors.New("the address has no port. Port 0 takes a free one")
	}
	if host == "" {
		host = "127.0.0.1" // For Go, an empty host means all interfaces.
	}
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return err
	}
	log.Info("serving MCP over HTTP", "address", listener.Addr().String())
	return serve(ctx, listener, newServer(newHandler(server, token, options.Origins, log), log), shutdownTime)
}

// validOrigin refuses what no browser sends, because it would never match.
func validOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme == "" || u.Host == "" || u.Scheme+"://"+u.Host != origin || strings.HasSuffix(origin, ":") {
		return false
	}
	switch u.Scheme + ":" + u.Port() {
	case "http:80", "https:443": // A browser leaves out the default port.
		return false
	}
	return !strings.ContainsFunc(origin, func(r rune) bool { return r > '~' || r == '*' || 'A' <= r && r <= 'Z' })
}

func newServer(handler http.Handler, log *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      2 * time.Minute, // It also covers the search.
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelError),
		// Without this, "OPTIONS *" gets an answer before the checks.
		DisableGeneralOptionsHandler: true,
	}
}

// serve gives running requests the time grace to end after the end of ctx.
func serve(ctx context.Context, listener net.Listener, server *http.Server, grace time.Duration) error {
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	limit, cancel := context.WithTimeout(context.WithoutCancel(ctx), grace)
	defer cancel()
	err := server.Shutdown(limit)
	if errors.Is(err, context.DeadlineExceeded) {
		err = server.Close() // The tools only read, so nothing is lost.
	}
	<-failed
	return err
}
