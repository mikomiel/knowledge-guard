//go:build linux

// Command measure compares a build of LoreCite with the limits of the
// design. README.md describes the method. Run it from the repository root:
//
//	go run ./tests/bench/measure -binary PATH -corpus DIR [-contract tests/contract] [-json FILE] [-annotate]
package main

import (
	"context"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/mikomiel/lorecite/internal/stall"
)

type options struct {
	binary, corpus, contract, json string
	annotate                       bool

	env      []string
	timeouts timeouts
}

func main() {
	stall.Limit()
	o := options{
		// A fixed environment: GOGC, GOMEMLIMIT and similar values would change the result.
		env: []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "TMPDIR=" + os.TempDir()},
		timeouts: timeouts{
			index:   5 * time.Minute,
			start:   20 * time.Second,
			settle:  20 * time.Second,
			call:    10 * time.Second,
			stop:    3 * time.Second,
			rebuild: 15 * time.Minute,
		},
	}
	flag.StringVar(&o.binary, "binary", "", "release build of LoreCite")
	flag.StringVar(&o.corpus, "corpus", "", "directory that tests/bench/generate wrote")
	flag.StringVar(&o.contract, "contract", filepath.Join("tests", "contract"), "directory of the reference data")
	flag.StringVar(&o.json, "json", "", "file for the raw numbers")
	flag.BoolVar(&o.annotate, "annotate", false, "write GitHub Actions annotations to the standard error output")
	flag.Parse()
	if o.binary == "" || o.corpus == "" || flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	code, err := run(ctx, o, os.Stdout, os.Stderr)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "measure:", err)
	}
	os.Exit(code)
}

// run returns the exit code. An error always comes with code 2.
func run(ctx context.Context, o options, stdout, stderr io.Writer) (int, error) {
	m, index, err := prepare(ctx, o)
	if err != nil {
		return 2, err
	}
	log := func(err error) { fmt.Fprintln(stderr, "measure:", err) }
	step := func(name string, work func(context.Context) error) bool {
		if ctx.Err() != nil {
			return false
		}
		fmt.Fprintf(stderr, "measure: %s\n", name)
		if err := work(ctx); err != nil {
			log(fmt.Errorf("%s failed: %w", name, err))
			return false
		}
		return true
	}

	// The index build comes first: Linux starts the maximum RSS of a child at
	// the RSS of its parent, and this program is smallest now.
	complete := step("index build", func(ctx context.Context) error { return m.buildIndex(ctx, index) })
	if complete {
		// Early, for the same reason. It is not a part of complete, because no
		// search depends on it.
		step("check", m.checkDocuments)
		for _, s := range []struct {
			name string
			work func(context.Context) error
		}{
			{"searches with one process", m.oneProcess},
			{"searches with 10 processes", m.manyProcesses},
			{"readers during a rebuild", func(ctx context.Context) error { return m.rebuild(ctx, log) }},
			{"search for hidden documents", m.probeHidden},
			{"saved context", m.saveContext},
		} {
			complete = step(s.name, s.work) && complete
		}
	}
	complete = step("reference data", m.searchContract) && complete
	if err := ctx.Err(); err != nil {
		return 2, fmt.Errorf("stopped before the end: %w", err)
	}
	// One leak is a result. No leak is a result only when every search ran, also
	// those of the readers.
	complete = complete && m.report.Rebuild.Errors == 0
	if complete || m.seen.Leaks > 0 {
		m.report.Hidden = &m.seen
	}
	m.report.judge()

	if err := m.report.markdown(stdout); err != nil {
		return 2, err
	}
	// Not on stdout, which holds only the tables. GitHub reads both outputs.
	if o.annotate {
		if err := m.report.annotations(stderr); err != nil {
			return 2, err
		}
	}
	if o.json != "" {
		data, err := json.MarshalIndent(m.report, "", "  ")
		if err != nil {
			return 2, err
		}
		if err := os.WriteFile(o.json, append(data, '\n'), 0o644); err != nil {
			return 2, err
		}
	}
	return exitCode(m.report.Rows), nil
}

// prepare reads the inputs and returns also the path of the index file.
func prepare(ctx context.Context, o options) (*measurement, string, error) {
	for _, path := range []*string{&o.binary, &o.corpus, &o.contract} {
		absolute, err := filepath.Abs(*path)
		if err != nil {
			return nil, "", err
		}
		*path = absolute
	}
	// WalkDir does not follow a link at its root.
	corpus, err := filepath.EvalSymlinks(o.corpus)
	if err != nil {
		return nil, "", err
	}
	o.corpus = corpus
	m := &measurement{
		program:  program{path: o.binary, env: o.env, timeouts: o.timeouts},
		config:   filepath.Join(o.corpus, "lorecite.yaml"),
		contract: o.contract,
		seen:     hiddenValues{Documents: []string{}},
		report:   &report{System: runtime.GOOS + "/" + runtime.GOARCH, CPU: cpuModel(), Cores: runtime.NumCPU()},
	}
	var file struct {
		Queries        []query          `json:"queries"`
		MustNotBeFound []hiddenDocument `json:"must_not_be_found"`
	}
	if err := readJSON(filepath.Join(o.corpus, "queries.json"), &file); err != nil {
		return nil, "", err
	}
	m.queries, m.hidden = file.Queries, file.MustNotBeFound
	if len(m.queries) != 100 || len(m.hidden) == 0 {
		return nil, "", errors.New("queries.json must have 100 queries and at least one hidden document")
	}
	index, err := indexPath(m.config)
	if err != nil {
		return nil, "", err
	}
	if m.report.CorpusFiles, m.report.CorpusBytes, err = corpusSize(o.corpus); err != nil {
		return nil, "", err
	}
	_, version, err := m.program.run(ctx, 20*time.Second, "--version")
	if err != nil {
		return nil, "", fmt.Errorf("--version: %w", err)
	}
	m.report.Program, _, _ = strings.Cut(version, "\n")
	m.report.GoVersion = "an unknown Go version"
	if info, err := buildinfo.ReadFile(o.binary); err == nil {
		m.report.GoVersion = info.GoVersion
	}
	return m, index, nil
}

// indexPath reads the line "index: NAME" that the generator writes. The file is
// deleted before the build, so it must be directly in the corpus directory: a
// subdirectory can be a link to another place.
func indexPath(config string) (string, error) {
	data, err := os.ReadFile(config)
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(data)) {
		if name, found := strings.CutPrefix(line, "index: "); found {
			if name = strings.TrimSpace(name); filepath.IsLocal(name) && filepath.Base(name) == name {
				return filepath.Join(filepath.Dir(config), name), nil
			}
		}
	}
	return "", fmt.Errorf("%s has no index file directly in its directory", config)
}

func corpusSize(dir string) (files int, bytes int64, err error) {
	err = filepath.WalkDir(dir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || filepath.Ext(name) != ".md" || !entry.Type().IsRegular() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		files++
		bytes += info.Size()
		return nil
	})
	return files, bytes, err
}

func cpuModel() string {
	data, err := os.ReadFile("/proc/cpuinfo")
	if err == nil {
		for line := range strings.Lines(string(data)) {
			if key, value, found := strings.Cut(line, ":"); found && strings.TrimSpace(key) == "model name" {
				return strings.TrimSpace(value)
			}
		}
	}
	return "unknown CPU"
}

func readJSON(path string, target any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, target); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}
