package check

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"

	"github.com/mikomiel/lorecite/internal/doc"
)

// Unverified says why the check has no verdict. It is empty when it has one.
func (r Report) Unverified() string {
	switch {
	case r.Incomplete:
		return "not all documents could be read as a whole, so this check is incomplete. The command index names those that it skips"
	case r.Documents == 0:
		return "there is no document to check"
	}
	return ""
}

func (r Report) status() string {
	switch {
	case r.Unverified() != "":
		return "not_verified"
	case len(r.Findings) > 0:
		return "failure"
	}
	return "pass"
}

// JSON writes the report in the form of tests/contract/schema/check.schema.json.
func (r Report) JSON(w io.Writer) error {
	type finding Finding // without the function below, which would call itself
	return writeJSON(w, struct {
		Status string `json:"status"`
		Report
	}{r.status(), r}, func(f Finding) any { return finding(f) })
}

// writeJSON writes the value on one line. It turns each finding into its form only when
// it writes it, because a document can have a million of them.
func writeJSON(w io.Writer, value any, form func(Finding) any) error {
	write := func(to *jsontext.Encoder, f Finding) error {
		// Many references can share one target, which can be 64 KiB long.
		f.Subject = doc.Shorten(f.Subject)
		return json.MarshalEncode(to, form(f))
	}
	// The name of a directory above a document can have bytes that are not UTF-8.
	err := json.MarshalWrite(w, value, jsontext.AllowInvalidUTF8(true), json.WithMarshalers(json.MarshalToFunc(write)))
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, "\n")
	return err
}
