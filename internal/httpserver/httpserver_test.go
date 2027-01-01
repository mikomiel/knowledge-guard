package httpserver

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mikomiel/lorecite/internal/read"
	"github.com/mikomiel/lorecite/internal/search"
	"github.com/mikomiel/lorecite/internal/server"
)

const (
	token  = "not-a-secret-only-for-the-tests!" // The shortest token that is allowed.
	origin = "https://app.example.org"
	call   = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_knowledge","arguments":{"query":"ferry"}}}`
)

type finder = func(context.Context, string) (search.Answer, error)

func handler(t *testing.T, find finder) http.Handler {
	t.Helper()
	log := slog.New(slog.NewTextHandler(t.Output(), nil))
	return newHandler(server.New(find, nil, nil, nil, log), token, []string{origin}, log)
}

func request(t *testing.T, method, url, body string) *http.Request {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	return r
}

func send(t *testing.T, r *http.Request) (*http.Response, string) {
	t.Helper()
	response, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response, string(body)
}

func TestRequests(t *testing.T) {
	t.Parallel()
	long := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"a":"` + strings.Repeat("a", maxBody) + `"}}`
	header := func(name string, values ...string) func(*http.Request) {
		return func(r *http.Request) { r.Header[name] = values }
	}
	for _, tc := range []struct {
		name   string
		change func(*http.Request)
		method string // default POST
		path   string // default /mcp
		body   string // default call
		status int
		runs   bool // the tool runs
	}{
		{name: "right token", status: 200, runs: true},
		{name: "scheme in another case", change: header("Authorization", "bEARER  "+token), status: 200, runs: true},
		{name: "allowed origin", change: header("Origin", origin), status: 200, runs: true},
		{name: "no token", change: header("Authorization"), status: 401},
		{name: "wrong token", change: header("Authorization", "Bearer "+token+"x"), status: 401},
		{name: "part of the token", change: header("Authorization", "Bearer "+token[:31]), status: 401},
		{name: "empty token", change: header("Authorization", "Bearer "), status: 401},
		{name: "only the token", change: header("Authorization", token), status: 401},
		{name: "other scheme", change: header("Authorization", "Basic "+token), status: 401},
		{name: "two tokens", change: header("Authorization", "Bearer "+token, "Bearer "+token), status: 401},
		{name: "token in the address", change: header("Authorization"), path: "/mcp?access_token=" + token, status: 401},
		{name: "other origin", change: header("Origin", "https://evil.example.org"), status: 403},
		{name: "origin null", change: header("Origin", "null"), status: 403},
		{name: "empty origin", change: header("Origin", ""), status: 403},
		{name: "two origins", change: header("Origin", origin, origin), status: 403},
		{name: "other host on loopback", change: func(r *http.Request) { r.Host = "evil.example.org" }, status: 403},
		{name: "other path", path: "/", status: 404},
		{name: "path below", path: "/mcp/", status: 404},
		{name: "other path without a token", path: "/", change: header("Authorization"), status: 401},
		{name: "GET", method: "GET", status: 405},
		{name: "DELETE", method: "DELETE", status: 405},
		{name: "OPTIONS without an origin", method: "OPTIONS", change: header("Authorization"), status: 401},
		{name: "long body", body: long, status: 413},
		{name: "long body without a length", body: long, change: func(r *http.Request) { r.ContentLength = -1 }, status: 413},
		{name: "two messages", body: call + "\n" + call, status: 400},
		{name: "text after the message", body: call + " xyz", status: 400},
		{name: "half a message", body: call[:len(call)-1], status: 400},
		{name: "white space around the message", body: "\r\n\t " + call + " \n\n", status: 200, runs: true},
		{name: "emoji", body: strings.Replace(call, "ferry", "⛴️ 😀", 1), status: 200, runs: true},
		{name: "escaped surrogate pair", body: strings.Replace(call, "ferry", `\ud83d\ude00`, 1), status: 200, runs: true},
		{name: "half of a surrogate pair, which the tool refuses", body: strings.Replace(call, "ferry", `ferry \ud83d`, 1), status: 200},
		{name: "batch", body: " \n[" + call + "]", status: 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ran := make(chan struct{}, 1)
			web := httptest.NewServer(handler(t, func(context.Context, string) (search.Answer, error) {
				ran <- struct{}{}
				return search.Answer{}, nil
			}))
			defer web.Close()
			method, path, body := tc.method, tc.path, tc.body
			if method == "" {
				method = "POST"
			}
			if path == "" {
				path = "/mcp"
			}
			if body == "" {
				body = call
			}
			r := request(t, method, web.URL+path, body)
			if tc.change != nil {
				tc.change(r)
			}
			response, answer := send(t, r)
			if response.StatusCode != tc.status || (len(ran) == 1) != tc.runs {
				t.Errorf("status %d, tool ran %t, want %d and %t: %s", response.StatusCode, len(ran) == 1, tc.status, tc.runs, answer)
			}
			if strings.Contains(answer, token[:16]) {
				t.Errorf("the answer holds the token: %s", answer)
			}
			if got := response.Header.Get("WWW-Authenticate"); (got == "Bearer") != (tc.status == 401) {
				t.Errorf("WWW-Authenticate = %q", got)
			}
			want := ""
			if tc.name == "allowed origin" {
				want = origin
			}
			if got := response.Header.Get("Access-Control-Allow-Origin"); got != want {
				t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, want)
			}
		})
	}
}

func TestPreflight(t *testing.T) {
	t.Parallel()
	web := httptest.NewServer(handler(t, nil))
	defer web.Close()
	for _, tc := range []struct {
		origin, path string
		status       int
	}{
		{origin, "/mcp", 204},
		{origin, "/", 401},
		{"https://evil.example.org", "/mcp", 403},
	} {
		r := request(t, "OPTIONS", web.URL+tc.path, "")
		r.Header = http.Header{
			"Origin":                         {tc.origin},
			"Access-Control-Request-Method":  {"POST"},
			"Access-Control-Request-Headers": {"authorization,content-type,mcp-protocol-version"},
		}
		response, _ := send(t, r)
		if response.StatusCode != tc.status {
			t.Errorf("%s from %s: status %d, want %d", tc.path, tc.origin, response.StatusCode, tc.status)
		}
		allowed := response.Header.Get("Access-Control-Allow-Headers")
		if tc.status != 204 {
			if allowed != "" {
				t.Errorf("%s from %s: allowed headers %q, want none", tc.path, tc.origin, allowed)
			}
			continue
		}
		if response.Header.Get("Access-Control-Allow-Origin") != origin ||
			response.Header.Get("Access-Control-Allow-Methods") != "POST" ||
			!strings.Contains(allowed, "Authorization, Content-Type, Mcp-Protocol-Version") {
			t.Errorf("headers = %v", response.Header)
		}
	}
}

func TestRequestsAtTheSameTime(t *testing.T) {
	t.Parallel()
	started, release := make(chan struct{}), make(chan struct{})
	web := httptest.NewServer(handler(t, func(context.Context, string) (search.Answer, error) {
		started <- struct{}{}
		<-release
		return search.Answer{}, nil
	}))
	defer web.Close()
	statuses := make(chan int, maxRequests)
	for range maxRequests {
		r := request(t, "POST", web.URL+"/mcp", call)
		go func() {
			response, err := http.DefaultTransport.RoundTrip(r)
			if err != nil {
				statuses <- 0
				return
			}
			response.Body.Close()
			statuses <- response.StatusCode
		}()
	}
	for range maxRequests {
		<-started
	}
	response, _ := send(t, request(t, "POST", web.URL+"/mcp", call))
	if response.StatusCode != 503 || response.Header.Get("Retry-After") == "" {
		t.Errorf("one request more: status %d, Retry-After %q", response.StatusCode, response.Header.Get("Retry-After"))
	}
	close(release)
	for range maxRequests {
		if status := <-statuses; status != 200 {
			t.Errorf("status %d, want 200", status)
		}
	}
	go func() { <-started }()
	if response, _ := send(t, request(t, "POST", web.URL+"/mcp", call)); response.StatusCode != 200 {
		t.Errorf("after the others: status %d, want 200", response.StatusCode)
	}
}

// start runs a server and returns its address, the function that stops it and its result.
func start(t *testing.T, web *http.Server, grace time.Duration) (string, context.CancelFunc, <-chan error) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	t.Cleanup(stop)
	ended := make(chan error, 1)
	go func() { ended <- serve(ctx, listener, web, grace) }()
	return listener.Addr().String(), stop, ended
}

func TestSlowClient(t *testing.T) {
	t.Parallel()
	web := newServer(handler(t, nil), slog.New(slog.DiscardHandler))
	if web.ReadHeaderTimeout <= 0 || web.ReadTimeout <= 0 || web.WriteTimeout <= 0 || web.IdleTimeout <= 0 || web.MaxHeaderBytes <= 0 {
		t.Errorf("a limit is missing: %+v", web)
	}
	web.ReadHeaderTimeout = 50 * time.Millisecond
	address, _, _ := start(t, web, time.Second)
	connection, err := new(net.Dialer).DialContext(t.Context(), "tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	if _, err := io.WriteString(connection, "POST /mcp HTTP/1.1\r\nHost: localhost\r\n"); err != nil {
		t.Fatal(err)
	}
	if err := connection.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(connection); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Error("the server keeps the connection of a client that does not end its headers")
	}
}

func TestLongHeaders(t *testing.T) {
	t.Parallel()
	address, _, _ := start(t, newServer(handler(t, nil), slog.New(slog.DiscardHandler)), time.Second)
	r := request(t, "POST", "http://"+address+"/mcp", call)
	r.Header.Set("X-Long", strings.Repeat("a", 32<<10))
	if response, _ := send(t, r); response.StatusCode != 431 {
		t.Errorf("status %d, want 431", response.StatusCode)
	}
}

func TestErrorsOfTheServerAreLogged(t *testing.T) {
	t.Parallel()
	log := make(lines, 10)
	broken := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("broken") })
	address, _, _ := start(t, newServer(broken, slog.New(slog.NewTextHandler(log, nil))), time.Second)
	if response, err := http.DefaultTransport.RoundTrip(request(t, "POST", "http://"+address, call)); err == nil {
		response.Body.Close()
		t.Error("the handler did not panic")
	}
	if line := <-log; !strings.Contains(line, "level=ERROR") || !strings.Contains(line, "broken") {
		t.Errorf("log = %q", line)
	}
}

// A search must not hold its place for a client that went away.
func TestClientThatGoesAway(t *testing.T) {
	t.Parallel()
	started, ended, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	web := httptest.NewServer(handler(t, func(ctx context.Context, _ string) (search.Answer, error) {
		close(started)
		select {
		case <-ctx.Done():
			close(ended)
		case <-release:
		}
		return search.Answer{}, ctx.Err()
	}))
	defer web.Close()
	defer close(release)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: web.URL + "/mcp",
		HTTPClient: &http.Client{Transport: withToken{}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	ctx, leave := context.WithCancel(t.Context())
	go func() {
		<-started
		leave()
	}()
	if _, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "search_knowledge", Arguments: map[string]any{"query": "ferry"}}); err == nil {
		t.Error("the call ended without an error")
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("the search still runs")
	}
}

type withToken struct{}

func (withToken) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+token)
	return http.DefaultTransport.RoundTrip(r)
}

// net/http answers this request itself when it is not told otherwise.
func TestOptionsForTheServer(t *testing.T) {
	t.Parallel()
	address, _, _ := start(t, newServer(handler(t, nil), slog.New(slog.DiscardHandler)), time.Second)
	r := request(t, "OPTIONS", "http://"+address, "")
	r.URL.Opaque = "*"
	r.Header.Del("Authorization")
	if response, _ := send(t, r); response.StatusCode != 401 {
		t.Errorf("status %d, want 401", response.StatusCode)
	}
}

func TestShutdown(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		grace time.Duration
		ends  bool // the call ends before the server
	}{
		{"running call", time.Minute, true},
		{"call without an end", 50 * time.Millisecond, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			started, release := make(chan struct{}), make(chan struct{})
			web := newServer(handler(t, func(context.Context, string) (search.Answer, error) {
				close(started)
				<-release
				return search.Answer{}, nil
			}), slog.New(slog.DiscardHandler))
			stopping := make(chan struct{})
			web.RegisterOnShutdown(func() { close(stopping) })
			address, stop, ended := start(t, web, tc.grace)
			status := make(chan int, 1)
			r := request(t, "POST", "http://"+address+"/mcp", call)
			go func() {
				response, err := http.DefaultTransport.RoundTrip(r)
				if err != nil {
					status <- 0
					return
				}
				response.Body.Close()
				status <- response.StatusCode
			}()
			<-started
			stop()
			<-stopping
			if tc.ends {
				close(release)
			} else {
				defer close(release)
			}
			if err := <-ended; err != nil {
				t.Errorf("serve() = %v, want nil", err)
			}
			if got := <-status; (got == 200) != tc.ends {
				t.Errorf("status of the running call = %d", got)
			}
		})
	}
}

// The SDK client always sends arguments, so this needs a message of its own.
func TestCallWithoutArguments(t *testing.T) {
	t.Parallel()
	log := slog.New(slog.NewTextHandler(t.Output(), nil))
	status := func(context.Context) (read.Status, error) { return read.Status{BuiltAt: "2026-01-02T03:04:05Z"}, nil }
	web := httptest.NewServer(newHandler(server.New(nil, nil, nil, status, log), token, nil, log))
	defer web.Close()
	for tool, want := range map[string]string{"index_status": "2026-01-02T03:04:05Z", "search_knowledge": "The arguments are not valid"} {
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + tool + `"}}`
		if response, answer := send(t, request(t, "POST", web.URL+"/mcp", body)); response.StatusCode != 200 || !strings.Contains(answer, want) {
			t.Errorf("%s: status %d, answer %s, want %q", tool, response.StatusCode, answer, want)
		}
	}
}

