package policy_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mikomiel/knowledge-guard/internal/policy"
)

type scanFunc func(context.Context, policy.Document) (policy.Verdict, error)

func (f scanFunc) Scan(ctx context.Context, doc policy.Document) (policy.Verdict, error) {
	return f(ctx, doc)
}

func mustNew(t *testing.T, config policy.Config, scanner policy.Scanner) *policy.Policy {
	t.Helper()
	p, err := policy.New(config, scanner)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return p
}

func TestRules(t *testing.T) {
	t.Parallel()

	crew := policy.Config{AllowAudiences: []string{"crew", "dock"}}
	status := policy.Config{Status: policy.Filter{Allow: []string{"accepted"}}}
	sensitivity := policy.Config{Sensitivity: policy.Filter{Allow: []string{"internal"}}}
	class := policy.Config{SourceClass: policy.Filter{Allow: []string{"runbook"}}}

	tests := []struct {
		name   string
		config policy.Config
		meta   policy.Metadata
		want   policy.Reason
	}{
		{"no metadata, zero configuration", policy.Config{}, policy.Metadata{}, policy.ReasonNone},
		{"invalid", policy.Config{}, policy.Metadata{Invalid: true}, policy.ReasonInvalidMetadata},
		{"invalid wins over allowed values", crew, policy.Metadata{Audience: []string{"crew"}, Invalid: true}, policy.ReasonInvalidMetadata},

		{"audience, zero configuration", policy.Config{}, policy.Metadata{Audience: []string{"crew"}}, policy.ReasonAudience},
		{"audience allowed", crew, policy.Metadata{Audience: []string{"crew"}}, policy.ReasonNone},
		{"every audience allowed", crew, policy.Metadata{Audience: []string{"dock", "crew"}}, policy.ReasonNone},
		{"one of two audiences allowed", crew, policy.Metadata{Audience: []string{"crew", "board"}}, policy.ReasonAudience},
		{"audience with other case", crew, policy.Metadata{Audience: []string{"Crew"}}, policy.ReasonAudience},
		{"empty audience string", crew, policy.Metadata{Audience: []string{""}}, policy.ReasonAudience},

		{"status, zero configuration", policy.Config{}, policy.Metadata{Status: "accepted"}, policy.ReasonStatus},
		{"status allowed", status, policy.Metadata{Status: "accepted"}, policy.ReasonNone},
		{"status unknown", status, policy.Metadata{Status: "draft"}, policy.ReasonStatus},
		{"status with other case", status, policy.Metadata{Status: "ACCEPTED"}, policy.ReasonStatus},
		{"status missing", status, policy.Metadata{}, policy.ReasonNone},
		{"status missing but required", policy.Config{Status: policy.Filter{Allow: []string{"accepted"}, Required: true}}, policy.Metadata{}, policy.ReasonStatus},

		{"sensitivity, zero configuration", policy.Config{}, policy.Metadata{Sensitivity: "internal"}, policy.ReasonSensitivity},
		{"sensitivity allowed", sensitivity, policy.Metadata{Sensitivity: "internal"}, policy.ReasonNone},
		{"sensitivity unknown", sensitivity, policy.Metadata{Sensitivity: "secret"}, policy.ReasonSensitivity},
		{"sensitivity missing but required", policy.Config{Sensitivity: policy.Filter{Required: true}}, policy.Metadata{}, policy.ReasonSensitivity},

		{"source class, zero configuration", policy.Config{}, policy.Metadata{SourceClass: "runbook"}, policy.ReasonSourceClass},
		{"source class allowed", class, policy.Metadata{SourceClass: "runbook"}, policy.ReasonNone},
		{"source class unknown", class, policy.Metadata{SourceClass: "mail"}, policy.ReasonSourceClass},
		{"source class missing but required", policy.Config{SourceClass: policy.Filter{Required: true}}, policy.Metadata{}, policy.ReasonSourceClass},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := mustNew(t, tc.config, nil)
			allowed := tc.want == policy.ReasonNone

			if got := p.Visible(tc.meta); got != allowed {
				t.Errorf("Visible() = %v, want %v", got, allowed)
			}
			admission, err := p.Admit(t.Context(), tc.meta, policy.Document{})
			if want := (policy.Admission{Allowed: allowed, Reason: tc.want}); admission != want || err != nil {
				t.Errorf("Admit() = %+v, %v, want %+v", admission, err, want)
			}
			released, err := p.Release(tc.meta, false, "Berth 4")
			if allowed && (err != nil || released.Text() != "Berth 4") {
				t.Errorf("Release() = %q, %v, want the text", released.Text(), err)
			}
			if !allowed && (err != policy.ErrNotFound || released.Text() != "") {
				t.Errorf("Release() = %q, %v, want only ErrNotFound", released.Text(), err)
			}
		})
	}
}

