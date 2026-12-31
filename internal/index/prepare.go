package index

import (
	"bytes"
	"fmt"
	"iter"
	"runtime/debug"

	"github.com/mikomiel/lorecite/internal/doc"
	"github.com/mikomiel/lorecite/internal/source"
)

// parallel is the number of files that wait for the writer. Each can have 4 MiB,
// and its words need several times as much memory.
const parallel = 4

// prepared is a parsed file with all that needs no database and no other file.
type prepared struct {
	parsed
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
	p := prepared{parsed: parse(s, file)}
	if p.err != nil {
		return p
	}
	d, body := p.file.Document, p.file.Text
	add := func(section doc.Section, heading, text string) {
		words, stems := columns(text)
		p.sections = append(p.sections, preparedSection{section, heading, text, words, stems})
	}
	preamble := body[d.BodyStart:]
	if len(d.Sections) > 0 {
		preamble = body[d.BodyStart:d.Sections[0].Start]
	}
	if len(bytes.TrimSpace(preamble)) == 0 {
		p.blank = string(preamble)
	} else {
		add(doc.Section{Hierarchy: []string{}}, "", string(preamble))
	}
	for _, section := range d.Sections {
		text := string(body[section.Start:section.OwnEnd])
		end := headingEnd(text)
		add(section, text[:end], text[end:])
	}
	return p
}
