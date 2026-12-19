package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// -skip names the tools fuzz must never call. Until 2026-12-19 a name that
// matched no tool was ignored without a word, so a typo, or the space in
// -skip "lookup_city, slow", called the very tool the user had excluded. The
// server logs each tools/call here, because "no finding" is not "not called".
func TestSkipNeverCallsWhatItCannotMatch(t *testing.T) {
	if testing.Short() {
		t.Skip("builds helper binaries")
	}
	dir := t.TempDir()
	server := filepath.Join(dir, "testserver")
	vet := filepath.Join(dir, "mcpvet")
	build(t, server, "../../internal/testserver")
	build(t, vet, ".")

	for _, c := range []struct {
		name, mode, skip string
		code             int
		stderr           string // must appear on stderr
		calls            bool   // whether any tool is called at all
	}{
		{"exact names", "fuzz", "lookup_city,slow", 0, "", true},
		{"space after the comma", "fuzz", "lookup_city, slow", 0, "", true},
		{"typo", "fuzz", "lookup_city,slwo", 1, `"slwo"`, false},
		{"wrong case", "fuzz", "lookup_city,Slow", 1, `"Slow"`, false},
		{"lock calls no tool, so the name is harmless", "lock", "slwo", 0, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			work := t.TempDir()
			callLog := filepath.Join(work, "calls")
			cmd := exec.Command(vet, c.mode, "-timeout", "1s", "-skip", c.skip, "--", server)
			cmd.Dir = work
			cmd.Env = append(os.Environ(), "MCPVET_CALL_LOG="+callLog)
			var stderr strings.Builder
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			code := 0
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				code = exit.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			calls, err := os.ReadFile(callLog)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if code != c.code || !strings.Contains(stderr.String(), c.stderr) {
				t.Errorf("exit %d, want %d with %s on stderr\nstdout: %s\nstderr: %s", code, c.code, c.stderr, out, stderr.String())
			}
			if strings.Contains(string(calls), "slow") {
				t.Errorf("-skip %q: slow was called", c.skip)
			}
			if got := len(calls) > 0; got != c.calls {
				t.Errorf("tools called = %t, want %t: %q", got, c.calls, calls)
			}
		})
	}
}

// fuzz runs without a lockfile, but until 2026-12-19 it then said "OK — tool
// surface matches the lockfile", so a wrong -lock path read as a passed drift
// check. With -json only stderr can carry the warning.
func TestFuzzWithoutLockfileDoesNotClaimAMatch(t *testing.T) {
	if testing.Short() {
		t.Skip("builds helper binaries")
	}
	dir := t.TempDir()
	server := filepath.Join(dir, "testserver")
	vet := filepath.Join(dir, "mcpvet")
	build(t, server, "../../internal/testserver")
	build(t, vet, ".")
	lockPath := filepath.Join(dir, "mcp.lock.json")

	const claim = "matches the lockfile"
	run := func(args ...string) (stdout, stderr string) {
		t.Helper()
		cmd := exec.Command(vet, append(args, "-lock", lockPath, "-skip", "lookup_city,slow", "--", server)...)
		var errBuf strings.Builder
		cmd.Stderr = &errBuf
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("mcpvet %v: %v\n%s%s", args, err, out, errBuf.String())
		}
		return string(out), errBuf.String()
	}

	warning := "mcpvet: warning: no lockfile at " + lockPath + ", so drift was not checked\n"
	out, stderr := run("fuzz")
	if strings.Contains(out, claim) || !strings.Contains(out, "OK — every generated case behaved") || stderr != warning {
		t.Errorf("no lockfile:\nstdout: %s\nstderr: %s", out, stderr)
	}
	if _, stderr := run("fuzz", "-json"); stderr != warning {
		t.Errorf("no lockfile, -json: stderr %q, want %q", stderr, warning)
	}
	run("lock")
	out, stderr = run("fuzz")
	if !strings.Contains(out, "OK — tool surface "+claim+" and every generated case behaved") || stderr != "" {
		t.Errorf("with a lockfile:\nstdout: %s\nstderr: %s", out, stderr)
	}
}
