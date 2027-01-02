package mcpvet

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Lock is the snapshot of a server's tool surface — the "package-lock" for an
// agent's tools. Descriptions are hashed as well as schemas: a silently
// rewritten description is a prompt-injection vector even when the schema is
// unchanged.
type Lock struct {
	Version int        `json:"version"`
	Server  ServerInfo `json:"server"`
	Tools   []ToolLock `json:"tools"`
	// Skills are the server's Skills over MCP, when it declares them.
	Skills []SkillLock `json:"skills,omitempty"`
}

// ServerInfo identifies the server that produced the lock.
type ServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// ToolLock is one tool's locked surface.
type ToolLock struct {
	Name            string `json:"name"`
	DescriptionHash string `json:"description_sha256"`
	DescriptionLen  int    `json:"description_len"`
	SchemaHash      string `json:"input_schema_sha256"`
	SchemaShape     string `json:"input_schema_shape"`
	Required        string `json:"required,omitempty"`
	TaskSupport     string `json:"task_support,omitempty"` // "" is the spec default, forbidden
	// Annotations are the tool's behaviour hints with the spec defaults
	// applied. Clients act on them (Claude Code 2.1.307 retries only
	// read-only or idempotent tools), so a flip changes what the agent does.
	// "" means the lock predates this field and is not compared.
	Annotations string `json:"annotations,omitempty"`
	// OutputSchemaHash and OutputSchemaShape record the tool's outputSchema,
	// which clients validate structuredContent against; both are "none" when
	// the tool has none. "" means the lock predates these fields (v0.16.1 and
	// older) and they are not compared.
	OutputSchemaHash  string `json:"output_schema_sha256,omitempty"`
	OutputSchemaShape string `json:"output_schema_shape,omitempty"`
}

// noOutputSchema marks a tool that declares no outputSchema.
const noOutputSchema = "none"

const lockVersion = 1

// BuildLock snapshots the given tools.
func BuildLock(server ServerInfo, tools []ToolSurface) Lock {
	l := Lock{Version: lockVersion, Server: server}
	for _, t := range tools {
		tl := ToolLock{
			Name:            t.Name,
			DescriptionHash: hash(t.Description),
			DescriptionLen:  len(t.Description),
			TaskSupport:     t.TaskSupport,
			Annotations:     t.Annotations.String(),
		}
		if s, ok := asSchema(t.InputSchema); ok {
			tl.SchemaShape = s.fingerprint()
			tl.Required = strings.Join(s.required(), ",")
		}
		tl.SchemaHash = hash(jsonToken(t.InputSchema))
		tl.OutputSchemaHash, tl.OutputSchemaShape = noOutputSchema, noOutputSchema
		if t.OutputSchema != nil {
			tl.OutputSchemaHash = hash(jsonToken(t.OutputSchema))
			tl.OutputSchemaShape = "json " + jsonToken(t.OutputSchema)
			if s, ok := asSchema(t.OutputSchema); ok {
				tl.OutputSchemaShape = s.fingerprint()
			}
		}
		l.Tools = append(l.Tools, tl)
	}
	// Names SHOULD be unique, but a server may list twins: order them by their
	// surface too, so the lockfile does not change when only the list order does.
	slices.SortFunc(l.Tools, func(a, b ToolLock) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.DescriptionHash, b.DescriptionHash),
			cmp.Compare(a.SchemaHash, b.SchemaHash), cmp.Compare(a.Required, b.Required),
			cmp.Compare(a.TaskSupport, b.TaskSupport), cmp.Compare(a.Annotations, b.Annotations),
			cmp.Compare(a.OutputSchemaHash, b.OutputSchemaHash))
	})
	return l
}

// ToolSurface is the part of an MCP tool mcpvet inspects.
type ToolSurface struct {
	Name         string
	Description  string
	InputSchema  any
	TaskSupport  string // execution.taskSupport; "" when absent or "forbidden"
	Annotations  *Hints // nil when the server sent none
	OutputSchema any    // nil when the server sent none
}

// Hints are the four behaviour hints of an MCP tool's annotations; nil means
// the server did not send that hint.
type Hints struct {
	ReadOnly, Destructive, Idempotent, OpenWorld *bool
}

// String renders the hints with the spec defaults applied (readOnlyHint
// false, destructiveHint true, idempotentHint false, openWorldHint true), so
// spelling out a default is not a change.
func (h *Hints) String() string {
	if h == nil {
		h = &Hints{}
	}
	v := func(b *bool, def bool) bool {
		if b == nil {
			return def
		}
		return *b
	}
	return fmt.Sprintf("readOnlyHint=%t destructiveHint=%t idempotentHint=%t openWorldHint=%t",
		v(h.ReadOnly, false), v(h.Destructive, true), v(h.Idempotent, false), v(h.OpenWorld, true))
}

