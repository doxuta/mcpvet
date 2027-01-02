package mcpvet

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Regression test for a tool surface the lockfile did not record.
//
// MCP lets a tool declare an outputSchema, and a client that has one
// validates the tool's structuredContent against it. Until v0.16.1 mcpvet
// checked outputSchema for dangling $refs (v0.9.0) but did not lock it: a
// server update that changed a result field from a number to a string, or
// dropped the output schema altogether, passed `check` with OK.
func TestOutputSchemaDrift(t *testing.T) {
	v1 := mustSchema(t, `{"type":"object","properties":{"temp":{"type":"number"}},"required":["temp"]}`)
	v2 := mustSchema(t, `{"type":"object","properties":{"temp":{"type":"string"}},"required":["temp"]}`)
	docs := mustSchema(t, `{"type":"object","properties":{"temp":{"type":"number","description":"Celsius"}},"required":["temp"]}`)
	in := mustSchema(t, `{"type":"object","properties":{"city":{"type":"string"}}}`)
	lock := func(out any) Lock {
		return BuildLock(ServerInfo{Name: "s", Version: "1"},
			[]ToolSurface{{Name: "weather", Description: "d", InputSchema: in, OutputSchema: out}})
	}
	for name, tc := range map[string]struct {
		old, now any
		breaking bool
		detail   string
	}{
		"shape changed": {v1, v2, true, "output schema shape changed"},
		"schema added":  {nil, v1, true, "was: none"},
		"schema gone":   {v1, nil, true, "now: none"},
		"docs only":     {v1, docs, false, "shape is equivalent"},
	} {
		t.Run(name, func(t *testing.T) {
			d := Diff(lock(tc.old), lock(tc.now))
			if len(d) != 1 || d[0].Kind != "output_schema_changed" || d[0].Tool != "weather" {
				t.Fatalf("want one output_schema_changed drift on weather, got %+v", d)
			}
			if d[0].Breaking() != tc.breaking {
				t.Errorf("Breaking() = %t, want %t (%q)", d[0].Breaking(), tc.breaking, d[0].Detail)
			}
			if !strings.Contains(d[0].Detail, tc.detail) {
				t.Errorf("detail %q does not say %q", d[0].Detail, tc.detail)
			}
			r := Report{Drifts: d}
			if r.Failed() != tc.breaking {
				t.Errorf("Report.Failed() = %t, want %t", r.Failed(), tc.breaking)
			}
		})
	}
	if d := Diff(lock(v1), lock(v1)); len(d) != 0 {
		t.Errorf("unchanged output schema reported: %+v", d)
	}
	if d := Diff(lock(nil), lock(nil)); len(d) != 0 {
		t.Errorf("a tool without an output schema reported: %+v", d)
	}
}

// A lock written by v0.16.1 or older has no output schema fields. Checking it
// must not flag any tool, with or without an output schema; `lock` again
// starts recording.
func TestLockWithoutOutputSchemaIsNotDrift(t *testing.T) {
	out := mustSchema(t, `{"type":"object","properties":{"temp":{"type":"number"}}}`)
	live := BuildLock(ServerInfo{}, []ToolSurface{{Name: "a", OutputSchema: out}, {Name: "b"}})
	old := Lock{Version: live.Version, Server: live.Server, Tools: append([]ToolLock(nil), live.Tools...)}
	for i := range old.Tools {
		if old.Tools[i].OutputSchemaHash == "" || old.Tools[i].OutputSchemaShape == "" {
			t.Fatalf("BuildLock left the output schema of %s unrecorded: %+v", old.Tools[i].Name, old.Tools[i])
		}
		old.Tools[i].OutputSchemaHash, old.Tools[i].OutputSchemaShape = "", ""
	}
	if d := Diff(old, live); len(d) != 0 {
		t.Fatalf("pre-output-schema lock reported drift: %+v", d)
	}
	// A tool that did change is compared field by field: only the real
	// change is reported, not the output schema the old lock never saw.
	rewritten := BuildLock(ServerInfo{}, []ToolSurface{{Name: "a", Description: "new", OutputSchema: out}, {Name: "b"}})
	if d := Diff(old, rewritten); len(d) != 1 || d[0].Kind != "description_changed" {
		t.Fatalf("pre-output-schema lock, description rewritten: want one description_changed, got %+v", d)
	}
}

// Twins (tools that share a name) are matched to their unchanged stored copy
// by the whole locked surface. A field an old lock does not have must not
// break that match: before this fix, a lock written before annotations were
// recorded paired the twins in lockfile order once one was dropped, and
// `check` reported a description rewrite that never happened next to the
// removal.
func TestOldLockTwinsStillMatch(t *testing.T) {
	schema := mustSchema(t, `{"type":"object","properties":{"q":{"type":"string"}}}`)
	out := mustSchema(t, `{"type":"object","properties":{"hits":{"type":"array"}}}`)
	tr := true
	a := ToolSurface{Name: "search", Description: "Search the web.", InputSchema: schema, OutputSchema: out, Annotations: &Hints{ReadOnly: &tr}}
	b := ToolSurface{Name: "search", Description: "Search the local index.", InputSchema: schema, OutputSchema: out, Annotations: &Hints{ReadOnly: &tr}}
	lock := func(tools ...ToolSurface) Lock { return BuildLock(ServerInfo{Name: "s", Version: "1"}, tools) }
	strip := func(l Lock, annotations bool) Lock {
		l.Tools = append([]ToolLock(nil), l.Tools...)
		for i := range l.Tools {
			l.Tools[i].OutputSchemaHash, l.Tools[i].OutputSchemaShape = "", ""
			if annotations {
				l.Tools[i].Annotations = ""
			}
		}
		return l
	}
	for _, annotations := range []bool{false, true} {
		stored := strip(lock(a, b), annotations)
		for _, live := range []Lock{lock(a), lock(b)} {
			d := Diff(stored, live)
			if len(d) != 1 || d[0].Kind != "removed" {
				t.Errorf("old lock (annotations stripped: %t), one twin dropped: want one removed, got %+v", annotations, d)
			}
		}
		if d := Diff(stored, lock(b, a)); len(d) != 0 {
			t.Errorf("old lock (annotations stripped: %t), twins unchanged: got %+v", annotations, d)
		}
	}
}

// End to end: lock a live server, change the output schema it sends, check.
func TestOutputSchemaDriftFailsCheck(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a helper binary")
	}
	bin := buildTestServer(t)
	ctx := context.Background()
	vet := func(v string) *Report {
		t.Setenv("MCPVET_OUTPUT_SCHEMA", v)
		r, err := Vet(ctx, Options{Command: bin, Timeout: 2 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	before := vet("number")
	for _, tl := range before.Lock.Tools {
		if tl.Name == "greet" && tl.OutputSchemaShape != noOutputSchema {
			t.Errorf("greet declares no outputSchema but is locked as %q", tl.OutputSchemaShape)
		}
	}
	after := vet("string")
	r := Report{Drifts: Diff(before.Lock, after.Lock)}
	if len(r.Drifts) != 1 || r.Drifts[0].Tool != "lookup_city" || r.Drifts[0].Kind != "output_schema_changed" || !r.Failed() {
		t.Fatalf("want one breaking output_schema_changed drift on lookup_city, got %+v", r.Drifts)
	}
}
