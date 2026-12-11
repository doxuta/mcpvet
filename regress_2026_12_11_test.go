package mcpvet

import (
	"encoding/json"
	"strings"
	"testing"
)

// Regression test for integer arguments written with a fraction.
//
// JSON Schema 2020-12 Validation §6.1.1: "integer" matches any number with a
// zero fractional part, so {"n": 1.0} is valid against {"type": "integer"}.
// (Core §6.3 asks producers not to write integers that way; it is a SHOULD NOT
// for whoever writes the JSON, not leave for a server to refuse it.) go-sdk
// v1.9.0 (go-sdk#1569, fixed in v1.9.1) validated 3.0 and 1e2 as integers and
// then failed the typed decode with isError. mcpvet only ever sent 1, so it
// reported such a server clean. Each plain integer property now gets one case
// with the same value written as 1.0, expected to be accepted.
func TestIntegralFloatIsAValidInteger(t *testing.T) {
	cases := GenerateCases(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"n":    map[string]any{"type": "integer", "minimum": 3},
			"e":    map[string]any{"type": "integer", "enum": []any{1, 2}},
			"name": map[string]any{"type": "string"},
		},
		"required": []any{"n"},
	})
	var got []Case
	for _, c := range cases {
		if strings.HasPrefix(c.Name, "integral:") {
			got = append(got, c)
		}
	}
	if len(got) != 1 || got[0].Name != "integral:n" {
		t.Fatalf("want exactly one integral:n case (not for an enum or a string), got %+v", got)
	}
	if got[0].Expect != ExpectAccept {
		t.Errorf("integral:n expect = %v, want accept", got[0].Expect)
	}
	raw, err := json.Marshal(got[0].Args)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"n":3.0`) {
		t.Errorf("on the wire %s, want n written as 3.0", raw)
	}
}

func TestIntegralFloatRefusalIsAFinding(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a helper binary")
	}
	_, byTool := fuzzTool(t, "MCPVET_INTEGRAL_FLOAT_REFUSED")
	var hit bool
	for _, f := range byTool["count"] {
		if f.Kind == "rejected_valid" && f.Case == "integral:n" {
			hit = true
		} else {
			t.Errorf("count: unexpected finding %+v", f)
		}
	}
	if !hit {
		t.Errorf("count refuses n=1.0, which its schema accepts; want rejected_valid on integral:n, got %+v", byTool["count"])
	}
	// greet decodes "times" into a Go int through the SDK's typed AddTool:
	// on go-sdk v1.9.0 that refused 1.0 (go-sdk#1569), from v1.9.1 it does not.
	if got := byTool["greet"]; len(got) != 0 {
		t.Errorf("greet (typed go-sdk handler) want no findings, got %+v", got)
	}
}
