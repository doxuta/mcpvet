package mcpvet

import (
	"strings"
	"testing"
)

// Regression test for MCP 2026-07-28 multi round-trip results.
//
// On that revision a tool can answer a call with resultType
// "input_required": it needs the client to answer a request first (roots,
// sampling, elicitation) and then retry. @modelcontextprotocol/server-everything
// 2.3.1's get-roots-list does this on every call. The go-sdk v1.7.0 client
// mcpvet uses cannot decode that result ("unexpected end of JSON input"), so
// mcpvet v0.9.1 reported each schema-valid case as a false rejected_valid.
// Like -32021, it is the server asking the client for something, not a
// server bug: the tool is listed as not fuzzed.
func TestInputRequiredIsNotFuzzed(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a helper binary")
	}
	for _, env := range [][]string{
		{"MCPVET_INPUT_REQUIRED"},
		{"MCPVET_INPUT_REQUIRED", "MCPVET_NO_PING"},
	} {
		t.Run(strings.Join(env, "+"), func(t *testing.T) {
			r, byTool := fuzzTool(t, env...)
			if got := byTool["roots"]; len(got) != 0 {
				t.Errorf("roots answers input_required, want no findings, got %+v", got)
			}
			want := "roots (input_required: roots/list)"
			if got := strings.Join(r.NeedsClient, ","); got != want {
				t.Errorf("NeedsClient = %q, want %q", got, want)
			}
			if len(byTool["lookup_city"]) == 0 {
				t.Error("lookup_city's known finding is missing: tools after roots were not fuzzed")
			}
		})
	}
}

// The mark of an input_required answer must not outlive its call. refresh
// answers input_required, the go-sdk client answers roots/list and retries,
// and the retry succeeds: the mark is still set when that call returns. The
// next call that fails for another reason (strict refusing bad input with
// -32602) must stay an ordinary rejection, not a tool listed as needing the
// client. Without the reset before each call, strict was filed under
// "not fuzzed" as "strict (input_required: roots/list)".
func TestCompletedInputRequiredDoesNotLeak(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a helper binary")
	}
	r, byTool := fuzzTool(t, "MCPVET_INPUT_REQUIRED_ONCE", "MCPVET_PROTOCOL_REJECT")
	if len(r.NeedsClient) != 0 {
		t.Errorf("NeedsClient = %v, want none: refresh completes its round trip, strict needs nothing", r.NeedsClient)
	}
	if got := byTool["refresh"]; len(got) != 0 {
		t.Errorf("refresh completes after one round trip, want no findings, got %+v", got)
	}
	if got := byTool["strict"]; len(got) != 0 {
		t.Errorf("strict rejects bad input with -32602 and accepts good input, want no findings, got %+v", got)
	}
}
