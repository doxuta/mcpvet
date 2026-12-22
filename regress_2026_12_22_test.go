package mcpvet

import (
	"slices"
	"strings"
	"testing"
)

// Regression test for tools that answer MCP 2025-11-25's -32042
// URLElicitationRequiredError.
//
// Until v0.15.0 mcpvet filed that answer as rejected_valid:
// `mcpvet fuzz -- npx -y @modelcontextprotocol/server-everything@1.0.0`
// exited 1 on trigger-url-elicitation ("MCP error -32042: This request
// requires browser-based authorization"). The tool did not refuse its input:
// it asked the user to finish something in a browser, and nobody is there to.
// So a well-formed -32042 says nothing about the input, like a declined
// elicitation, and a tool whose every schema-valid case got one was never
// reached: it is listed under not fuzzed instead of passing silently.
// Malformed -32042 data is something no client can act on and stays a finding.
func TestURLElicitationIsNotARejection(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a helper binary")
	}
	for _, env := range [][]string{
		{"MCPVET_URL_ELICIT"},
		{"MCPVET_URL_ELICIT", "MCPVET_OLD_PROTOCOL"}, // where -32042 is defined
	} {
		t.Run(strings.Join(env, "+"), func(t *testing.T) {
			r, byTool := fuzzTool(t, env...)
			if got := byTool["authorize"]; len(got) != 0 {
				t.Errorf("authorize validates its input and asks for a URL elicitation, want no findings, got %+v", got)
			}
			if !slices.Contains(r.NeedsClient, "authorize (url_elicitation)") {
				t.Errorf("NeedsClient = %v, want authorize listed: no valid case reached its handler", r.NeedsClient)
			}
			bad := byTool["authorize_bad"]
			if len(bad) == 0 || bad[0].Kind != "rejected_valid" || !strings.Contains(bad[0].Detail, "malformed") {
				t.Errorf("authorize_bad sends -32042 with no data, want a rejected_valid naming the malformed data, got %+v", bad)
			}
			if slices.ContainsFunc(r.NeedsClient, func(s string) bool { return strings.HasPrefix(s, "authorize_bad") }) {
				t.Errorf("authorize_bad answered a finding, it must not also be listed as not fuzzed: %v", r.NeedsClient)
			}
			if len(byTool["lookup_city"]) == 0 {
				t.Error("lookup_city's known finding is missing: tools after authorize were not fuzzed")
			}
		})
	}
}
