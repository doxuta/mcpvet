// Command mcpvet is contract testing and drift detection for MCP servers.
//
//	mcpvet lock  -- npx -y some-mcp-server     # snapshot the tool surface
//	mcpvet check -- npx -y some-mcp-server     # fail if it drifted (CI)
//	mcpvet fuzz  -- npx -y some-mcp-server     # schema-driven input testing
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/doxuta/mcpvet"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	mode := os.Args[1]
	fs, lockPath, timeout, startTimeout, jsonOut, skip := newFlags(mode, flag.ExitOnError)
	fs.Parse(os.Args[2:])

	args := fs.Args()
	if len(args) == 0 {
		usage()
	}
	if err := misplacedFlags(fs, mode, args[1:]); err != nil {
		die(err)
	}

	opts := mcpvet.Options{
		Command:      args[0],
		Args:         args[1:],
		Timeout:      *timeout,
		StartTimeout: *startTimeout,
		Fuzz:         mode == "fuzz",
	}
	if *skip != "" {
		opts.SkipTools = splitComma(*skip)
	}

	switch mode {
	case "lock", "check", "fuzz":
	default:
		usage()
	}

	// SIGINT/SIGTERM cancel the run instead of killing mcpvet outright, so Vet
	// returns through session.Close and the server it started is stopped too.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	report, err := mcpvet.Vet(ctx, opts)
	stop()
	if err != nil {
		die(err)
	}

	if mode == "lock" {
		// Without the skill listing the lock would pin no skills, and writing
		// it over an older one would drop the pins that are there. Every other
		// finding leaves the lock complete and stays a warning below.
		for _, f := range report.Findings {
			if f.Kind == "skills_unlisted" {
				die(fmt.Errorf("lock: %s; the lockfile would pin no skills, so nothing was written", f.Detail))
			}
		}
		die(mcpvet.WriteLock(*lockPath, report.Lock))
		fmt.Printf("mcpvet: locked %d tools%s from %s %s → %s\n",
			report.ToolCount, skillCount(report), mcpvet.SafeText(report.Server.Name), mcpvet.SafeText(report.Server.Version), *lockPath)
		for _, f := range report.Findings {
			fmt.Fprintf(os.Stderr, "mcpvet: warning: %s: %s\n", mcpvet.SafeText(f.Tool), f.Detail)
		}
		return
	}

	old, err := mcpvet.ReadLock(*lockPath)
	locked := err == nil
	if locked {
		report.Drifts = mcpvet.Diff(old, report.Lock)
	} else if !os.IsNotExist(err) {
		die(err)
	} else if mode == "check" {
		die(fmt.Errorf("no lockfile at %s — run `mcpvet lock` first", *lockPath))
	} else {
		fmt.Fprintf(os.Stderr, "mcpvet: warning: no lockfile at %s, so drift was not checked\n", *lockPath)
	}

	if *jsonOut {
		json.NewEncoder(os.Stdout).Encode(report)
	} else {
		printReport(os.Stdout, report, mode, locked)
	}
	if report.Failed() {
		os.Exit(1)
	}
}

// newFlags is the one flag set every mode shares. The skill and README
// examples are parsed with it in tests, so a documented flag that does not
// exist fails CI instead of failing the agent that copies it.
func newFlags(mode string, h flag.ErrorHandling) (fs *flag.FlagSet, lockPath *string, timeout, startTimeout *time.Duration, jsonOut *bool, skip *string) {
	fs = flag.NewFlagSet(mode, h)
	lockPath = fs.String("lock", "mcp.lock.json", "lockfile path")
	timeout = fs.Duration("timeout", 10*time.Second, "per-call timeout")
	startTimeout = fs.Duration("start-timeout", 60*time.Second, "time for the server to start and answer initialize")
	jsonOut = fs.Bool("json", false, "machine-readable output")
	skip = fs.String("skip", "", "comma-separated tool names fuzz never calls; a name the server does not list is an error")
	return
}

// misplacedFlags catches mcpvet flags written after "--", where they are
// handed to the server instead. Until 2026-10-20 the README's own CI example
// did this with -skip, so fuzz called the destructive tool it meant to spare.
// For fuzz a misplaced -skip is an error; anything else is a warning, since a
// server may have a flag of the same name.
func misplacedFlags(fs *flag.FlagSet, mode string, serverArgs []string) error {
	for _, a := range serverArgs {
		name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !strings.HasPrefix(a, "-") || fs.Lookup(name) == nil {
			continue
		}
		if mode == "fuzz" && name == "skip" {
			return fmt.Errorf("%s comes after -- and would be passed to the server, so fuzz would still call those tools; put it before --", a)
		}
		fmt.Fprintf(os.Stderr, "mcpvet: warning: %s comes after -- and is passed to the server, not to mcpvet\n", a)
	}
	return nil
}