func TestServeRefuses(t *testing.T) {
	t.Parallel()
	file := func(text string) string {
		name := filepath.Join(t.TempDir(), "token")
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	for _, tc := range []struct {
		name    string
		options Options
		want    string
	}{
		{"no token", Options{}, "needs a token"},
		{"wrong file beside a right variable", Options{Token: token, TokenFile: file(token[:31])}, "in the token file has fewer than 32"},
		{"empty file beside a right variable", Options{Token: token, TokenFile: file("")}, "in the token file has fewer than 32"},
		{"no file beside a right variable", Options{Token: token, TokenFile: filepath.Join(t.TempDir(), "gone")}, "read the token file"},
		{"short token", Options{Token: token[:31]}, "fewer than 32"},
		{"space inside", Options{Token: token + " " + token}, "white space"},
		{"line end in the variable", Options{Token: token + "\n"}, "white space"},
		{"control character", Options{Token: token + "\x00"}, "white space"},
		{"not ASCII", Options{Token: token + "ł"}, "ASCII"},
		{"empty file", Options{TokenFile: file("\n")}, "fewer than 32"},
		{"short token in a file", Options{TokenFile: file(token[:31] + " \r\n")}, "fewer than 32"},
		{"two lines", Options{TokenFile: file(token + "\n" + token)}, "white space"},
		{"large file", Options{TokenFile: file(strings.Repeat(token, 200))}, "larger than"},
		{"directory", Options{TokenFile: t.TempDir()}, "read the token file"},
		{"token as the path", Options{TokenFile: token}, "read the token file"},
		{"placeholder", Options{Token: "${NOT_A_SECRET_ONLY_FOR_THE_TESTS}"}, "in LORECITE_TOKEN holds the name of a variable"},
		{"placeholder in a file", Options{TokenFile: file("${NOT_A_SECRET_ONLY_FOR_THE_TESTS}\n")}, "in the token file holds the name of a variable"},
		{"no port", Options{Token: token, Address: "127.0.0.1"}, "missing port"},
		{"empty port", Options{Token: token, Address: "127.0.0.1:"}, "no port"},
		{"any origin", Options{Token: token, Address: "127.0.0.1:0", Origins: []string{"*"}}, "origin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var log strings.Builder
			err := Serve(ctx, server.New(nil, nil, nil, nil, slog.New(slog.DiscardHandler)), tc.options, slog.New(slog.NewTextHandler(&log, nil)))
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), token[:16]) {
				t.Errorf("Serve() = %v, want an error with %q and without the token", err, tc.want)
			}
			if log.Len() > 0 {
				t.Errorf("log = %q, want none", &log)
			}
		})
	}
}

