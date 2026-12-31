// Command lorecite reads Markdown knowledge for AI agents.
package main

import (
	"context"
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mikomiel/lorecite/internal/buildinfo"
	checker "github.com/mikomiel/lorecite/internal/check"
	"github.com/mikomiel/lorecite/internal/config"
	"github.com/mikomiel/lorecite/internal/httpserver"
	"github.com/mikomiel/lorecite/internal/index"
	"github.com/mikomiel/lorecite/internal/policy"
	"github.com/mikomiel/lorecite/internal/read"
	"github.com/mikomiel/lorecite/internal/search"
	"github.com/mikomiel/lorecite/internal/server"
	"github.com/mikomiel/lorecite/internal/source"
	"github.com/mikomiel/lorecite/internal/stall"
)

const usage = `usage: lorecite [--config FILE] COMMAND
       lorecite --version

commands:
  index [--accept-change SOURCE]...
                        build the index, also when the number of documents of
                        this SOURCE changed too much
  search [--json] QUERY find sections
  get [--json] [--mode MODE] [--section LOCATOR] [--offset N] DOCUMENT
                        print the outline of a document or a part of it; a
                        document without headings is printed in full
  collections [--json]  print the sources with their number of documents
  status [--json]       print the time and the state of the index
  doctor [--json]       check the configuration, the sources, the index and its last build
  check [--json|--sarif] [--baseline FILE]
  check --write-baseline FILE
                        check the links and the front matter of the documents in
                        the sources, without the known findings in FILE
  graph [--json]        print the links between the documents
  mcp                   serve MCP on standard input and output
  mcp --http ADDRESS [--token-file FILE] [--allow-origin ORIGIN]...
                        serve MCP over HTTP, with the token in
                        LORECITE_TOKEN or in the token file

Without --json or --sarif, the output is text for people, and it can change.
Programs use --json.
The default FILE is lorecite.yaml in the current directory.
A MODE is outline, summary, section or full. A DOCUMENT is a doc_id or a citation
from a search, or a link such as '[[NAME]]'. Write -- before a QUERY or a DOCUMENT
that starts with -.

Exit codes: 0 success, 1 failure, 2 wrong command line, 3 doctor warning or
check without a verdict, 4 large change.
Documentation: https://github.com/mikomiel/lorecite/tree/main/docs`

var errUsage = errors.New(usage)

// program is the name of this program in each command that it suggests.
var program = "lorecite"

// operands names the argument of each command. An empty name means that the command
// takes none.
var operands = map[string]string{
	"index": "", "search": "QUERY", "get": "DOCUMENT", "collections": "", "status": "",
	"doctor": "", "check": "", "graph": "", "mcp": "",
}

// errIncomplete has its own exit code, because the new index is in use and a
// script must not treat it as a failed build.
var errIncomplete = errors.New("the number of documents changed too much. The new index is in use, but it is incomplete")

func main() {
	program = programName(os.Args[0], runtime.GOOS == "windows", inPath)
	stall.Limit()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// A second signal ends the program at once.
	context.AfterFunc(ctx, stop)
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	err := command(ctx, args, stdout, stderr)
	if errors.Is(err, flag.ErrHelp) {
		_, err = fmt.Fprintln(stdout, usage)
	}
	code, reported := errors.AsType[exitCode](err)
	status := 1
	switch {
	case err == nil:
		return 0
	case reported:
		return int(code)
	case errors.Is(err, errUsage):
		fmt.Fprintln(stderr, plain(err.Error()))
		return 2
	case errors.Is(err, errIncomplete):
		status = 4 // A signal after the build changes nothing about the index.
	case ctx.Err() != nil:
		err = errors.New("interrupted")
	}
	fmt.Fprintln(stderr, "lorecite:", plain(err.Error()))
	return status
}

