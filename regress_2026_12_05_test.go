package mcpvet

import (
	"strings"
	"testing"
)

// Regression test for tools that ask the user before they act.
//
// Until v0.11.0 mcpvet's client declared no elicitation, so a tool that
// elicits (server-everything's trigger-elicitation-request,
// trigger-multi-step-elicitation, trigger-url-elicitation) answered every case
// with -32021 and was listed as not fuzzed: none of its input handling was
// seen. The client now declares elicitation (form and url) and declines every
// request. confirm asks with elicitation/create and answers a decline with a
// tool error (isError); confirm_strict asks through a multi round-trip result
// and answers a decline with a JSON-RPC error. Either is the tool reacting to
// the user, not refusing valid input, so neither may be a rejected_valid.
func TestDeclinedElicitationIsFuzzed(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a helper binary")
	}
	for _, env := range [][]string{
		{"MCPVET_ELICIT"},                        // 2026-07-28: input_required asks
		{"MCPVET_ELICIT", "MCPVET_NO_PING"},      // 2026-07-28 without ping
		{"MCPVET_ELICIT", "MCPVET_OLD_PROTOCOL"}, // 2025-11-25: elicitation/create
	} {
		t.Run(strings.Join(env, "+"), func(t *testing.T) {
			r, byTool := fuzzTool(t, env...)
			if len(r.NeedsClient) != 0 {
				t.Errorf("NeedsClient = %v, want none: mcpvet declares elicitation", r.NeedsClient)
			}
			tools := []string{"confirm_strict"}
			if strings.Contains(strings.Join(env, ","), "OLD_PROTOCOL") {
				tools = append(tools, "confirm") // it sends elicitation/create itself
			}
			for _, tool := range tools {
				if got := byTool[tool]; len(got) != 0 {
					t.Errorf("%s validates its input and handles a decline, want no findings, got %+v", tool, got)
				}
			}
			if len(byTool["lookup_city"]) == 0 {
				t.Error("lookup_city's known finding is missing: tools after confirm were not fuzzed")
			}
		})
	}
}