// Drift is one difference between a stored lock and the live server.
//
// Tool is the name the server reported, verbatim; a caller that prints it must
// pass it through SafeText first. Detail is composed by mcpvet and every
// server-supplied value inside it is already escaped, so it prints as-is.
type Drift struct {
	Tool   string `json:"tool"`
	Kind   string `json:"kind"` // added, removed, description_changed, schema_changed, output_schema_changed, required_changed, ...
	Detail string `json:"detail"`
}

// Diff compares a stored lock against a freshly built one.
//
// Tools are paired by name. A server may list several tools under one name
// (MCP says names SHOULD be unique, not MUST), so a twin that is unchanged is
// first matched with its identical stored copy; only the twins left over are
// compared, added or removed.
// ponytail: leftover twins are paired in lockfile order, so when two twins of
// one name both change, which rewrite is reported against which stored twin is
// arbitrary; the drift count and kinds are still right.
func Diff(old, new Lock) []Drift {
	var out []Drift
	oldByName := map[string][]ToolLock{}
	for _, t := range old.Tools {
		oldByName[t.Name] = append(oldByName[t.Name], t)
	}
	newCount := map[string]int{}
	var changed []ToolLock
	for _, t := range new.Tools {
		newCount[t.Name]++
		if i := slices.IndexFunc(oldByName[t.Name], func(o ToolLock) bool { return sameSurface(o, t) }); i >= 0 {
			oldByName[t.Name] = slices.Delete(oldByName[t.Name], i, i+1)
			continue
		}
		changed = append(changed, t)
	}
	for _, t := range changed {
		olds := oldByName[t.Name]
		if len(olds) == 0 {
			detail := "tool is not in the lockfile"
			if n := newCount[t.Name]; n > 1 {
				detail = fmt.Sprintf("the server now lists %d tools with this name, the lockfile fewer", n)
			}
			out = append(out, Drift{t.Name, "added", detail})
			continue
		}
		oldByName[t.Name] = olds[1:]
		out = append(out, diffTool(olds[0], t)...)
	}
	for _, t := range old.Tools {
		if i := slices.Index(oldByName[t.Name], t); i >= 0 {
			oldByName[t.Name] = slices.Delete(oldByName[t.Name], i, i+1)
			detail := "tool disappeared from the server"
			if n := newCount[t.Name]; n > 0 {
				detail = fmt.Sprintf("one of the tools with this name disappeared; the server still lists %d", n)
			}
			out = append(out, Drift{t.Name, "removed", detail})
		}
	}
	return append(out, diffSkills(old.Skills, new.Skills)...)
}

// sameSurface reports whether a live tool is unchanged from a stored one,
// ignoring the fields the stored lock predates (diffTool does not compare
// them either). Without that, no tool in an older lock matched its twin
// exactly, and twins were paired in lockfile order.
func sameSurface(o, t ToolLock) bool {
	if o.Annotations == "" {
		t.Annotations = ""
	}
	if o.OutputSchemaHash == "" {
		t.OutputSchemaHash, t.OutputSchemaShape = "", ""
	}
	return o == t
}

// diffTool compares one stored tool with the live tool it is paired with.
func diffTool(o, t ToolLock) []Drift {
	var out []Drift
	if o.DescriptionHash != t.DescriptionHash {
		out = append(out, Drift{t.Name, "description_changed",
			fmt.Sprintf("description rewritten (%d → %d chars) — review for injected instructions", o.DescriptionLen, t.DescriptionLen)})
	}
	if o.SchemaHash != t.SchemaHash {
		detail := "input schema changed"
		if o.SchemaShape != t.SchemaShape {
			detail = fmt.Sprintf("input schema shape changed:\n    was: %s\n    now: %s",
				shapeText(o.SchemaShape), shapeText(t.SchemaShape))
		} else {
			detail = "input schema bytes changed but shape is equivalent (docs/annotations only)"
		}
		out = append(out, Drift{t.Name, "schema_changed", detail})
	}
	if o.OutputSchemaHash != "" && o.OutputSchemaHash != t.OutputSchemaHash {
		detail := "output schema bytes changed but shape is equivalent (docs/annotations only)"
		if o.OutputSchemaShape != t.OutputSchemaShape {
			detail = fmt.Sprintf("output schema shape changed:\n    was: %s\n    now: %s",
				shapeText(o.OutputSchemaShape), shapeText(t.OutputSchemaShape))
		}
		out = append(out, Drift{t.Name, "output_schema_changed", detail})
	}
	if o.TaskSupport != t.TaskSupport {
		out = append(out, Drift{t.Name, "task_support_changed",
			fmt.Sprintf("execution.taskSupport %q → %q", taskText(o.TaskSupport), taskText(t.TaskSupport))})
	}
	if o.Annotations != "" && o.Annotations != t.Annotations {
		out = append(out, Drift{t.Name, "annotations_changed", "tool annotations changed: " + hintChanges(o.Annotations, t.Annotations)})
	}
	if o.Required != t.Required {
		out = append(out, Drift{t.Name, "required_changed",
			fmt.Sprintf("required fields %q → %q", o.Required, t.Required)})
	}
	return out
}