func command(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := newFlags()
	file := flags.String("config", "lorecite.yaml", "")
	version := flags.Bool("version", false, "")
	if err := flags.Parse(args); err != nil {
		return wrongUsage(err)
	}
	if *version {
		if flags.NArg() > 0 {
			return wrongUsage(errors.New("--version takes no command"))
		}
		_, err := fmt.Fprintf(stdout, "lorecite %s\n", buildinfo.Version())
		return err
	}
	if flags.NArg() == 0 {
		return wrongUsage(errors.New("a COMMAND is missing"))
	}
	name, args := flags.Arg(0), flags.Args()[1:]
	if _, known := operands[name]; !known {
		return wrongUsage(fmt.Errorf("unknown command %q", name))
	}
	flags = newFlags()
	asJSON, asSARIF := false, false
	var baseline baselineFiles
	var request read.Request
	switch name {
	case "search", "collections", "status", "doctor", "graph":
		flags.BoolVar(&asJSON, "json", false, "")
	case "check":
		flags.BoolVar(&asJSON, "json", false, "")
		flags.BoolVar(&asSARIF, "sarif", false, "")
		flags.Func("baseline", "", notEmpty(&baseline.known))
		flags.Func("write-baseline", "", notEmpty(&baseline.write))
	case "get":
		flags.BoolVar(&asJSON, "json", false, "")
		flags.StringVar(&request.Mode, "mode", "", "")
		flags.StringVar(&request.Section, "section", "", "")
		flags.IntVar(&request.Offset, "offset", 0, "")
	}
	var accepted []string
	if name == "index" {
		flags.Func("accept-change", "", func(source string) error {
			accepted = append(accepted, source)
			return nil
		})
	}
	var web httpserver.Options
	if name == "mcp" {
		flags.Func("http", "", notEmpty(&web.Address))
		flags.Func("token-file", "", notEmpty(&web.TokenFile))
		flags.Func("allow-origin", "", func(origin string) error {
			web.Origins = append(web.Origins, origin)
			return nil
		})
	}
	err := flags.Parse(args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return err
	case (err != nil || flags.NArg() > 1) && hasConfig(args):
		err = errors.New("write --config FILE before the command")
	case err != nil:
	case asJSON && asSARIF:
		err = errors.New("--json and --sarif do not fit together")
	case baseline.write != "" && (baseline.known != "" || asJSON || asSARIF):
		err = errors.New("--write-baseline takes no other option")
	case web.Address == "" && (web.TokenFile != "" || web.Origins != nil):
		err = errors.New("--token-file and --allow-origin need --http")
	default:
		err = checkOperand(name, flags.Args())
	}
	if err != nil {
		return wrongUsage(err)
	}
	switch name {
	case "index":
		return buildIndex(ctx, *file, accepted, stdout, stderr)
	case "doctor":
		return doctor(ctx, *file, asJSON, stdout, stderr)
	case "check":
		write := checkText
		if asJSON {
			write = checker.Report.JSON
		} else if asSARIF {
			write = checkSARIF
		}
		return checkSources(ctx, *file, baseline, write, stdout, stderr)
	case "graph":
		return printGraph(ctx, *file, asJSON, stdout, stderr)
	case "mcp":
		return serve(ctx, *file, web, stderr)
	case "collections":
		return printAnswer(*file, asJSON, stdout, func(c *config.Config, rules policy.Rules) (any, error) {
			return read.New(c.Index, c.Fingerprint(), rules).Collections(ctx)
		})
	case "status":
		return printAnswer(*file, asJSON, stdout, func(c *config.Config, rules policy.Rules) (any, error) {
			return read.New(c.Index, c.Fingerprint(), rules).Status(ctx)
		})
	case "search":
		return printAnswer(*file, asJSON, stdout, func(c *config.Config, rules policy.Rules) (any, error) {
			return search.New(c.Index, c.Fingerprint(), rules).Search(ctx, flags.Arg(0))
		})
	}
	request.Document = flags.Arg(0)
	err = request.Check()
	// Only here, because Read reports a missing document before this. Without
	// "#", a DOCUMENT names no section.
	if err == nil && request.Mode == "section" && request.Section == "" && !strings.Contains(request.Document, "#") {
		err = read.ErrNoSection
	}
	if err != nil {
		return wrongUsage(err)
	}
	return printAnswer(*file, asJSON, stdout, func(c *config.Config, rules policy.Rules) (any, error) {
		return read.New(c.Index, c.Fingerprint(), rules).Read(ctx, request)
	})
}

