package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// `lock` against a server whose skills/list fails used to write a lockfile
// with no skills in it and exit 0, with only a warning on stderr. Run over an
// existing lockfile, that dropped every skill pin, and the next `check` passed
// a server that had rewritten its skill files and added allowed-tools: Bash:
// each skill was merely "added", which is not breaking.
func TestLockRefusesWhenSkillsListFails(t *testing.T) {
	if testing.Short() {
		t.Skip("builds helper binaries")
	}
	dir := t.TempDir()
	server := filepath.Join(dir, "testserver")
	vet := filepath.Join(dir, "mcpvet")
	build(t, server, "../../internal/testserver")
	build(t, vet, ".")

	run := func(mode, lockPath string, env ...string) (int, string) {
		t.Helper()
		cmd := exec.Command(vet, mode, "-lock", lockPath, "--", server)
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			t.Fatalf("mcpvet %s: %v", mode, err)
		}
		return cmd.ProcessState.ExitCode(), string(out)
	}

	lockPath := filepath.Join(dir, "mcp.lock.json")
	if code, out := run("lock", lockPath, "MCPVET_SKILLS=1"); code != 0 {
		t.Fatalf("lock exited %d:\n%s", code, out)
	}
	before, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}

	code, out := run("lock", lockPath, "MCPVET_SKILLS=1", "MCPVET_SKILLS_FAIL=1")
	if code != 1 || !strings.Contains(out, "skill store unavailable") || strings.Contains(out, "locked") {
		t.Errorf("re-lock with skills/list failing: exit %d, want 1 with the server's error and no \"locked\" line:\n%s", code, out)
	}
	if after, err := os.ReadFile(lockPath); err != nil || !bytes.Equal(before, after) {
		t.Errorf("the failed re-lock changed the lockfile (err %v):\n%s", err, after)
	}

	// What the surviving pins are for.
	code, out = run("check", lockPath, "MCPVET_SKILLS=1", "MCPVET_SKILL_DRIFT=1")
	if code != 1 || !strings.Contains(out, "skill_files_changed") {
		t.Errorf("rewritten skill after the failed re-lock: exit %d, want 1 and skill_files_changed:\n%s", code, out)
	}

	first := filepath.Join(dir, "first", "mcp.lock.json")
	if code, out := run("lock", first, "MCPVET_SKILLS=1", "MCPVET_SKILLS_FAIL=1"); code != 1 {
		t.Errorf("first lock with skills/list failing: exit %d, want 1:\n%s", code, out)
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Errorf("a refused first lock left a file behind (err %v)", err)
	}

	// Control: a finding that leaves the lock complete is still a warning.
	other := filepath.Join(dir, "other.lock.json")
	code, out = run("lock", other, "MCPVET_DANGLING_REF=output")
	if code != 0 || !strings.Contains(out, "warning: upload") {
		t.Errorf("lock with an unrelated finding: exit %d, want 0 and a warning:\n%s", code, out)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("lock with an unrelated finding wrote nothing: %v", err)
	}
}
