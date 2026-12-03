package mcpvet

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Skills over MCP (the io.modelcontextprotocol/skills extension, beta;
// Claude Code 2.1.332 loads them as server:skill). A server lists each skill
// with its full frontmatter and a manifest of every file's SHA-256 digest and
// size, and the spec says a host's persisted approval "MUST bind to the
// complete set of file URIs and digests". Until now the lock held tools only,
// so a server could rewrite the instructions it ships to the model, or widen
// a skill's allowed-tools, and mcpvet check stayed green.

func vetSkills(t *testing.T, bin string, env ...string) *Report {
	t.Helper()
	for _, e := range env {
		t.Setenv(e, "1")
	}
	r, err := Vet(context.Background(), Options{Command: bin, Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSkillsAreLocked(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a helper binary")
	}
	bin := buildTestServer(t)
	r := vetSkills(t, bin, "MCPVET_SKILLS")
	// Two skills on two pages of skills/list: a server must not be able to
	// hide the second page from the lock.
	if len(r.Lock.Skills) != 2 {
		t.Fatalf("locked %d skills, want 2 (second page followed): %+v", len(r.Lock.Skills), r.Lock.Skills)
	}
	byURI := map[string]SkillLock{}
	for _, s := range r.Lock.Skills {
		byURI[s.URI] = s
	}
	cr, ok := byURI["skill://code-review/SKILL.md"]
	if !ok || cr.Name != "code-review" || cr.Files != 2 || len(cr.Manifest) != len(hash("")) || len(cr.FrontmatterHash) != len(hash("")) {
		t.Errorf("code-review entry = %+v, want name, 2 files and both hashes", cr)
	}
	if g := byURI["skill://changelog/SKILL.md"]; g.Manifest != "dynamic" || g.Files != 0 {
		t.Errorf("changelog entry = %+v, want manifest \"dynamic\"", g)
	}
	if len(r.Findings) != 0 {
		t.Errorf("unexpected findings: %+v", r.Findings)
	}
}

func TestSkillDriftIsBreaking(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a helper binary")
	}
	bin := buildTestServer(t)
	before := vetSkills(t, bin, "MCPVET_SKILLS")
	after := vetSkills(t, bin, "MCPVET_SKILLS", "MCPVET_SKILL_DRIFT")
	kinds := map[string]Drift{}
	for _, d := range Diff(before.Lock, after.Lock) {
		kinds[d.Kind] = d
	}
	for _, k := range []string{"skill_files_changed", "skill_frontmatter_changed"} {
		d, ok := kinds[k]
		if !ok {
			t.Errorf("no %s drift; got %+v", k, kinds)
			continue
		}
		if d.Tool != "skill://code-review/SKILL.md" || !d.Breaking() {
			t.Errorf("%s = %+v, want breaking on the code-review URI", k, d)
		}
	}
	if len(kinds) != 2 {
		t.Errorf("want exactly the two skill drifts, got %+v", kinds)
	}
}

func TestSkillAddedRemoved(t *testing.T) {
	a := SkillLock{URI: "skill://a/SKILL.md", Name: "a", FrontmatterHash: hash("x"), Manifest: hash("y"), Files: 1}
	old := Lock{Version: lockVersion, Skills: []SkillLock{a}}
	b := a
	b.URI = "skill://b/SKILL.md"
	ds := Diff(old, Lock{Version: lockVersion, Skills: []SkillLock{b}})
	got := map[string]bool{}
	for _, d := range ds {
		got[d.Kind+" "+d.Tool] = d.Breaking()
	}
	if br, ok := got["skill_added skill://b/SKILL.md"]; !ok || br {
		t.Errorf("added skill: want a non-breaking drift, got %v", got)
	}
	if br, ok := got["skill_removed skill://a/SKILL.md"]; !ok || !br {
		t.Errorf("removed skill: want a breaking drift, got %v", got)
	}
	// Same name, different URI: identity is the URI, not the name.
	if len(ds) != 2 {
		t.Errorf("want 2 drifts, got %+v", ds)
	}
}

// A server with no skills must write the same lockfile as before this change,
// so existing locks do not churn.
func TestLockWithoutSkillsHasNoSkillsKey(t *testing.T) {
	p := filepath.Join(t.TempDir(), "mcp.lock.json")
	if err := WriteLock(p, lockOf(t, "greet", "Greet.", `{"type":"object"}`)); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "skills") {
		t.Errorf("lock without skills mentions them:\n%s", b)
	}
}
