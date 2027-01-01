package httpserver

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// newHandler lets a request reach the MCP server only after all checks.
func newHandler(server *mcp.Server, token string, origins []string, log *slog.Logger) http.Handler {
	// The handler of the SDK also refuses another Host than localhost on a
	// loopback address, against DNS rebinding.
	next := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		Stateless:                    true, // The tools need no session, so nothing stays in memory.
		JSONResponse:                 true,
		Logger:                       log,
		PropagateRequestCancellation: true,
	})
	want := sha256.Sum256([]byte(token))
	running := make(chan struct{}, maxRequests)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sent := r.Header.Values("Origin"); len(sent) > 0 {
			if len(sent) > 1 || !slices.Contains(origins, sent[0]) {
				http.Error(w, "The origin is not allowed", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", sent[0])
			w.Header().Set("Vary", "Origin")
			// A browser asks this before the real request, and without the token.
			if r.Method == http.MethodOptions && r.URL.Path == path && r.Header.Get("Access-Control-Request-Method") != "" {
				w.Header().Set("Access-Control-Allow-Methods", http.MethodPost)
				w.Header().Set("Access-Control-Allow-Headers",
					"Authorization, Content-Type, Mcp-Protocol-Version, Mcp-Method, Mcp-Name, Mcp-Session-Id")
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		if !authorized(r.Header.Values("Authorization"), want) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "The token is missing or wrong", http.StatusUnauthorized)
			return
		}
		if r.URL.Path != path {
			http.NotFound(w, r)
			return
		}

		select {
		case running <- struct{}{}:
			defer func() { <-running }()
		default:
			w.Header().Set("Retry-After", "1")
			http.Error(w, "Too many requests run at the same time", http.StatusServiceUnavailable)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
			http.Error(w, "The request is too large", http.StatusRequestEntityTooLarge)
			return
		}
		if err != nil {
			http.Error(w, "The request cannot be read", http.StatusBadRequest)
			return
		}
		// Only MCP 2025-03-26 has batches. One batch could hold thousands of calls,
		// and so it would go around the limit above.
		if bytes.HasPrefix(bytes.TrimLeft(body, " \t\r\n"), []byte("[")) {
			http.Error(w, "Send one message in each request, not a batch", http.StatusBadRequest)
			return
		}
		// The SDK reads only the first value and ignores the rest.
		if !json.Valid(body) {
			http.Error(w, "The body must be exactly one JSON message", http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		next.ServeHTTP(w, r)
	})
}

func authorized(headers []string, want [sha256.Size]byte) bool {
	if len(headers) != 1 {
		return false
	}
	scheme, token, _ := strings.Cut(headers[0], " ")
	got := sha256.Sum256([]byte(strings.TrimLeft(token, " ")))
	return strings.EqualFold(scheme, "Bearer") && subtle.ConstantTimeCompare(got[:], want[:]) == 1
}
