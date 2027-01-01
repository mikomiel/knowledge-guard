package httpserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"unicode"
)

const (
	// TokenVariable is the environment variable that can hold the token.
	TokenVariable = "LORECITE_TOKEN"

	minToken     = 32
	maxTokenFile = 4 << 10
)

// placeholder finds a variable that a client or a shell did not replace. The first
// three forms, such as ${NAME:-default}, ${{...}} and {env:NAME}, count also inside a
// longer text, because the text around them is as public. The others count only as
// the whole token: ${...} and {{...}} with any content, $NAME, $env:NAME and %NAME%.
// A random token can hold a lone $, % or {, so none of them is enough.
var placeholder = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*([:.?+=-][^}]*)?\}|\$\{\{.*\}\}|\{env:[A-Za-z0-9_]+\}|` +
	`^(\$\{.*\}|\{\{.*\}\}|\$(env:)?[A-Za-z_][A-Za-z0-9_]*|%[A-Za-z_][A-Za-z0-9_]*%)$`)

// token returns the token. No error holds a part of it.
func (o Options) token() (string, error) {
	token, origin := o.Token, TokenVariable
	// The flag wins over the variable: a shell that has the variable for a client
	// can also start the server.
	switch {
	case o.TokenFile != "":
		var err error
		if token, err = readToken(o.TokenFile); err != nil {
			return "", fmt.Errorf("read the token file: %w", err)
		}
		origin = "the token file"
	case token == "":
		return "", errors.New("MCP over HTTP needs a token. Set " + TokenVariable + " or use --token-file")
	}
	// An HTTP header carries other characters not at all or in more than one way.
	if strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", fmt.Errorf("the token in %s holds white space or another character that is not visible ASCII", origin)
	}
	// Everybody who reads the settings of a client knows this text. The check comes
	// before the length, because its message names the real cause.
	if placeholder.MatchString(token) {
		return "", fmt.Errorf("the token in %s holds the name of a variable in place of its value. Probably the program that should replace it did not, or the variable is not set there", origin)
	}
	if len(token) < minToken {
		return "", fmt.Errorf("the token in %s has fewer than %d characters", origin, minToken)
	}
	return token, nil
}

// waitForToken returns an empty token when ctx ends first. The token file can be a
// FIFO, and opening one waits for its writer without an end.
func (o Options) waitForToken(ctx context.Context) (string, error) {
	type result struct {
		token string
		err   error
	}
	done := make(chan result, 1) // Nobody may be there to take it.
	go func() {
		token, err := o.token()
		done <- result{token, err}
	}()
	select {
	case r := <-done:
		return r.token, r.err
	case <-ctx.Done():
		return "", nil
	}
}

func readToken(name string) (string, error) {
	file, err := os.Open(name)
	if err != nil {
		return "", withoutPath(err)
	}
	defer file.Close() // Nothing was written.
	data, err := io.ReadAll(io.LimitReader(file, maxTokenFile+1))
	if err != nil {
		return "", withoutPath(err)
	}
	if len(data) > maxTokenFile {
		return "", fmt.Errorf("it is larger than %d bytes", maxTokenFile)
	}
	return strings.TrimRightFunc(string(data), unicode.IsSpace), nil
}

// withoutPath protects a caller who wrote the token where the path belongs.
func withoutPath(err error) error {
	if e, ok := errors.AsType[*fs.PathError](err); ok {
		return e.Err
	}
	return err
}
