package check

import (
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"

	"github.com/mikomiel/lorecite/internal/config"
)

// The types hold the part of SARIF 2.1.0 that tests/contract/schema/check.sarif.schema.json
// describes.
type (
	sarifLog struct {
		Schema  string     `json:"$schema"`
		Version string     `json:"version"`
		Runs    []sarifRun `json:"runs"`
	}
	sarifRun struct {
		Tool        sarifTool         `json:"tool"`
		Invocations []sarifInvocation `json:"invocations"`
		Results     []Finding         `json:"results"` // each written as a sarifResult
	}
	sarifTool struct {
		Driver sarifDriver `json:"driver"`
	}
	sarifDriver struct {
		Name           string      `json:"name"`
		Version        string      `json:"version"`
		InformationURI string      `json:"informationUri"`
		Rules          []sarifRule `json:"rules"`
	}
	sarifRule struct {
		ID               string    `json:"id"`
		ShortDescription sarifText `json:"shortDescription"`
	}
	sarifText struct {
		Text string `json:"text"`
	}
	sarifInvocation struct {
		ExecutionSuccessful bool                `json:"executionSuccessful"`
		Notifications       []sarifNotification `json:"toolExecutionNotifications,omitzero"`
	}
	sarifNotification struct {
		Level   string    `json:"level"`
		Message sarifText `json:"message"`
	}
	sarifResult struct {
		RuleID    string          `json:"ruleId"`
		RuleIndex int             `json:"ruleIndex"`
		Level     string          `json:"level"`
		Message   sarifText       `json:"message"`
		Locations []sarifLocation `json:"locations"`
	}
	sarifLocation struct {
		Physical sarifPlace `json:"physicalLocation"`
	}
	sarifPlace struct {
		Artifact sarifArtifact `json:"artifactLocation"`
		Region   sarifRegion   `json:"region"`
	}
	sarifArtifact struct {
		URI       string `json:"uri"`
		URIBaseID string `json:"uriBaseId,omitzero"`
	}
	sarifRegion struct {
		StartLine int `json:"startLine"`
	}
)

var ruleDescriptions = map[string]string{
	"link-target":     "A link leads to a visible document or to another file.",
	"link-anchor":     "The part of a link after # names a heading, an anchor or a block of the target.",
	"link-ambiguous":  "The name in a link fits only one document.",
	"wikilink-target": "The name in a wikilink is the name of a visible document or of another file.",
	"field-required":  "A required field of the front matter has a value.",
	"field-value":     "A field of the front matter has a value that its rule allows.",
}

// SARIF writes the report as a SARIF 2.1.0 log. The version is that of the program.
func (r Report) SARIF(w io.Writer, version string) error {
	run := sarifRun{
		Tool: sarifTool{sarifDriver{Name: "LoreCite", Version: version, InformationURI: "https://github.com/mikomiel/lorecite"}},
		// A finding is a result of a check that worked, although the exit code is 1.
		Invocations: []sarifInvocation{{ExecutionSuccessful: true}},
		Results:     r.Findings,
	}
	for _, rule := range config.CheckRules {
		run.Tool.Driver.Rules = append(run.Tool.Driver.Rules, sarifRule{rule, sarifText{ruleDescriptions[rule]}})
	}
	if reason := r.Unverified(); reason != "" {
		run.Invocations[0] = sarifInvocation{Notifications: []sarifNotification{{"error", sarifText{reason}}}}
	}
	return writeJSON(w, sarifLog{
		Schema:  "https://docs.oasis-open.org/sarif/sarif/v2.1.0/errata01/os/schemas/sarif-schema-2.1.0.json",
		Version: "2.1.0",
		Runs:    []sarifRun{run},
	}, func(f Finding) any { return f.sarif() })
}

func (f Finding) sarif() sarifResult {
	artifact := sarifArtifact{URI: relativeURI(f.File)}
	if f.File == "" {
		artifact = sarifArtifact{URI: relativeURI(f.Path), URIBaseID: f.Source}
	}
	return sarifResult{
		RuleID:    f.Rule,
		RuleIndex: slices.Index(config.CheckRules, f.Rule),
		Level:     "error",
		Message:   sarifText{sarifMessage(fmt.Sprintf("%s: %q", f.Message, f.Subject))},
		Locations: []sarifLocation{{sarifPlace{artifact, sarifRegion{f.Line}}}},
	}
}

// sarifMessage escapes what has a meaning in a message: braces are placeholders, and
// "[text](address)" is a link. Else the author of a document could put a link into the
// report. In a quoted text, each backslash before a bracket is already a double one.
func sarifMessage(quoted string) string {
	return strings.NewReplacer("{", "{{", "}", "}}", "](", `\](`).Replace(quoted)
}

// relativeURI returns the path as a relative reference. A colon in its first part would
// end the name of a scheme.
func relativeURI(path string) string {
	parts := strings.Split(path, "/")
	for i, part := range parts {
		parts[i] = strings.ReplaceAll(url.PathEscape(part), ":", "%3A")
	}
	return strings.Join(parts, "/")
}
