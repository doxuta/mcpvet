package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The exit code of `check` is the product: CI fails the build on it. Until
// 2026-12-17 no test read it. Both halves of the gate could be deleted, the
// drift loop in Report.Failed or the os.Exit(1) in main, and the whole suite
// stayed green, because the package tests call Vet and Diff directly and the
// only binary tests leave through die. So this drives the built binary, and
// asserts the exit code itself, not just err != nil (die exits non-zero too).
//
// It also pins the line printed after a drift that does not fail the check:
// until v0.13.1 a new tool was listed under "DRIFT vs lockfile" and followed
// by "OK — tool surface matches the lockfile", which it did not.
func TestCheckExitCodeFollowsDrift(t *testing.T) {
	if testing.Short() {
		t.Skip("builds helper binaries")
	}
	dir := t.TempDir()
	server := filepath.Join(dir, "testserver")
	vet := filepath.Join(dir, "mcpvet")
	build(t, server, "../../internal/testserver")
	build(t, vet, ".")
	lockPath := filepath.Join(dir, "mcp.lock.json")

	run := func(env string, args ...string) (int, string) {
		t.Helper()
		cmd := exec.Command(vet, append(append([]string{}, args...), "-lock", lockPath, "--", server)...)
		cmd.Env = os.Environ()
		if env != "" {
			cmd.Env = append(cmd.Env, env)
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		var exit *exec.ExitError
		switch {
		case err == nil:
			return 0, stdout.String()
		case errors.As(err, &exit):
			if stderr.Len() > 0 {
				t.Logf("stderr: %s", stderr.String())
			}
			return exit.ExitCode(), stdout.String()
		}
		t.Fatalf("mcpvet %v: %v", args, err)
		return 0, ""
	}

	const matches = "OK — tool surface matches the lockfile"

	if code, out := run("", "lock"); code != 0 {
		t.Fatalf("lock exited %d:\n%s", code, out)
	}

	code, out := run("", "check")
	if code != 0 || !strings.Contains(out, matches) || strings.Contains(out, "DRIFT") {
		t.Errorf("unchanged server: exit %d, want 0 and %q with no drift:\n%s", code, matches, out)
	}

	// A new tool is reported but is not breaking (README: "Cosmetic changes
	// are reported but don't fail"). MCPVET_MANY_TOOLS=1 adds exactly one.
	code, out = run("MCPVET_MANY_TOOLS=1", "check")
	if code != 0 {
		t.Errorf("a non-breaking drift failed the check: exit %d, want 0:\n%s", code, out)
	}
	if !strings.Contains(out, "filler_00") || !strings.Contains(out, "added") {
		t.Errorf("the added tool is not reported:\n%s", out)
	}
	if strings.Contains(out, matches) {
		t.Errorf("a drift was listed and then the surface was said to match the lockfile:\n%s", out)
	}
	if !strings.Contains(out, "OK — no breaking drift (1 non-breaking change above)") {
		t.Errorf("no OK line that names the non-breaking change:\n%s", out)
	}

	// The README's first demo: a rewritten description must fail CI.
	code, out = run("MCPVET_DEMO_DRIFT=1", "check")
	if code != 1 {
		t.Errorf("a rewritten description: exit %d, want 1:\n%s", code, out)
	}
	if !strings.Contains(out, " ! greet") || !strings.Contains(out, "description_changed") || strings.Contains(out, "OK —") {
		t.Errorf("want a breaking description_changed line and no OK line:\n%s", out)
	}

	// The same through -json, the form a CI script is likelier to parse.
	code, out = run("MCPVET_DEMO_DRIFT=1", "check", "-json")
	if code != 1 {
		t.Errorf("-json with a rewritten description: exit %d, want 1:\n%s", code, out)
	}
	var report struct {
		Drifts []struct{ Tool, Kind string }
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("-json output does not decode: %v\n%s", err, out)
	}
	if len(report.Drifts) != 1 || report.Drifts[0].Tool != "greet" || report.Drifts[0].Kind != "description_changed" {
		t.Errorf("-json drifts = %+v, want one description_changed on greet", report.Drifts)
	}
}