func TestPolicyWithoutNewDenies(t *testing.T) {
	t.Parallel()
	for name, p := range map[string]*policy.Policy{"nil": nil, "zero value": {}} {
		if p.Visible(policy.Metadata{}) {
			t.Errorf("%s: Visible() = true", name)
		}
		admission, err := p.Admit(t.Context(), policy.Metadata{}, policy.Document{})
		if admission.Allowed || admission.Reason != policy.ReasonNoPolicy || err != nil {
			t.Errorf("%s: Admit() = %+v, %v", name, admission, err)
		}
		if _, err := p.Release(policy.Metadata{}, false, "text"); err != policy.ErrNotFound {
			t.Errorf("%s: Release() error = %v", name, err)
		}
	}
}

func TestNewRefusesBadLists(t *testing.T) {
	t.Parallel()
	for field, config := range map[string]func([]string) policy.Config{
		"audiences":      func(v []string) policy.Config { return policy.Config{AllowAudiences: v} },
		"status":         func(v []string) policy.Config { return policy.Config{Status: policy.Filter{Allow: v}} },
		"sensitivity":    func(v []string) policy.Config { return policy.Config{Sensitivity: policy.Filter{Allow: v}} },
		"source classes": func(v []string) policy.Config { return policy.Config{SourceClass: policy.Filter{Allow: v}} },
	} {
		if _, err := policy.New(config([]string{"a", "b"}), nil); err != nil {
			t.Errorf("%s: New() error = %v for a good list", field, err)
		}
		for _, bad := range [][]string{{"a", ""}, {"a", "b", "a"}} {
			p, err := policy.New(config(bad), nil)
			if p != nil || err == nil || !strings.Contains(err.Error(), field) {
				t.Errorf("%s: New(%q) = %v, %v, want an error that names the list", field, bad, p, err)
			}
		}
	}
}

func TestNewCopiesLists(t *testing.T) {
	t.Parallel()
	allowed := []string{"crew"}
	p := mustNew(t, policy.Config{AllowAudiences: allowed}, nil)
	allowed[0] = "board"
	if p.Visible(policy.Metadata{Audience: []string{"board"}}) {
		t.Error("a write to the list of the caller changed the policy")
	}
}

func TestScan(t *testing.T) {
	t.Parallel()

	failure := errors.New("scanner is offline")
	verdict := func(v policy.Verdict, err error) policy.Scanner {
		return scanFunc(func(context.Context, policy.Document) (policy.Verdict, error) { return v, err })
	}
	failed := policy.Admission{Reason: policy.ReasonScanFailed}
	tests := []struct {
		name    string
		scanner policy.Scanner
		want    policy.Admission
		wantErr string
	}{
		{"nil scanner", nil, policy.Admission{Allowed: true}, ""},
		{"pass", verdict(policy.VerdictPass, nil), policy.Admission{Allowed: true}, ""},
		{"flag", verdict(policy.VerdictFlag, nil), policy.Admission{Allowed: true, Flagged: true}, ""},
		{"block", verdict(policy.VerdictBlock, nil), policy.Admission{Reason: policy.ReasonScanBlocked}, ""},
		{"zero verdict", verdict(0, nil), failed, "unknown verdict 0"},
		{"unknown verdict", verdict(99, nil), failed, "unknown verdict 99"},
		{"error", verdict(policy.VerdictPass, failure), failed, failure.Error()},
		{"panic", scanFunc(func(context.Context, policy.Document) (policy.Verdict, error) {
			panic("bad rule")
		}), failed, "scanner panicked: bad rule"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := mustNew(t, policy.Config{}, tc.scanner).Admit(t.Context(), policy.Metadata{}, policy.Document{})
			if got != tc.want {
				t.Errorf("Admit() = %+v, want %+v", got, tc.want)
			}
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Errorf("Admit() error = %v, want %q", err, tc.wantErr)
			}
			if tc.name == "error" && !errors.Is(err, failure) {
				t.Errorf("Admit() error = %v does not wrap the error of the scanner", err)
			}
		})
	}
}

