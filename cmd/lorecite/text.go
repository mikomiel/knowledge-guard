package main

import (
	"fmt"
	"runtime"
	"strings"
	"unicode"

	checker "github.com/mikomiel/lorecite/internal/check"
	"github.com/mikomiel/lorecite/internal/read"
	"github.com/mikomiel/lorecite/internal/search"
)

// The answers for people have one rule: a text of a document is indented or stands
// behind a label. So a document cannot fake a line of this program, such as "next:".

const maxLabel = 200 // characters of a title or of the headings above a text

// plain makes a text harmless for a terminal: of the control characters, only line
// ends and tabs stay. A space instead of U+FFFD could complete the name of an HTML
// tag that the policy judged as harmless.
func plain(text string) string {
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.In(r, unicode.Cc, unicode.Bidi_Control, unicode.Zl, unicode.Zp) {
			return unicode.ReplacementChar
		}
		return r
	}, text)
}

// oneLine is plain for a text that must stay on its line.
func oneLine(text string) string {
	return strings.NewReplacer("\n", " ", "\t", " ").Replace(plain(text))
}

// label is oneLine for a title or a heading path, which can be very long.
func label(text string) string {
	// A character has at most 4 bytes, so the rest cannot be in the result.
	text = oneLine(text[:min(len(text), 4*(maxLabel+1))])
	count := 0
	for i := range text {
		if count == maxLabel {
			return text[:i] + "..."
		}
		count++
	}
	return text
}

// argument returns a citation or a path as one argument that a user can copy into a
// shell, or the placeholder when no quotes make it safe. The path in a citation comes
// from the author of a document.
func argument(text, placeholder string, windows bool) string {
	// PowerShell also ends a text at a curly quote.
	if oneLine(text) != text || windows && strings.ContainsAny(text, "\"$%`\u201c\u201d\u201e") {
		return placeholder
	}
	return quote(text, windows)
}

// answerText is made only from the released answer, so it shows nothing that the
// JSON does not show.
func answerText(file string, answer any) string {
	var b strings.Builder
	var next []string
	var incomplete bool
	get := func(flags, citation string) {
		next = append(next, "get "+flags+argument(citation, "CITATION", runtime.GOOS == "windows"))
	}
	switch a := answer.(type) {
	case search.Answer:
		incomplete = a.IndexIncomplete
		for i, r := range a.Results {
			writeResult(&b, i+1, r)
		}
		fmt.Fprintf(&b, "results: %d\n", len(a.Results))
		if len(a.Results) > 0 {
			flags := ""
			// The outline does not have a text before the first heading.
			if !strings.Contains(a.Results[0].Citation, "#") {
				flags = "--mode full "
			}
			get(flags, a.Results[0].Citation)
		}
	case read.Answer:
		incomplete = a.IndexIncomplete
		fmt.Fprintf(&b, "citation: %s\n", oneLine(a.Citation))
		if a.Title != "" {
			fmt.Fprintf(&b, "title: %s\n", label(a.Title))
		}
		fmt.Fprintf(&b, "mode: %s\n", a.Mode)
		if len(a.SecurityFlags) > 0 {
			fmt.Fprintf(&b, "security flags: %s\n", strings.Join(a.SecurityFlags, ", "))
		}
		if body := documentBody(a); body != "" {
			b.WriteByte('\n')
			b.WriteString(body)
		}
		if len(a.Outline) > 0 {
			get("--section LOCATOR ", a.Citation)
		}
		if a.PreambleChars > 0 {
			get("--mode full ", a.Citation)
		}
		switch {
		case a.NextOffset > 0:
			get(fmt.Sprintf("--mode %s --offset %d ", a.Mode, a.NextOffset), a.Citation)
		case a.Truncated:
			get("--mode full ", a.Citation)
		}
		if incomplete || len(next) > 0 {
			b.WriteByte('\n')
		}
	case read.Collections:
		incomplete = a.IndexIncomplete
		documents := 0
		for _, c := range a.Collections {
			fmt.Fprintf(&b, "source %s: %d\n", oneLine(c.Name), c.Documents)
			documents += c.Documents
		}
		fmt.Fprintf(&b, "documents: %d\n", documents)
	case read.Status:
		incomplete = a.IndexIncomplete
		fmt.Fprintf(&b, "built: %s\n", oneLine(a.BuiltAt))
		if !incomplete {
			b.WriteString("index: complete\n")
		}
	case checker.Graph:
		// Only the numbers: the list of the documents is for programs.
		m := a.Metrics
		fmt.Fprintf(&b, "documents: %d\nlinks resolved: %d\nlinks broken: %d\nlinks unchecked: %d\n",
			m.Documents, m.Links.Resolved, m.Links.Broken, m.Links.Unchecked)
		fmt.Fprintf(&b, "without outgoing links: %d\nwithout incoming links: %d\n", m.WithoutOutgoing, m.WithoutIncoming)
		if a.Incomplete {
			b.WriteString("graph: incomplete\n")
		}
	default:
		panic(fmt.Sprintf("no text for %T", answer))
	}
	if incomplete {
		b.WriteString("index: incomplete\n")
		next = append(next, "doctor")
	}
	for _, command := range next {
		fmt.Fprintf(&b, "next: %s\n", oneLine(commandLine(file, command)))
	}
	return b.String()
}

func writeResult(b *strings.Builder, number int, r search.Result) {
	fmt.Fprintf(b, "%d. %s\n", number, oneLine(r.Citation))
	headings := make([]string, len(r.Hierarchy))
	for i, heading := range r.Hierarchy {
		headings[i] = oneLine(heading)
	}
	if path := label(strings.Join(headings, " > ")); path != "" {
		fmt.Fprintf(b, "   %s\n", path)
	}
	fmt.Fprintf(b, "   %s\n   confidence: %s", oneLine(r.DisplayText), r.Confidence)
	if r.ExactIDMatch {
		b.WriteString(", exact identifier")
	}
	b.WriteByte('\n')
	if len(r.SecurityFlags) > 0 {
		fmt.Fprintf(b, "   security flags: %s\n", strings.Join(r.SecurityFlags, ", "))
	}
	b.WriteByte('\n')
}

// documentBody is the outline or the text of a document, each line indented.
func documentBody(a read.Answer) string {
	var b strings.Builder
	if a.PreambleChars > 0 {
		// No locator has a space or a parenthesis.
		fmt.Fprintf(&b, "  (before the first heading) (%d characters)\n", a.PreambleChars)
	}
	for _, h := range a.Outline {
		fmt.Fprintf(&b, "%s%s (%d characters)", strings.Repeat("  ", h.Level), oneLine(h.Locator), h.Chars)
		if h.Title != "" {
			fmt.Fprintf(&b, ": %s", label(h.Title))
		}
		b.WriteByte('\n')
	}
	if a.Text != nil {
		if text := strings.TrimRight(plain(*a.Text), "\n"); text != "" {
			for line := range strings.SplitSeq(text, "\n") {
				if line != "" {
					b.WriteString("  ")
					b.WriteString(line)
				}
				b.WriteByte('\n')
			}
		}
	}
	return b.String()
}
