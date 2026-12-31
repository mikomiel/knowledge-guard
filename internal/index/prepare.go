package index

import (
	"bytes"
	"errors"
	"fmt"
	"iter"
	"path"
	"runtime/debug"
	"strings"

	"github.com/mikomiel/knowledge-guard/internal/doc"
	"github.com/mikomiel/knowledge-guard/internal/source"
)

// parallel is the number of files that wait for the writer. Each can have 4 MiB,
// and its words need several times as much memory.
const parallel = 4

// prepared is a file with all that needs no database and no other file. It is
// made before the policy check, so it can hold a hidden document.
type prepared struct {
	file     source.File
	problem  string
	document *doc.Document
	err      error // of the parser
	// unclear means that the text can still hold a comment. Then only the metadata
	// of the document counts, and the text is not here.
	unclear  error
	blank    string
	sections []preparedSection
}

type preparedSection struct {
	section       doc.Section
	heading, text string
	// The columns text_words and text_stems of the table terms. Those of the head
	// repeat a long title in each section, so the writer makes them one by one.
	words, stems string
}

// prepareAll prepares the files of s in parallel and yields them in the order of
// the source. When the loop over it ends, also early, no goroutine of it is left
// and Files has returned. A panic in a goroutine goes on in the caller, so that
// Build still removes its temporary file. After an early end it is dropped, because
// the build has failed already.
func prepareAll(s Source) iter.Seq2[prepared, error] {
	type result struct {
		p     prepared
		err   error
		panic string
	}
	// forward must be deferred itself, or recover returns nil.
	forward := func(send func(result)) {
		if v := recover(); v != nil {
			send(result{panic: fmt.Sprintf("%v\n\n%s", v, debug.Stack())})
		}
	}
	return func(yield func(prepared, error) bool) {
		queue := make(chan chan result, parallel)
		done := make(chan struct{})
		// add puts a place for the next result into the queue.
		add := func() (chan<- result, bool) {
			c := make(chan result, 1)
			select {
			case queue <- c:
				return c, true
			case <-done:
				return nil, false
			}
		}
		go func() {
			defer close(queue)
			defer forward(func(r result) {
				if c, ok := add(); ok {
					c <- r
				}
			})
			for file, err := range s.Files {
				c, ok := add()
				if !ok {
					return
				}
				if err != nil {
					c <- result{err: err}
					return
				}
				go func() {
					defer forward(func(r result) { c <- r })
					c <- result{p: prepare(s, file)}
				}()
			}
		}()
		defer func() {
			close(done)
			for c := range queue {
				<-c
			}
		}()
		for c := range queue {
			r := <-c
			if r.panic != "" {
				panic(r.panic)
			}
			if !yield(r.p, r.err) {
				return
			}
		}
	}
}

// prepare parses the file, cuts it into sections and makes the terms of their text.
func prepare(s Source, file source.File) prepared {
	p := prepared{file: file, problem: file.Problem}
	if p.problem != "" {
		return p
	}
	parse := s.Fields.ParseMarkdown
	switch strings.ToLower(path.Ext(file.Path)) {
	case ".md", ".markdown", ".mdx":
	case ".txt":
		parse = s.Fields.ParseText
	default:
		p.problem = "unknown type of file"
		return p
	}
	if s.Obsidian {
		// Nothing below may see a comment.
		clean, err := s.Fields.WithoutComments(file.Text)
		if errors.Is(err, doc.ErrComment) {
			p.document, p.err = s.Fields.ParseText(file.Text)
			p.unclear, p.file.Text = err, nil
			return p
		}
		if err != nil {
			p.err = err
			return p
		}
		file.Text, p.file.Text = clean, clean
	}
	d, err := parse(file.Text)
	if err != nil {
		p.err = err
		return p
	}
	if s.Obsidian && d.Title == "" {
		// The name of a note is the name of its file.
		d.Title = strings.TrimSuffix(path.Base(file.Path), path.Ext(file.Path))
	}
	p.document = d
	add := func(section doc.Section, heading, text string) {
		words, stems := columns(text)
		p.sections = append(p.sections, preparedSection{section, heading, text, words, stems})
	}
	preamble := file.Text[d.BodyStart:]
	if len(d.Sections) > 0 {
		preamble = file.Text[d.BodyStart:d.Sections[0].Start]
	}
	if len(bytes.TrimSpace(preamble)) == 0 {
		p.blank = string(preamble)
	} else {
		add(doc.Section{Hierarchy: []string{}}, "", string(preamble))
	}
	for _, section := range d.Sections {
		text := string(file.Text[section.Start:section.OwnEnd])
		end := headingEnd(text)
		add(section, text[:end], text[end:])
	}
	return p
}
