package httpserver

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"unicode"
)

const (
	// TokenVariable is the environment variable that can hold the token.
	TokenVariable = "KNOWLEDGE_GUARD_TOKEN"

	minToken     = 32
	maxTokenFile = 4 << 10
)

// token returns the token. No error holds a part of it.
func (o Options) token() (string, error) {
	token, origin := o.Token, TokenVariable
	switch {
	case token != "" && o.TokenFile != "":
		return "", errors.New("the token comes from " + TokenVariable + " and from --token-file. Use only one of them")
	case token == "" && o.TokenFile == "":
		return "", errors.New("MCP over HTTP needs a token. Set " + TokenVariable + " or use --token-file")
	case o.TokenFile != "":
		var err error
		if token, err = readToken(o.TokenFile); err != nil {
			return "", fmt.Errorf("read the token file: %w", err)
		}
		origin = "the token file"
	}
	// An HTTP header carries other characters not at all or in more than one way.
	if strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", fmt.Errorf("the token in %s holds white space or another character that is not visible ASCII", origin)
	}
	if len(token) < minToken {
		return "", fmt.Errorf("the token in %s has fewer than %d characters", origin, minToken)
	}
	return token, nil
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
