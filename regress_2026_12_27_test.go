package mcpvet

import (
	"context"
	"testing"
	"time"
)

// An input schema whose root is not a JSON object at all: true (valid JSON
// Schema for "anything"), false, null, an array or a string. MCP requires an
// object and the Go SDK will not register anything else, but a server built
// on another SDK, or by hand, can send any JSON on the wire. The path from the
// SDK client's decoded value through decodeSchema, the lock and the checks had
// no test: MCPVET_ROOT_SCHEMA only accepted objects until now.
//
// Each root must be one breaking schema_not_object finding on that tool, in
// both lock and fuzz, without an error and without costing the other tools.
func TestNonObjectRootSchemaOnTheWire(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a helper binary")
	}
	bin := buildTestServer(t)
	for _, raw := range []string{`true`, `false`, `null`, `[]`, `"object"`, `3`} {
		t.Run(raw, func(t *testing.T) {
			t.Setenv("MCPVET_ROOT_SCHEMA", raw)
			for _, fuzz := range []bool{false, true} {
				report, err := Vet(context.Background(), Options{
					Command: bin, Fuzz: fuzz, Timeout: 3 * time.Second,
					SkipTools: []string{"greet", "lookup_city", "slow"},
				})
				if err != nil {
					t.Fatalf("fuzz=%v: one malformed schema failed the whole run: %v", fuzz, err)
				}
				if report.ToolCount != 4 {
					t.Errorf("fuzz=%v: want 4 tools listed, got %d", fuzz, report.ToolCount)
				}
				if len(report.Findings) != 1 {
					t.Fatalf("fuzz=%v: want exactly one finding, got %+v", fuzz, report.Findings)
				}
				f := report.Findings[0]
				if f.Tool != "rooted" || f.Kind != "schema_not_object" || !f.Breaking {
					t.Errorf("fuzz=%v: want a breaking schema_not_object on rooted, got %+v", fuzz, f)
				}
				if !report.Failed() {
					t.Errorf("fuzz=%v: a tool with no object input schema passed the gate", fuzz)
				}
			}
		})
	}
}