func wrongUsage(reason error) error { return fmt.Errorf("%w\n%w", reason, errUsage) }

// hasConfig finds the option that stands only before the command. A user can write it
// in each place where many other programs take it. After "--", it is a word of the
// argument.
func hasConfig(args []string) bool {
	for _, arg := range args {
		switch name, _, _ := strings.Cut(arg, "="); name {
		case "--":
			return false
		case "--config", "-config":
			return true
		}
	}
	return false
}

// checkOperand checks what stands after the options of a command.
func checkOperand(name string, args []string) error {
	operand := operands[name]
	switch {
	case operand == "" && len(args) > 0:
		return fmt.Errorf("%s takes no argument, but the command line has %q", name, args[0])
	case operand == "":
		return nil
	case len(args) == 0 || strings.TrimSpace(args[0]) == "":
		return fmt.Errorf("%s needs a %s", name, operand)
	case len(args) == 1:
		return nil
	}
	if i := slices.IndexFunc(args[1:], func(arg string) bool { return strings.HasPrefix(arg, "-") }); i >= 0 {
		return fmt.Errorf("%q stands after the %s: write the options before it, and several words in quotes", args[1+i], operand)
	}
	return fmt.Errorf("%s takes one %s: write several words in quotes", name, operand)
}

func newFlags() *flag.FlagSet {
	flags := flag.NewFlagSet("lorecite", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // command prints the message with the usage.
	return flags
}

// notEmpty refuses the value of an unset shell variable. Without that, an empty
// --http would start the server on standard input and output.
func notEmpty(value *string) func(string) error {
	return func(s string) error {
		if s == "" {
			return errors.New("it is empty")
		}
		*value = s
		return nil
	}
}

// load returns the configuration together with an error when only the directory of
// a source is wrong.
func load(file string) (*config.Config, policy.Rules, error) {
	c, err := config.Load(file)
	if err != nil {
		return c, nil, err
	}
	rules := policy.Rules{}
	for _, s := range c.Sources {
		if rules[s.Name], err = policy.New(s.Policy, nil); err != nil {
			return nil, nil, fmt.Errorf("%s: source %s: %w", file, s.Name, err)
		}
	}
	return c, rules, nil
}

func buildIndex(ctx context.Context, file string, accepted []string, stdout, stderr io.Writer) error {
	c, rules, err := load(file)
	if c == nil {
		return err
	}
	for _, name := range accepted {
		if !slices.ContainsFunc(c.Sources, func(s config.Source) bool { return s.Name == name }) {
			return fmt.Errorf("--accept-change: no source has the name %q\n%w", name, errUsage)
		}
	}
	if err == nil { // Else it could be the missing directory of a source.
		err = index.MakeDirectory(c.Index)
	}
	// Without the lock, this run may not even write a failure: the record belongs to
	// the other run.
	release, locked := index.Lock(c.Index)
	if err != nil && errors.Is(locked, fs.ErrNotExist) {
		return err // Without the directory, there is also no record.
	}
	if locked != nil {
		return errors.Join(err, locked)
	}
	defer release()
	// Before the first source, because source.Read chooses the commit. After the lock,
	// so that the times have the order of the runs.
	start := time.Now()
	var report index.Report
	var notes []string
	if err == nil {
		report, notes, err = buildSources(ctx, c, rules, accepted, start)
	}
	var failure *index.Failure
	if err != nil {
		if ctx.Err() != nil {
			return err // An interrupted build shows no problem, so the old record stays true.
		}
		failure = &index.Failure{Time: start.UTC(), Reason: oneLine(err.Error())}
		notes = nil
	}
	if err := index.WriteRecord(c.Index, report, failure); err != nil {
		notes = append(notes, fmt.Sprintf("cannot write the record of this build: %v", err))
	}
	for _, note := range notes {
		fmt.Fprintln(stderr, oneLine(note))
	}
	if err != nil {
		return err
	}
	// A report that cannot be written must not hide a blocked change.
	return errors.Join(printReport(report, time.Since(start), stdout, stderr), blocked(report.Blocked, file))
}

// buildSources also returns notes for the operator, for a build that succeeds.
func buildSources(ctx context.Context, c *config.Config, rules policy.Rules, accepted []string, start time.Time) (index.Report, []string, error) {
	var sources []index.Source
	var notes []string
	digests := make([]string, len(c.Sources))
	for i, s := range c.Sources {
		commit, files, err := source.Read(ctx, s)
		if err != nil {
			return index.Report{}, nil, fmt.Errorf("source %s: %w", s.Name, err)
		}
		files = source.WithDigest(files, func(digest string) { digests[i] = digest })
		sources = append(sources, index.Source{Name: s.Name, Commit: commit, Files: files, Fields: s.Fields, Obsidian: s.Obsidian,
			Limit: index.Limit{Percent: s.Drift.Percent, Minimum: s.Drift.Minimum, Accept: slices.Contains(accepted, s.Name)}})
		if !s.Git {
			continue
		}
		// The index comes from the commit, so this check cannot make it wrong.
		n, err := source.Uncommitted(ctx, s)
		if err != nil {
			notes = append(notes, fmt.Sprintf("source %s: cannot check for changes that are not committed: %v", s.Name, err))
		}
		if n > 0 {
			notes = append(notes, fmt.Sprintf("source %s: changed documents that are not committed, so the index does not have the change: %d", s.Name, n))
		}
	}
	report, err := index.Build(ctx, c.Index, c.Fingerprint(), start, rules, sources)
	report.Digests = map[string]string{}
	for i, s := range c.Sources {
		report.Digests[s.Name] = digests[i]
	}
	return report, notes, err
}

// blocked returns the error for the sources that changed too much. It has only
// texts of the configuration and of the command line.
func blocked(changes []index.Change, file string) error {
	if len(changes) == 0 {
		return nil
	}
	var text, accept strings.Builder
	for _, c := range changes {
		fmt.Fprintf(&text, "source %s: %s\n", c.Source, changeNumbers(c))
		// One command for all would accept a wrong change together with a right one.
		fmt.Fprintf(&accept, "\n%s --accept-change %s", indexCommand(file), c.Source)
	}
	return fmt.Errorf("%w:\n%sCheck each source. Accept its change only when it is right:%s", errIncomplete, &text, &accept)
}

func changeNumbers(c index.Change) string {
	return fmt.Sprintf("%d documents before, %d now, %d in the index", c.Before, c.Now, c.Indexed)
}

func commandLine(file, command string) string {
	return program + " --config " + argument(file, "FILE", runtime.GOOS == "windows") + " " + command
}

// programName returns the name that the user wrote, because the program does not have
// to be in PATH. On Windows, no form of a name with quotes works in cmd.exe and in
// PowerShell, so such a name becomes "lorecite" or the placeholder PROGRAM.
func programName(written string, windows bool, inPath func() bool) string {
	unsafe := func(r rune) bool {
		letter := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
		return !letter && !strings.ContainsRune("./_-", r) && !(windows && strings.ContainsRune(`\:`, r))
	}
	switch {
	case written != "" && !strings.ContainsFunc(written, unsafe):
		return written
	case written != "" && !windows:
		return argument(written, "PROGRAM", false)
	case inPath():
		return "lorecite"
	}
	return "PROGRAM"
}

// inPath tells whether the command lorecite starts this program.
func inPath() bool {
	found, err := exec.LookPath("lorecite")
	if err != nil {
		return false
	}
	self, err := os.Executable()
	if err != nil {
		return false
	}
	a, errA := os.Stat(found)
	b, errB := os.Stat(self)
	return errA == nil && errB == nil && os.SameFile(a, b)
}

func indexCommand(file string) string { return commandLine(file, "index") }

// indexStep returns the next step for an index file that cannot be used. The step
// rebuild alone is right only when index accepts the file. When index cannot write
// to the directory, it says so itself: a check here would have to write.
func indexStep(path, rebuild string) string {
	err := index.CheckOld(path)
	switch {
	case err == nil:
		return rebuild
	case errors.Is(err, fs.ErrPermission):
		return "Run lorecite as the user who ran index, or correct the permissions of this file"
	}
	return "Correct the problem with this file. " + rebuild
}

// quote returns the path as one argument that a user can copy into a shell. On
// Windows, a path cannot hold a double quote, and cmd.exe knows no other quotes.
func quote(path string, windows bool) string {
	if windows {
		return `"` + path + `"`
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// skippedLine names one document. Its path and the reason can have control characters,
// and in a record that another program changed also the source.
func skippedLine(s index.Skipped) string {
	return oneLine(fmt.Sprintf("skipped %s %q: %s", s.Source, s.Path, s.Reason)) + "\n"
}

func printReport(report index.Report, took time.Duration, stdout, stderr io.Writer) error {
	for _, s := range report.Skipped {
		io.WriteString(stderr, skippedLine(s))
	}
	var text strings.Builder
	for _, s := range report.Sources {
		fmt.Fprintf(&text, "source %s: %d", s.Name, s.Documents)
		if s.Commit != "" {
			fmt.Fprintf(&text, " from commit %s", s.Commit)
		}
		text.WriteByte('\n')
	}
	fmt.Fprintf(&text, "documents: %d\nsections: %d\n", report.Documents, report.Sections)
	for _, reason := range slices.Sorted(maps.Keys(report.Hidden)) {
		fmt.Fprintf(&text, "hidden (%s): %d\n", reason, report.Hidden[reason])
	}
	if len(report.Skipped) > 0 {
		fmt.Fprintf(&text, "skipped: %d\n", len(report.Skipped))
	}
	fmt.Fprintf(&text, "time: %.1f s\n", took.Seconds())
	if len(report.Hidden) > 0 {
		fmt.Fprintf(&text, "The policy decides which documents are hidden, see %svisibility.md\n", docs)
	}
	_, err := io.WriteString(stdout, text.String())
	return err
}

func printAnswer(file string, asJSON bool, stdout io.Writer, ask func(*config.Config, policy.Rules) (any, error)) error {
	c, rules, err := load(file)
	if err != nil {
		return err
	}
	answer, err := ask(c, rules)
	if errors.Is(err, index.ErrNotReady) {
		return fmt.Errorf("%w. %s", err, indexStep(c.Index, "Run "+indexCommand(file)))
	}
	if err != nil {
		return err
	}
	if !asJSON {
		_, err = io.WriteString(stdout, answerText(file, answer))
		return err
	}
	text, err := json.Marshal(answer)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, string(text))
	return err
}

func serve(ctx context.Context, file string, web httpserver.Options, stderr io.Writer) error {
	c, rules, err := load(file)
	if err != nil {
		return err
	}
	find := search.New(c.Index, c.Fingerprint(), rules).Search
	reader := read.New(c.Index, c.Fingerprint(), rules)
	log := slog.New(slog.NewTextHandler(stderr, nil))
	tools := server.New(find, reader.Read, reader.Collections, reader.Status, log)
	if web.Address != "" {
		web.Token = os.Getenv(httpserver.TokenVariable)
		return httpserver.Serve(ctx, tools, web, log)
	}
	err = tools.Run(ctx, &mcp.StdioTransport{})
	// A signal is a usual way to end a server, and so is a client that goes
	// away in the middle of a message.
	if ctx.Err() != nil || errors.Is(err, io.ErrUnexpectedEOF) {
		return nil
	}
	if _, ok := errors.AsType[*jsonv1.SyntaxError](err); ok {
		return fmt.Errorf("the client sent a line that is not JSON: %w", err)
	}
	return err
}