func TestScannerSeesOnlyAllowedDocuments(t *testing.T) {
	t.Parallel()
	var seen []policy.Document
	p := mustNew(t, policy.Config{}, scanFunc(func(_ context.Context, doc policy.Document) (policy.Verdict, error) {
		seen = append(seen, doc)
		return policy.VerdictPass, nil
	}))
	doc := policy.Document{Source: "handbook", Path: "guides/berths.md", Text: "Berth 4"}
	for _, meta := range []policy.Metadata{{Audience: []string{"board"}}, {}} {
		if _, err := p.Admit(t.Context(), meta, doc); err != nil {
			t.Fatalf("Admit() error = %v", err)
		}
	}
	if !slices.Equal(seen, []policy.Document{doc}) {
		t.Errorf("scanner saw %+v, want the allowed document once", seen)
	}
}

func TestSecurityFlags(t *testing.T) {
	t.Parallel()
	p := mustNew(t, policy.Config{}, nil)
	tests := []struct {
		flagged bool
		text    string
		want    []string
	}{
		{false, "plain", []string{}},
		{true, "plain", []string{"scan_flagged"}},
		{false, "<b onclick=x>", []string{"html_sanitized"}},
		{true, "<b onclick=x>", []string{"html_sanitized", "scan_flagged"}},
	}
	for _, tc := range tests {
		released, err := p.Release(policy.Metadata{}, tc.flagged, tc.text)
		if err != nil {
			t.Fatalf("Release() error = %v", err)
		}
		if got := released.SecurityFlags(); got == nil || !slices.Equal(got, tc.want) {
			t.Errorf("SecurityFlags() = %#v, want %#v", got, tc.want)
		}
	}
	if (policy.Released{}).SecurityFlags() == nil {
		t.Error("SecurityFlags() of the zero value is nil")
	}
}

// A reader gets the same answer for a hidden and for a missing document.
func ExampleErrNotFound() {
	p, err := policy.New(policy.Config{AllowAudiences: []string{"crew"}}, nil)
	if err != nil {
		panic(err)
	}
	type document struct {
		meta policy.Metadata
		text string
	}
	index := map[string]document{
		"runbook.mooring": {policy.Metadata{Audience: []string{"crew"}}, "Use two lines."},
		"board.budget":    {policy.Metadata{Audience: []string{"board"}}, "Not for the crew."},
	}
	read := func(id string) (string, error) {
		doc, ok := index[id]
		if !ok {
			return "", policy.ErrNotFound
		}
		released, err := p.Release(doc.meta, false, doc.text)
		return released.Text(), err
	}
	fmt.Println(read("runbook.mooring"))
	fmt.Println(read("board.budget"))
	fmt.Println(read("no.such.document"))
	// Output:
	// Use two lines. <nil>
	//  document not found
	//  document not found
}

func TestRulesHideAnUnknownSource(t *testing.T) {
	t.Parallel()
	p, err := policy.New(policy.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rules := policy.Rules{"notes": p}
	if !rules["notes"].Visible(policy.Metadata{}) {
		t.Error("the known source is hidden")
	}
	if rules["other"].Visible(policy.Metadata{}) {
		t.Error("Visible() shows a document of an unknown source")
	}
	if admission, err := rules["other"].Admit(t.Context(), policy.Metadata{}, policy.Document{}); err != nil || admission.Allowed {
		t.Errorf("Admit() = %+v, %v", admission, err)
	}
	if _, err := rules["other"].Release(policy.Metadata{}, false, "text"); !errors.Is(err, policy.ErrNotFound) {
		t.Errorf("Release() error = %v", err)
	}
}