// Breaking reports whether a drift breaks callers (as opposed to a cosmetic
// change): removals, schema shape changes, new required fields, and a change
// in whether the tool must be called as an MCP task, any annotation flip
// (clients decide retries and approval prompts from the hints), and an output
// schema whose shape changed, appeared or disappeared (clients validate
// structuredContent against it).
func (d Drift) Breaking() bool {
	switch d.Kind {
	case "removed", "required_changed", "task_support_changed", "annotations_changed",
		"skill_removed", "skill_frontmatter_changed", "skill_files_changed":
		return true
	case "schema_changed", "output_schema_changed":
		return strings.Contains(d.Detail, "shape changed")
	case "description_changed":
		return true // descriptions steer the model; treat rewrites as breaking
	}
	return false
}

// WriteLock saves a lock as indented JSON, creating its directory if needed.
func WriteLock(path string, l Lock) error {
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// ReadLock loads a lock from disk.
func ReadLock(path string) (Lock, error) {
	var l Lock
	b, err := os.ReadFile(path)
	if err != nil {
		return l, err
	}
	if err := json.Unmarshal(b, &l); err != nil {
		return l, fmt.Errorf("parse %s: %w", path, err)
	}
	if l.Version != lockVersion {
		return l, fmt.Errorf("lockfile version %d, this build understands %d", l.Version, lockVersion)
	}
	return l, nil
}

// SafeText renders a string the audited server chose — a tool name, a schema
// shape, the text of an error it returned — for a human-facing line of the
// report. mcpvet's whole subject is a server that rewrites its own surface: a
// server that puts a carriage return or an ANSI erase sequence in a tool name
// can otherwise scroll the drift that reports it off the screen, and a bare
// newline lets it forge mcpvet's own "OK" line underneath a finding. Text that
// is entirely printable is returned unchanged, so an honest server's report
// reads exactly as before; anything else is rendered as a quoted Go string
// literal, which escapes every control character and every invisible rune
// (bidi overrides included) while still showing the operator what was sent.
//
// Every human-facing line mcpvet writes must go through this, and they are:
// the text report (printReport), the `lock` success line, and die, which
// prints the error a failed connect or tools/list returned — server text as
// much as a tool name is. Values composed into a Drift or Finding Detail are
// escaped where the Detail is built, so the Detail itself prints as-is.
//
// The -json output is deliberately not routed through this: encoding/json
// already escapes these bytes, and a machine consumer needs the real value.
func SafeText(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return s
	}
	return strconv.Quote(s)
}

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

// shapeText renders a fingerprint for the drift report. A schema that asserts
// nothing fingerprints to "", which would print as a blank line.
func shapeText(shape string) string {
	if shape == "" {
		return "(no type: accepts any input)"
	}
	return SafeText(shape)
}

// taskText names an empty task support by the spec default it stands for.
// It is printed with %q, which escapes whatever the server sent.
func taskText(ts string) string {
	if ts == "" {
		return "forbidden"
	}
	return ts
}

// hintChanges lists the hints that differ between two Hints.String values,
// e.g. "idempotentHint false → true". Both sides are composed by mcpvet, but a
// hand-edited lockfile is not, so the old side is escaped.
func hintChanges(old, new string) string {
	was := map[string]string{}
	for _, kv := range strings.Fields(old) {
		k, v, _ := strings.Cut(kv, "=")
		was[k] = v
	}
	var out []string
	for _, kv := range strings.Fields(new) {
		k, v, _ := strings.Cut(kv, "=")
		if was[k] != v {
			out = append(out, fmt.Sprintf("%s %s → %s", k, SafeText(was[k]), v))
		}
	}
	return strings.Join(out, ", ")
}