// skillCount names the locked skills, if the server declares any.
func skillCount(r *mcpvet.Report) string {
	if n := len(r.Lock.Skills); n > 0 {
		return fmt.Sprintf(" and %d skill(s)", n)
	}
	return ""
}

// printReport writes the human-facing report. Every name here is a name the
// audited server chose, so it goes through mcpvet.SafeText; the Detail fields
// are mcpvet's own text with the server's values already escaped inside them,
// and keep their layout. locked says whether there was a lockfile to compare.
func printReport(w io.Writer, r *mcpvet.Report, mode string, locked bool) {
	fmt.Fprintf(w, "mcpvet: %s %s — %d tools%s", mcpvet.SafeText(r.Server.Name), mcpvet.SafeText(r.Server.Version), r.ToolCount, skillCount(r))
	if mode == "fuzz" {
		fmt.Fprintf(w, ", %d generated cases", r.CaseCount)
	}
	fmt.Fprintln(w)

	if len(r.Drifts) > 0 {
		fmt.Fprintln(w, "\nDRIFT vs lockfile:")
		for _, d := range r.Drifts {
			mark := " "
			if d.Breaking() {
				mark = "!"
			}
			fmt.Fprintf(w, " %s %-24s %-20s %s\n", mark, mcpvet.SafeText(d.Tool), d.Kind, d.Detail)
		}
	}
	if len(r.Findings) > 0 {
		fmt.Fprintln(w, "\nFINDINGS:")
		for _, f := range r.Findings {
			fmt.Fprintf(w, " ! %-24s %-18s %s\n     case: %s\n", mcpvet.SafeText(f.Tool), f.Kind, f.Detail, mcpvet.SafeText(f.Case))
		}
	}
	safeList := func(ns []string) string {
		names := make([]string, len(ns))
		for i, n := range ns {
			names[i] = mcpvet.SafeText(n)
		}
		return strings.Join(names, ", ")
	}
	if len(r.TaskOnly) > 0 && mode == "fuzz" {
		fmt.Fprintf(w, "\nnot fuzzed (execution.taskSupport is required; mcpvet does not speak MCP tasks): %s\n", safeList(r.TaskOnly))
	}
	if len(r.NeedsClient) > 0 && mode == "fuzz" {
		fmt.Fprintf(w, "\nnot fuzzed (the server asked the client for something mcpvet does not provide: MCP error -32021, -32042 or an input_required result): %s\n", safeList(r.NeedsClient))
	}
	if len(r.NotRun) > 0 {
		fmt.Fprintf(w, "\nnot fuzzed (the server did not start again after the crash: %s): %s\n", r.RestartError, safeList(r.NotRun))
	}
	if !r.Failed() {
		ok := "OK — tool surface matches the lockfile"
		if n := len(r.Drifts); n > 0 {
			// Every drift listed above is non-breaking, so the surface does
			// not match; say what passed instead.
			ok = fmt.Sprintf("OK — no breaking drift (%d non-breaking change above)", n)
			if n > 1 {
				ok = fmt.Sprintf("OK — no breaking drift (%d non-breaking changes above)", n)
			}
		}
		if mode == "fuzz" {
			ok += " and every generated case behaved"
		}
		if !locked { // only fuzz gets here without one
			ok = "OK — every generated case behaved"
		}
		fmt.Fprintln(w, "\n"+ok)
	}
}

// splitComma drops empty names and the spaces around a name: "a, b" is a and b.
func splitComma(s string) []string {
	var out []string
	for _, name := range strings.Split(s, ",") {
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: mcpvet lock|check|fuzz [flags] -- <server command...>

  lock    snapshot the server's tool surface into a lockfile
  check   compare the live server against the lockfile (CI gate)
  fuzz    check + schema-driven valid/boundary/hostile input testing

flags: -lock PATH  -timeout DUR  -start-timeout DUR  -skip tool1,tool2  -json`)
	os.Exit(2)
}

// die is the report path's other human-facing sink, and the text it prints is
// server-chosen too: Vet wraps whatever error a failed connect or tools/list
// returned, and that message is the server's. So it is escaped here, at the
// sink, and not at the two Vet return sites — that keeps %w intact for
// errors.Is (sessionDied depends on it) and leaves a library caller the real
// value, for the same reason -json keeps it.
func die(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "mcpvet:", mcpvet.SafeText(err.Error()))
		os.Exit(1)
	}
}