func TestTokenFile(t *testing.T) {
	t.Parallel()
	name := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(name, []byte(token+" \r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The file wins: a shell of a client can have the variable set too.
	for _, variable := range []string{"", strings.Repeat("v", minToken)} {
		if got, err := (Options{Token: variable, TokenFile: name}).token(); got != token || err != nil {
			t.Errorf("token() with the variable %q = %q, %v", variable, got, err)
		}
	}
}

func TestPlaceholder(t *testing.T) {
	t.Parallel()
	const name = "A_LONG_NAME_OF_A_VARIABLE_0123456789"
	for _, text := range []string{
		"${" + name + "}", "${env:" + name + "}", "${" + name + ":-default}", "{env:" + name + "}", "$" + name, "%" + name + "%",
		"Bearer${" + name + "}", token + "${X}", "Bearer${X:-/a/b+c=0123456789}", "a${" + name + "-/tmp/x}b", "Bearer${{secrets." + name + "}}", "${LORECITE_TOKEN}",
		"${" + name + ":-a/b+c=default}", "${" + name + ":?unset!}", "${{secrets." + name + "}}", "{{" + name + "}}", "$env:" + name,
	} {
		_, err := Options{Token: text}.token()
		if err == nil || !strings.Contains(err.Error(), "name of a variable") {
			t.Errorf("token() of %q: %v", text, err)
		} else if strings.Contains(err.Error(), name) || strings.Contains(err.Error(), "${") {
			t.Errorf("the message holds a part of the token: %v", err)
		}
	}
	// Random tokens of a password manager have such characters too.
	for _, text := range []string{
		token, token + "$", "$" + token, "%" + token + "%", "{" + token + "}", token + "${", token + "${}", token + "${9}", token + "$x{y}", token + "$NAME", token + "%41%", token + "{{x}}", "{{" + token, "$env:" + token + "/",
	} {
		if got, err := (Options{Token: text}).token(); got != text || err != nil {
			t.Errorf("token() of %q = %q, %v", text, got, err)
		}
	}
}

func TestValidOrigin(t *testing.T) {
	t.Parallel()
	for _, good := range []string{origin, "http://localhost:3000", "http://[::1]:3000", "chrome-extension://abc", "http://localhost:443"} {
		if !validOrigin(good) {
			t.Errorf("validOrigin(%q) = false", good)
		}
	}
	for _, bad := range []string{"", "*", "null", "app.example.org", origin + "/", "https://*.example.org", "https://a@example.org", "HTTPS://app.example.org", "file://",
		origin + ":443", "http://localhost:80", origin + ":", "https://ł.example.org"} {
		if validOrigin(bad) {
			t.Errorf("validOrigin(%q) = true", bad)
		}
	}
}

type lines chan string

func (l lines) Write(line []byte) (int, error) {
	l <- string(line)
	return len(line), nil
}

func TestDefaultAddress(t *testing.T) {
	t.Parallel()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	log, ended := make(lines, 10), make(chan error, 1)
	go func() {
		ended <- Serve(ctx, server.New(nil, nil, nil, nil, slog.New(slog.DiscardHandler)), Options{Address: ":0", Token: token}, slog.New(slog.NewTextHandler(log, nil)))
	}()
	select {
	case line := <-log:
		if !strings.Contains(line, "address=127.0.0.1:") {
			t.Errorf("log = %q, want an address on 127.0.0.1", line)
		}
	case err := <-ended:
		t.Fatalf("Serve() = %v", err)
	}
	stop()
	if err := <-ended; err != nil {
		t.Errorf("Serve() = %v, want nil", err)
	}
}
