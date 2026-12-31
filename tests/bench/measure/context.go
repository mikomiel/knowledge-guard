//go:build linux

package main

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// contextValues compares what an agent loads for the same questions: the whole
// file, or the answer of the search and the section that it found.
type contextValues struct {
	Group        string `json:"group"`
	Questions    int    `json:"questions"`
	WholeBytes   int64  `json:"whole_file_bytes"`
	SearchBytes  int64  `json:"search_bytes"`
	SectionBytes int64  `json:"section_bytes"`
}

func (v *contextValues) add(whole, search, section int64) {
	v.Questions++
	v.WholeBytes += whole
	v.SearchBytes += search
	v.SectionBytes += section
}

// saved is below 0 when search and section are larger than the file.
func (v contextValues) saved() float64 {
	return 1 - float64(v.SearchBytes+v.SectionBytes)/float64(v.WholeBytes)
}

// sizeGroups are upper limits of the size of the whole file.
var sizeGroups = []struct {
	name  string
	below int64
}{
	{"files under 8 KiB", 8 << 10},
	{"files from 8 to 16 KiB", 16 << 10},
	{"files from 16 KiB", 1 << 62},
}

// textBytes counts the text of a reply once. The structured content repeats it.
func textBytes(reply *mcp.CallToolResult) (size int64) {
	for _, content := range reply.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			size += int64(len(text.Text))
		}
	}
	return size
}

// readSection reads all parts of the section that a citation names.
func (m *measurement) readSection(ctx context.Context, s *server, source string) (size int64, err error) {
	arguments := map[string]any{"document": source}
	if !strings.Contains(source, "#") {
		arguments["mode"] = "full" // The text before the first heading has no locator.
	}
	for {
		reply, _, err := s.call(ctx, "get_document", arguments)
		if err != nil {
			return 0, err
		}
		data, err := json.Marshal(reply.StructuredContent)
		if err != nil {
			return 0, err
		}
		var part struct {
			Text       *string `json:"text"`
			NextOffset int     `json:"next_offset"`
		}
		if err := json.Unmarshal(data, &part); err != nil || reply.IsError || part.Text == nil {
			return 0, fmt.Errorf("get_document %s: %w: no text", source, errInvalid)
		}
		size += textBytes(reply)
		if last, _ := arguments["offset"].(int); part.NextOffset <= last {
			return size, nil
		}
		arguments["offset"] = part.NextOffset
	}
}

// saveContext reads the first result of each query of the generated corpus.
func (m *measurement) saveContext(ctx context.Context) error {
	s, err := m.program.start(ctx, m.config)
	if err != nil {
		return err
	}
	defer s.stop()
	groups := make([]contextValues, len(sizeGroups))
	for i, g := range sizeGroups {
		groups[i].Group = g.name
	}
	for _, q := range m.queries {
		a, _, err := m.ask(ctx, s, q)
		if err != nil {
			return err
		}
		if len(a.results) == 0 {
			continue
		}
		source := a.results[0].Source
		info, err := os.Stat(filepath.Join(filepath.Dir(m.config), "docs", filepath.FromSlash(citation.FindStringSubmatch(source)[3])))
		if err != nil {
			return err
		}
		section, err := m.readSection(ctx, s, source)
		if err != nil {
			return err
		}
		i := 0
		for info.Size() >= sizeGroups[i].below {
			i++
		}
		groups[i].add(info.Size(), a.textBytes, section)
	}
	m.report.Context = append(m.report.Context, groups...)
	return nil
}
