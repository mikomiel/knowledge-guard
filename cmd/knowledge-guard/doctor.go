package main

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/mikomiel/knowledge-guard/internal/config"
	"github.com/mikomiel/knowledge-guard/internal/index"
)

const (
	pass        = "pass"
	warning     = "warning"
	failure     = "failure"
	notVerified = "not_verified"
)

// diagnosis is the report of doctor. It names hidden documents, so it is for the
// operator only: no server may use it.
type diagnosis struct {
	// Status is failure, or else warning when a check has a warning or is not
	// verified, or else pass.
	Status string  `json:"status"`
	Checks []check `json:"checks"`
}

type check struct {
	Check   string `json:"check"`
	Source  string `json:"source,omitzero"`
	Status  string `json:"status"`
	Message string `json:"message"`
	Next    string `json:"next,omitzero"` // empty only for pass
	// Documents are the skipped ones.
	Documents []index.Skipped `json:"documents,omitzero"`
}

func (d *diagnosis) add(name, status, message, next string) *check {
	d.Checks = append(d.Checks, check{Check: name, Status: status, Message: message, Next: next})
	switch {
	case status == failure:
		d.Status = failure
	case status != pass && d.Status == pass:
		d.Status = warning
	}
	return &d.Checks[len(d.Checks)-1]
}

// exitCode is the error of a command that has already said everything.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit code %d", int(e)) }

func doctor(ctx context.Context, file string, asJSON bool, stdout io.Writer) error {
	d := diagnose(ctx, file)
	if err := ctx.Err(); err != nil {
		return err // The checks failed only because of the signal.
	}
	var text strings.Builder
	if asJSON {
		// The name of a file can have bytes that are not UTF-8.
		data, err := json.Marshal(d, jsontext.AllowInvalidUTF8(true))
		if err != nil {
			return err
		}
		fmt.Fprintf(&text, "%s\n", data)
	} else {
		for _, c := range d.Checks {
			name := strings.TrimSpace(c.Check + " " + c.Source)
			fmt.Fprintf(&text, "%-12s  %s: %s\n", c.Status, name, oneLine(c.Message))
			for _, s := range c.Documents {
				fmt.Fprintf(&text, "              %s", skippedLine(s))
			}
			if c.Next != "" {
				fmt.Fprintf(&text, "              next: %s\n", oneLine(c.Next))
			}
		}
		fmt.Fprintf(&text, "status: %s\n", d.Status)
	}
	if _, err := io.WriteString(stdout, text.String()); err != nil {
		return err
	}
	switch d.Status {
	case failure:
		return exitCode(1)
	case warning:
		return exitCode(3)
	}
	return nil
}

