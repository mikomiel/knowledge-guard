// Package policy decides what a caller may see of a document. It fails closed:
// what the policy does not know or cannot read is hidden.
//
// Rules for callers:
//
//   - When a document is indexed, call [Policy.Admit]. Store only a document
//     that it allows, and store Flagged with it.
//   - When anything of a document is shown, call [Policy.Release] with its
//     current metadata and show only the text of the result. This applies to
//     search hits, snippets, outlines, sections, full reads, listings and
//     exports, and to titles, headings and paths as well as to body text.
//   - For counts and for the choice of entries in a listing, call
//     [Policy.Visible].
//   - Answer with [ErrNotFound] for a hidden document and for a missing
//     document alike, so that an answer never confirms a hidden document. There
//     is one exception: each answer may say that the index is incomplete, as a
//     flag without paths, titles, reasons or counts. The MCP tool index_status
//     gives only this flag and the time of the build.
//   - Leave out the name of a source without a visible document.
//   - Show an [Admission], its error and a path that belongs to it only in
//     local operator output.
//
// Released text is for a reader that does not render HTML. An exporter for a
// web page needs its own sanitizer at render time: javascript: URLs, iframes
// and CSS stay in the text.
package policy

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// ErrNotFound is the one answer for a hidden document and for a missing one.
var ErrNotFound = errors.New("document not found")

// The closed set of security flags.
const (
	FlagHTMLSanitized = "html_sanitized"
	FlagScanFlagged   = "scan_flagged"
)

// Metadata holds the normalized policy fields of a document. An empty field is
// a missing field. The policy compares exactly, also the case of letters.
type Metadata struct {
	Audience    []string
	Status      string
	Sensitivity string
	SourceClass string
	// Invalid means that the front matter could not be read.
	Invalid bool
}

// Filter limits one metadata field. The zero value denies every value and
// allows a document without one.
type Filter struct {
	Allow []string
	// Required denies a document without a value.
	Required bool
}

// Config is the policy of an operator. The zero value allows only documents
// without any policy value.
type Config struct {
	AllowAudiences []string
	Status         Filter
	Sensitivity    Filter
	SourceClass    Filter
}

// Document is what a [Scanner] sees.
type Document struct {
	Source string
	Path   string
	Text   string
}

// Verdict is the decision of a [Scanner]. Every value without a name here,
// also the zero value, denies.
type Verdict int

const (
	VerdictPass Verdict = iota + 1
	VerdictFlag
	VerdictBlock
)

// Scanner judges a document when it is indexed.
type Scanner interface {
	Scan(ctx context.Context, doc Document) (Verdict, error)
}

// Reason says why a document was denied, for local operator output only.
type Reason string

const (
	ReasonNone            Reason = ""
	ReasonNoPolicy        Reason = "no policy"
	ReasonInvalidMetadata Reason = "invalid metadata"
	ReasonAudience        Reason = "audience"
	ReasonStatus          Reason = "status"
	ReasonSensitivity     Reason = "sensitivity"
	ReasonSourceClass     Reason = "source class"
	ReasonScanBlocked     Reason = "blocked by scan"
	ReasonScanFailed      Reason = "scan failed"
)

// Admission is the decision at index time. The zero value denies.
type Admission struct {
	Allowed bool
	// Flagged must be stored with the document and given to Release.
	Flagged bool
	Reason  Reason
}

// Policy decides with one configuration. Make it with [New]: the zero value
// denies everything.
type Policy struct {
	config  Config
	scanner Scanner
	ready   bool
}

// Rules holds the policy of each source by its name. A source that is not in it
// has no policy, and a nil [Policy] hides every document.
type Rules map[string]*Policy

