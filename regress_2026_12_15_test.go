package mcpvet

import (
	"encoding/json"
	"fmt"
	"sort"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
)

// recursiveNode is the shape pydantic emits for a self-referencing model.
const recursiveNode = `{"type":"object","properties":{"next":{"anyOf":[{"$ref":"#/$defs/Node"},{"type":"null"}]}}}`

// withRecursiveField adds an optional recursive field to an oracle shape.
func withRecursiveField(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	var node any
	json.Unmarshal([]byte(recursiveNode), &node)
	defs, _ := m["$defs"].(map[string]any)
	if defs == nil {
		defs = map[string]any{}
		m["$defs"] = defs
	}
	defs["Node"] = node
	if props, ok := m["properties"].(map[string]any); ok {
		props["tree"] = map[string]any{"$ref": "#/$defs/Node"}
	}
	return m
}

// Until jsonschema-go v0.4.4 every schema with a $ref left after inlining was
// kept from the validator, so one recursive field took the second opinion off
// the whole tool: a keyword the generator does not model then became a false
// finding against a correct server. Each oracle shape, given a recursive
// field, must be graded as the flat shape is: no asserted case the schema
// itself contradicts.
func TestRecursiveSchemaIsGraded(t *testing.T) {
	names := make([]string, 0, len(oracleSchemas))
	for n := range oracleSchemas {
		names = append(names, n)
	}
	sort.Strings(names)
	asserted := 0
	for _, name := range names {
		m := withRecursiveField(t, oracleSchemas[name])
		raw, _ := json.Marshal(m)
		var js jsonschema.Schema
		if err := json.Unmarshal(raw, &js); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		rs, err := js.Resolve(nil)
		if err != nil {
			t.Fatalf("%s: resolve: %v", name, err)
		}
		var input any
		json.Unmarshal(raw, &input)
		for _, c := range GenerateCases(input) {
			if c.Expect == ExpectEither {
				continue
			}
			asserted++
			b, _ := json.Marshal(c.Args)
			var inst any
			json.Unmarshal(b, &inst)
			verr := rs.Validate(inst)
			switch {
			case c.Expect == ExpectAccept && verr != nil:
				t.Errorf("%s/%s: mcpvet demands accept, schema rejects %s: %v", name, c.Name, b, verr)
			case c.Expect == ExpectReject && verr == nil:
				t.Errorf("%s/%s: mcpvet demands reject, schema accepts %s", name, c.Name, b)
			}
		}
	}
	t.Logf("%d recursive shapes, %d asserted", len(names), asserted)
}

// A fan of branching refs still takes 2^n steps in jsonschema-go v0.4.4, and a
// goroutine stuck in Validate cannot be stopped: the pass that inlines it runs
// out of budget, and that alone must keep the validator away. This fails fast
// where TestHostileRefsNeverReachTheValidator would hang.
func TestFanGetsNoValidator(t *testing.T) {
	fan := `{"$defs":{`
	for i := 0; i < 40; i++ {
		fan += `"d` + itoa(i) + `":{"anyOf":[{"$ref":"#/$defs/d` + itoa(i+1) + `"},{"$ref":"#/$defs/d` + itoa(i+1) + `"}]},`
	}
	fan += `"d40":{"type":"string"}},"type":"object","properties":{"a":{"$ref":"#/$defs/d0"}}}`
	m, ok := mustSchema(t, fan).(map[string]any)
	if !ok {
		t.Fatal("not an object")
	}
	if _, complete := inlineRefsChecked(m); complete {
		t.Error("a 2^40 fan inlined completely: the budget did not stop it")
	}
}

// A cycle on the same instance is an error in v0.4.4, not a rejection: the
// validator must say it has no opinion, so the generator's reading stands
// rather than every reject case being kept and every accept case dropped.
func TestCycleIsNoOpinion(t *testing.T) {
	m := mustSchema(t, `{"$defs":{"A":{"$ref":"#/$defs/A"}},"type":"object","properties":{"a":{"$ref":"#/$defs/A"},"s":{"type":"string"}}}`).(map[string]any)
	inlined, complete := inlineRefsChecked(m)
	check := newValidator(inlined)
	if !complete || check == nil {
		t.Fatalf("a local self-reference got no validator (complete %v)", complete)
	}
	if _, known := check(map[string]any{"a": 1}); known {
		t.Error("a reference cycle was read as a verdict")
	}
	if accept, known := check(map[string]any{"s": 1}); !known || accept {
		t.Errorf("s = 1 off the cycle: accept %v known %v, want a known reject", accept, known)
	}
}

func itoa(i int) string { return fmt.Sprint(i) }