// diagnose changes nothing: it only reads the configuration, the index and the record.
func diagnose(ctx context.Context, file string) diagnosis {
	d := diagnosis{Status: pass}
	const again = "Correct the failure above and run doctor again"
	rebuild := func() string {
		if d.Status == failure {
			return "Correct the failure above. Then run " + indexCommand(file)
		}
		return "Run " + indexCommand(file)
	}

	c, _, wrong := load(file)
	if wrong != nil {
		message := wrong.Error()
		if _, unknown := errors.AsType[config.UnknownProfile](wrong); unknown {
			message = "a source uses a profile that the file does not have. The command index names it"
		}
		d.add("configuration", failure, message, "Correct the configuration, see docs/configuration.md")
	}
	if c == nil {
		for _, name := range []string{"git", "index", "build", "documents", "skipped"} {
			d.add(name, notVerified, "there is no valid configuration", again)
		}
		return d
	}
	if wrong == nil {
		d.add("configuration", pass, fmt.Sprintf("sources: %d", len(c.Sources)), "")
	}

	if !slices.ContainsFunc(c.Sources, func(s config.Source) bool { return s.Git }) {
		d.add("git", pass, "no source needs it", "")
	} else if _, err := exec.LookPath("git"); err != nil {
		d.add("git", failure, fmt.Sprintf("a source has git: true, but the program git cannot be used: %v", err), "Install git, or correct PATH for this user")
	} else {
		d.add("git", pass, "the program is in PATH", "")
	}

	built, sources, err := indexed(ctx, c)
	hasIndex := err == nil
	switch {
	case hasIndex:
		d.add("index", pass, c.Index, "")
	case errors.Is(err, fs.ErrNotExist):
		d.add("index", failure, "there is no index file "+c.Index, rebuild())
	case errors.Is(err, index.ErrConfiguration):
		d.add("index", failure, fmt.Sprintf("%v: %s", err, c.Index), rebuild()+". Then start a running MCP server again")
	default:
		d.add("index", failure, fmt.Sprintf("the file %s cannot be used: %v. It can be damaged, made by another version of this program, not an index, or not readable for this user", c.Index, err),
			rebuild()+". When it refuses the file, check the path and the permissions. Remove the file only when nothing needs it")
	}

	record, err := index.ReadRecord(c.Index)
	known := err == nil && record.Hidden != nil // The numbers belong to the index in use.
	blocked := slices.DeleteFunc(slices.Clone(sources), func(s index.Change) bool { return s.Before == s.Now && s.Indexed == s.Now })
	switch {
	case record.Failure != nil:
		message := fmt.Sprintf("the last build failed at %s: %s", record.Failure.Time.Format(time.RFC3339), record.Failure.Reason)
		if hasIndex {
			message += ". Searches use the index from before it"
			if wrong != nil {
				message += ", but each command needs a correct configuration first"
			}
		}
		d.add("build", failure, message, "Correct the reason. Then run "+indexCommand(file))
	case !hasIndex:
		d.add("build", notVerified, "it needs the index", again)
	case errors.Is(err, fs.ErrNotExist):
		d.add("build", notVerified, "there is no record of the last build", rebuild())
	case err != nil:
		d.add("build", notVerified, err.Error(), "Correct this problem. "+rebuild())
	case !known:
		d.add("build", notVerified, "the record of the last build is damaged or does not belong to this index", rebuild())
	case len(blocked) == 0:
		d.add("build", pass, "the record names no failed build after the build of this index, which started at "+built.Format(time.RFC3339), "")
	}
	for _, s := range blocked {
		d.add("build", failure, changeNumbers(s)+". The index in use is incomplete",
			"Check this source. Accept its change only when it is right: "+indexCommand(file)+" --accept-change "+s.Source).Source = s.Source
	}

	if !hasIndex {
		d.add("documents", notVerified, "it needs the index", again)
		d.add("skipped", notVerified, "it needs the index", again)
		return d
	}
	total := 0
	var empty []string
	for _, s := range sources {
		total += s.Indexed
		if s.Indexed == 0 {
			empty = append(empty, s.Source)
		}
	}
	message := fmt.Sprintf("in the index: %d", total)
	for _, reason := range slices.Sorted(maps.Keys(record.Hidden)) {
		message += fmt.Sprintf(", hidden (%s): %d", reason, record.Hidden[reason])
	}
	if len(empty) > 0 {
		message += ". The index has no document of " + strings.Join(empty, ", ")
	}
	switch {
	case !known:
		d.add("documents", notVerified, message+". The number of hidden documents is not known", rebuild())
		d.add("skipped", notVerified, "the number of skipped documents is not known", rebuild())
		return d
	case len(empty) > 0:
		d.add("documents", warning, message, "Check path, include, exclude and policy of this source. "+
			"Without a policy, a document with an audience, a status, a sensitivity or a source class is hidden, see docs/visibility.md. Then run "+indexCommand(file))
	default:
		d.add("documents", pass, message, "")
	}
	if record.SkippedCount == 0 {
		d.add("skipped", pass, "no document was skipped", "")
		return d
	}
	message = fmt.Sprintf("not in the index: %d", record.SkippedCount)
	if n := len(record.Skipped); n < record.SkippedCount {
		message += fmt.Sprintf(". The record names only the first %d", n)
	}
	d.add("skipped", warning, message, "Correct these documents. "+rebuild()).Documents = record.Skipped
	return d
}

func indexed(ctx context.Context, c *config.Config) (built time.Time, sources []index.Change, err error) {
	file, err := index.Open(ctx, c.Index, c.Fingerprint())
	if err != nil {
		return time.Time{}, nil, err
	}
	defer file.Close() // It was only read.
	sources, err = file.Sources(ctx)
	if err != nil {
		return time.Time{}, nil, err
	}
	for _, s := range sources {
		// The name goes into a command for the user, and the file can come from somebody else.
		if !slices.ContainsFunc(c.Sources, func(known config.Source) bool { return known.Name == s.Source }) {
			return time.Time{}, nil, errors.New("it has a source that the configuration does not have")
		}
	}
	return file.Built, sources, nil
}