// New checks the configuration. A nil scanner means that no scan is configured.
func New(config Config, scanner Scanner) (*Policy, error) {
	for _, list := range []struct {
		name   string
		values *[]string
	}{
		{"allowed audiences", &config.AllowAudiences},
		{"allowed status values", &config.Status.Allow},
		{"allowed sensitivity values", &config.Sensitivity.Allow},
		{"allowed source classes", &config.SourceClass.Allow},
	} {
		// The caller keeps its slices. A later write to them must not change the policy.
		*list.values = slices.Clone(*list.values)
		for i, value := range *list.values {
			if value == "" {
				return nil, fmt.Errorf("%s: empty value", list.name)
			}
			if slices.Contains((*list.values)[:i], value) {
				return nil, fmt.Errorf("%s: duplicate value %q", list.name, value)
			}
		}
	}
	return &Policy{config: config, scanner: scanner, ready: true}, nil
}

// Visible reports whether the metadata allows the document. It is for counts
// and listings; text goes through [Policy.Release].
func (p *Policy) Visible(meta Metadata) bool {
	return p.deny(meta) == ReasonNone
}

// Admit decides whether a document may enter the index. An error reports a
// failed scan; the document is then denied.
func (p *Policy) Admit(ctx context.Context, meta Metadata, doc Document) (Admission, error) {
	if reason := p.deny(meta); reason != ReasonNone {
		return Admission{Reason: reason}, nil
	}
	if p.scanner == nil {
		return Admission{Allowed: true}, nil
	}
	verdict, err := scan(ctx, p.scanner, doc)
	if err != nil {
		return Admission{Reason: ReasonScanFailed}, fmt.Errorf("scan document: %w", err)
	}
	switch verdict {
	case VerdictPass:
		return Admission{Allowed: true}, nil
	case VerdictFlag:
		return Admission{Allowed: true, Flagged: true}, nil
	case VerdictBlock:
		return Admission{Reason: ReasonScanBlocked}, nil
	default:
		return Admission{Reason: ReasonScanFailed}, fmt.Errorf("scan document: unknown verdict %d", verdict)
	}
}

// Release decides again when text is shown, because the configuration can
// change after the index was built. Flagged is the stored value of the
// [Admission]. The error for a hidden document is [ErrNotFound].
func (p *Policy) Release(meta Metadata, flagged bool, text string) (Released, error) {
	if !p.Visible(meta) {
		return Released{}, ErrNotFound
	}
	clean := sanitizeHTML(text)
	return Released{text: clean, sanitized: clean != text, flagged: flagged}, nil
}

// Released is text that passed the policy. Only [Policy.Release] can fill it,
// so an answer built from this type cannot skip the policy.
type Released struct {
	text      string
	sanitized bool
	flagged   bool
}

// Text returns the sanitized text.
func (r Released) Text() string { return r.text }

// SecurityFlags returns the flags in sorted order, never nil.
func (r Released) SecurityFlags() []string {
	flags := []string{}
	if r.sanitized {
		flags = append(flags, FlagHTMLSanitized)
	}
	if r.flagged {
		flags = append(flags, FlagScanFlagged)
	}
	return flags
}

func (p *Policy) deny(meta Metadata) Reason {
	if p == nil || !p.ready {
		return ReasonNoPolicy
	}
	if meta.Invalid {
		return ReasonInvalidMetadata
	}
	// Every audience must be allowed: one group must not open a document for two groups.
	for _, audience := range meta.Audience {
		if !slices.Contains(p.config.AllowAudiences, audience) {
			return ReasonAudience
		}
	}
	switch {
	case !p.config.Status.allows(meta.Status):
		return ReasonStatus
	case !p.config.Sensitivity.allows(meta.Sensitivity):
		return ReasonSensitivity
	case !p.config.SourceClass.allows(meta.SourceClass):
		return ReasonSourceClass
	}
	return ReasonNone
}

func (f Filter) allows(value string) bool {
	if value == "" {
		return !f.Required
	}
	return slices.Contains(f.Allow, value)
}

func scan(ctx context.Context, scanner Scanner, doc Document) (verdict Verdict, err error) {
	defer func() {
		if r := recover(); r != nil {
			verdict, err = 0, fmt.Errorf("scanner panicked: %v", r)
		}
	}()
	return scanner.Scan(ctx, doc)
}
