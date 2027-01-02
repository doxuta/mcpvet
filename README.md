# mcpvet 🔍

**`go vet` for MCP servers.** A static Go binary for CI that snapshots an MCP
server's tool surface into a lockfile, fails the build when it silently
changes, and fuzzes every tool with inputs generated from that tool's own
JSON Schema. Since v0.10.0 the lockfile also pins the skills a server ships
over MCP (frontmatter and file manifest), the instructions Claude Code 2.1.332+
loads as `server:skill`.

Your agent trusts whatever tool descriptions and schemas a server hands it, at
every startup. Nothing pins them. A server that quietly rewrites a tool
description tomorrow — the MCP "rug pull" — reprograms your agent, and no test
you own will notice.

```
$ mcpvet lock -- npx -y some-mcp-server@1.0.0
mcpvet: locked 3 tools from some-mcp-server v1.0.0 → mcp.lock.json

# next release, after you bump the pin:
$ mcpvet check -- npx -y some-mcp-server@1.1.0
mcpvet: some-mcp-server v1.1.0 — 3 tools

DRIFT vs lockfile:
 ! greet    description_changed  description rewritten (23 → 105 chars) — review for injected instructions
exit 1
```

And the contract side — inputs generated from each tool's schema, then checked
against what the server actually does with them:

```
$ mcpvet fuzz -timeout 3s -- ./my-mcp-server
mcpvet: testserver v1.0.0 — 3 tools, 30 generated cases

FINDINGS:
 ! lookup_city              accepted_invalid   server accepted input its own schema forbids
     case: missing:city
 ! lookup_city              accepted_invalid   server accepted input its own schema forbids
     case: wrongtype:city
 ! lookup_city              accepted_invalid   server accepted input its own schema forbids
     case: oversize:city
 ! slow                     hang               no response within 3s — an agent would stall here
     case: valid
exit 1
```

## Install

```bash
go install github.com/doxuta/mcpvet/cmd/mcpvet@latest
```

### As a Claude Code plugin

The plugin carries one skill that tells the agent when to run mcpvet (adding,
enabling or upgrading an MCP server) and how to read the result. It still needs
the CLI above; the skill installs it with `go install` if it is missing.

```
/plugin install mcpvet --marketplace doxuta/mcpvet
```

Or from a shell, or for other agents through [skills](https://github.com/vercel-labs/skills):

```bash
claude plugin marketplace add doxuta/mcpvet && claude plugin install mcpvet@mcpvet
npx skills add doxuta/mcpvet
```

## Use in CI

```yaml
- run: mcpvet check -- npx -y @your/mcp-server@1.2.3   # gate on drift
- run: mcpvet fuzz -skip delete_everything -- ./your-server   # flags go before --
```

Pin the version after `npx -y`. Without one, npx runs the copy it cached
first, not the latest: on 2026-12-21 `npx -y @modelcontextprotocol/server-everything`
started 1.0.0 on a machine where npm `latest` was 2.5.0, and in an empty npm
cache `server-sequential-thinking` stayed on 1.0.0 after one install although
2.2.2 was out. A lockfile written on a laptop and checked on a fresh CI runner
then compare two different versions. Every `npx` command in this README and the
skill is pinned, and `cmd/mcpvet/docs_test.go` fails on one that is not.

`check` exits non-zero on **breaking** drift (tool removed, schema shape
changed, new required field, description rewritten, a tool that now must be
called as an MCP task, a flipped behaviour hint such as `idempotentHint`, an
output schema whose shape changed, appeared or disappeared), on a tool whose input schema is not `type: "object"`
(`schema_not_object`: the agent sees no parameters), on an input schema whose
root carries `anyOf`, `oneOf` or `allOf` (`root_combinator`: the Anthropic
Messages API refuses it, see 2026-11-19) or describes an object without saying
`type: "object"` (`root_not_object`), on a `$ref` in an
input or output schema that points at nothing (`unresolved_ref`), and on a tool
name outside `^[a-zA-Z0-9_-]{1,128}$` (`name_refused`: the Anthropic Messages
API refuses it, see 2026-11-24). Cosmetic changes are
reported but don't fail. `fuzz` additionally exits non-zero on findings.

## What it generates

From each tool's own input schema, per field:

| Category | Cases | Expected |
| --- | --- | --- |
| valid | mid-range values, format-aware (`date`, `email`, `uri`), first enum member, the `const` value | accepted |
| boundary | `minimum`/`maximum`, one past each, empty string vs `minLength` | edges accepted, past-edge rejected |
| integral | each plain `integer` field's valid value written as `3.0` | accepted |
| hostile | missing required, type confusion, oversized strings, out-of-enum | **rejected** |
| payloads | SQL/path-traversal/JNDI/template/NUL/emoji/"ignore previous instructions" | treated as data, never a crash |

A server that *accepts* what its own schema forbids is a finding: the agent's
model reads that schema and will eventually send exactly what it promises is
invalid.

## Proof

Measured against the four reference servers in
[modelcontextprotocol/servers](https://github.com/modelcontextprotocol/servers),
run through `npx` exactly as in the examples above. The drift and
`schema_not_object` rows are from 2026-10-19, when `1.0.0` was npm's `latest`
for all four. The `fuzz` rows were re-run 2026-11-26 with v0.9.1 against npm's
`latest` then (filesystem 2.4.0, everything 2.3.1, sequential-thinking 2.2.0,
all published 2026-11-18); the `server-everything` rows again 2026-11-30 with
v0.9.2, 2026-12-04 with v0.10.1 and 2026-12-05 with v0.11.0. All `fuzz` rows were
re-run 2026-12-11 with v0.12.0, the version that adds the `integral` cases.

| What | Server | Result |
| --- | --- | --- |
| drift, older release → `1.0.0` | `server-filesystem` 2025.8.21 | 29 drift lines, 28 breaking: 13 tools gained their whole schema, 2 descriptions rewritten (114 → 234, 332 → 424 chars) |
| | `server-memory` 2025.11.25 | 2: `create_entities` description 51 → 296 chars; `search_nodes.query` gained `maxLength: 2048` |
| | `server-everything` 2026.1.26 | 9: every tool dropped `additionalProperties: false`, so each schema now accepts more |
| `schema_not_object` | `server-filesystem` 2025.8.21 | 13 of 14 tools advertised `{"$schema": "…"}` and nothing else. Before 2026-10-19 mcpvet locked this and `check` printed OK |
| | all four at `1.0.0` | 0 |
| `fuzz` | `server-sequential-thinking` 2.2.0 | 1 tool, 50 cases, 0 findings (46 before v0.12.0) |
| | `server-everything` 2.3.1 | 22 tools, 132 cases, 0 findings with v0.12.0 (131 with v0.11.0); 4 tools not fuzzed because they asked the client for sampling or the tasks extension (`-32021`, see 2026-11-26). The 3 elicitation tools were not fuzzed until v0.11.0 (see 2026-12-05), `get-roots-list` (`input_required`) until v0.10.1 (see 2026-11-30) |
| | `server-everything` 2.4.0 (npm `latest` on 2026-12-04) | 23 tools, 148 cases, 0 findings with v0.12.0 (147 with v0.11.0); the same 4 not fuzzed |
| | `server-filesystem` 2.4.0 (root: an empty temp dir) | 16 tools, 248 cases, 25 `rejected_valid` (243 and 20 with v0.11.0) — see Limitations and 2026-12-11 |

`server-memory` was locked and checked but not fuzzed: its tools write to the
server's own memory file. Each of the two 2026-10-19 bugs has a regression
test (`regress_2026_10_19_test.go`) that fails on the old code.

### Recursive schemas get a second opinion (2026-12-15)

Until v0.12.0 every schema with a `$ref` left after inlining was kept away from
the independent validator, because jsonschema-go v0.4.3 overflowed the stack on
a reference cycle, and that is fatal in Go. So one recursive field (pydantic
emits one for any self-referencing model) turned the second opinion off for the
whole tool, and every keyword the generator does not model (`not`,
`dependentRequired`, `if`/`then`, `maxProperties`, `propertyNames`, …) became
a false finding against a correct server. jsonschema-go v0.4.4
([google/jsonschema-go#94](https://github.com/google/jsonschema-go/pull/94))
returns a `reference cycle` error instead, so v0.13.0 grades a schema whose
leftover refs are local pointers that close a cycle. A fan of branching refs is
still kept out (see Limitations).

The 34 `oracleSchemas` shapes, each given an optional recursive field
(`tree`, a pydantic `Node` with `next: Node | None`), 369 cases, graded by
Python's `jsonschema` 4.25.0:

| | asserted | wrong |
| --- | --- | --- |
| v0.12.0 | 167 | 18 (12 accepts the schema refuses, 6 rejects it allows) |
| v0.13.0 | 164 | 0 |

No change on real servers: the same report from both versions on
`server-everything` 2.4.0 (23 tools, 148 cases, 0 findings) and
`server-sequential-thinking` 2.2.0 (50 cases, 0 findings), and the same 11
finding lines, in another order, on `uvx mcp-server-time` (it resolved to
`mcp-time` 2026.12.5, 65 cases). `regress_2026_12_15_test.go` fails on v0.12.0;
a mutation pass (budget cut not reported, a cycle error read as a rejection,
any surviving ref refused as before, the budget gate ignored) turns the new
tests red, 4 of 4 (the last one hangs `TestHostileRefsNeverReachTheValidator`
on the fan until the test timeout).

### Tools that share a name (2026-12-24)

MCP says tool names SHOULD be unique within a server, so a server may still
list two tools under one name. Up to v0.16.0 `check` keyed the lockfile on the
name alone and compared each live twin with whichever stored twin came last:
on an unchanged server it failed with a `description_changed` that never
happened, and a twin that disappeared was reported as a rewrite instead of as
`removed`. The lockfile itself also changed when the server only reordered its
list. Now identical twins are matched first and only the leftovers are
compared, added or removed; the lock orders twins by their surface.

| two tools named `search`, one `fetch` | v0.16.0 | v0.16.1 |
|---|---|---|
| unchanged | 1 `description_changed`, `check` exits 1 | no drift |
| twins listed in the other order | 1 `description_changed`, lockfile bytes differ | no drift, same bytes |
| one twin removed | 1 `description_changed` | 1 `removed` |
| a third twin added | 2 `description_changed` | 1 `added` |
| one twin rewritten | 1 `description_changed` | the same |

`regress_2026_12_24_test.go` fails on v0.16.0 in 4 of 5 cases plus the
lockfile-order check. A mutation pass (no matching of identical twins first,
no tie-break in the lock's sort, no `removed` for a leftover twin) turns it
red, 3 of 3. mcpvet does not report the shared name itself as a finding: no
current client has been shown to fail on it.

### URL elicitation is not a rejection (2026-12-22)

MCP 2025-11-25 lets a tool answer `-32042` (`URLElicitationRequiredError`): the
user must finish something in a browser, a sign-in say, before the call can
run. Up to v0.15.0 `fuzz` filed that answer as `rejected_valid` and exited 1.
Nobody is there to open the URL, so like a declined elicitation (2026-12-05) it
says nothing about the input: the case passes, the tool's other cases still
run, and a tool whose every schema-valid case got `-32042` is listed under
`not fuzzed` as `tool (url_elicitation)`, so the run does not call it checked.
`-32042` data a client cannot act on (no elicitation, no URL, no
`elicitationId`, a mode other than `url`) stays a `rejected_valid`, with the
reason.

| `fuzz -skip trigger-long-running-operation` | v0.15.0 | v0.16.0 |
|---|---|---|
| `server-everything@1.0.0` (16 tools, 92 cases) | 1 `rejected_valid` on `trigger-url-elicitation`, exit 1 | 0 findings, `trigger-url-elicitation (url_elicitation)` under `not fuzzed`, exit 0 |
| `server-everything@2.5.0` (23 tools, 145 cases) | 0 findings, 4 not fuzzed | the same |

2.5.0 is unchanged because on MCP 2026-07-28 its elicitation tools ask through
an `input_required` result, which mcpvet already declines. The test server's
`authorize` (well-formed `-32042`) and `authorize_bad` (no data) cover both
protocols in `regress_2026_12_22_test.go`, which fails on v0.15.0. A mutation
pass (a well-formed `-32042` treated as a pass, the `not fuzzed` line removed,
malformed data accepted, the malformed reason dropped) turns it red, 4 of 4.

### A failed skill listing no longer erases the pins (2026-12-20)

When a server declares skills but its `skills/list` fails, `lock` used to write
a lockfile with no skills in it, warn on stderr and exit 0. Run over an existing
lockfile, that dropped the skill pins, and the next `check` saw every skill as
new, which is not breaking. The test server pins two skills, fails one listing
during a re-lock, then serves a rewritten checklist and `allowed-tools: Bash`:

| step | v0.14.0 | v0.15.0 |
|---|---|---|
| `lock` while `skills/list` fails | exit 0, skill pins 2 → 0 | exit 1, lockfile untouched |
| `check` against the rewritten skill | `skill_added`, exit 0 | `skill_files_changed`, exit 1 |

This can turn a green job red: a server whose `skills/list` always fails can no
longer be locked. `check` already failed on such a server. Other findings leave
the lock complete, so `lock` still only warns about them.

`cmd/mcpvet/lock_skills_test.go` fails on v0.14.0. A mutation pass (the refusal
removed, moved after the write, applied to any finding, applied only to a first
lock, applied only to a re-lock) turns it red, 5 of 5.

### A misspelled `-skip` stops the run (2026-12-19)

`-skip` names the tools `fuzz` must never call. Up to v0.13.1 a name that
matched no tool was ignored without a word, so `fuzz` called the tool the
typo was meant to spare. The test server has three tools, `greet`,
`lookup_city` and `slow`, and logs every `tools/call` it receives:

| `fuzz -skip` | v0.13.1 | v0.14.0 |
|---|---|---|
| `lookup_city,slow` | `slow` not called | same |
| `"lookup_city, slow"` (a space) | `slow` called 4 times | not called |
| `lookup_city,slwo` (a typo) | `slow` called 4 times | `the server lists no tool named "slwo"`, exit 1, no tool called |

This can turn a green CI job red: a `-skip` name left over from a tool the
server has since removed or renamed is now an error. `lock` and `check` call no
tool and still accept any `-skip`. The match is by exact name only: a tool
added later is fuzzed unless you add it to the list.

The same release stops `fuzz` from vouching for a lockfile that is not there.
With no file at the `-lock` path it used to print `OK — tool surface matches
the lockfile and every generated case behaved`; now it prints `OK — every
generated case behaved` and warns on stderr that drift was not checked. The exit
code is unchanged, since `fuzz` without a lockfile is allowed.

`cmd/mcpvet/skip_test.go` fails on v0.13.1. A mutation pass (the check removed,
the check moved after the fuzzing, the check applied to `lock`, the space not
trimmed, the old OK line back, the warning dropped) turns it red, 6 of 6.

### The exit code is tested (2026-12-17)

`check`'s exit code is what fails a CI build, and until v0.13.1 no test read
it. Deleting either half of the gate, the drift loop in `Report.Failed` or the
`os.Exit(1)` in `main`, left the whole suite green on v0.13.0: the package
tests call `Vet` and `Diff` directly, and the binary tests only exit through an
error. `TestCheckExitCodeFollowsDrift` now runs the built binary against the
test server, locked first:

| server change | v0.13.0 | v0.13.1 |
|---|---|---|
| none | `OK — tool surface matches the lockfile`, exit 0 | same |
| a tool added (non-breaking) | listed under `DRIFT vs lockfile`, then `OK — tool surface matches the lockfile`, exit 0 | listed, then `OK — no breaking drift (1 non-breaking change above)`, exit 0 |
| `greet`'s description rewritten | `! greet description_changed`, exit 1 | same, and now pinned in text and `-json` |

A mutation pass, each mutant run against the new test: the drift loop removed
from `Failed`, `os.Exit(1)` removed, every drift treated as breaking, and the
old OK line restored all fail it (4 of 4). The first two passed the v0.13.0
suite.

### Annotations (2026-10-22)

Claude Code 2.1.307 retries an HTTP tool call that was cut off mid-call, but
only for tools annotated read-only or idempotent, so those hints now change
what the client does. Until today the lockfile did not record them: a server
that flipped `idempotentHint` passed `check` with OK. It is now an
`annotations_changed` drift, and `regress_2026_10_22_test.go` fails on the old
code (mutation-checked: dropping the compare, the spec defaults, or the
old-lock guard each turns a test red).

Against `server-filesystem`, a 2025.8.21 lock checked against npm `latest`
(server 2.0.0, 2026-10-19) prints 14 `annotations_changed` lines, one per tool:
10 tools now claim `readOnlyHint: true`, `write_file` and `create_directory`
claim `idempotentHint: true`, and all 14 claim `openWorldHint: false`. What it
does not show: that pair already failed on schema drift, so the exit code is
the same as before; the new lines say which trust claims changed. 1.0.0 and
2.0.0 have identical surfaces, annotations included.

### Output schemas are locked (2027-01-02)

A client that has a tool's `outputSchema` validates the tool's
`structuredContent` against it. mcpvet read `outputSchema` only for dangling
refs (2026-10-27); the lockfile did not record it, so a server that changed a
result field's type, or dropped the output schema, passed `check` with OK. The
lock now stores its hash and shape (`none` for a tool without one). A shape
change, an added or a removed output schema is an `output_schema_changed`
breaking drift; a docs-only change is reported and does not fail.

| | v0.16.1 | v0.17.0 |
|---|---|---|
| output field `temp` number → string | no drift, OK | `output_schema_changed`, exit 1 |
| output schema added, or removed | no drift | `output_schema_changed`, exit 1 |
| output schema docs-only edit | no drift | reported, not breaking |
| `server-everything` 2.0.0 lock checked against 2.4.0 | 64 lines | 65: `get-structured-content` output schema bytes changed, shape equivalent |
| lock older than annotations, twins, one dropped | `description_changed` that never happened + `removed` | `removed` |

On the real server the change is docs-only, so the exit code is the same (that
pair already fails on other drift). Of the 23 tools in `server-everything`
2.4.0, 2 declare an output schema (`get-structured-content`,
`get-header-params`). The last row is a second bug found on the way: twins
were matched by the whole locked surface, so a lock written before a field
existed matched none of them and they were paired in lockfile order. Fields a
stored lock predates are now left out of that match.

`regress_2027_01_02_test.go` fails on v0.16.1 in 7 tests (the four drift
cases, the old-lock case, the twins case and an end-to-end `lock`/`check`
against the test server). A mutation pass (shape change not breaking, the
old-lock exception removed from twin matching for annotations and for output
schemas, the old-lock guard dropped, `none` not recorded, a missing output
schema decoded as `{}`, shapes not compared) turns it red, 7 of 7. Locks
written by v0.16.1 or older keep working; re-lock to start recording output
schemas.

### Timeouts and shutdown (2026-10-26)

Until v0.4.0, `-timeout` bounded each fuzz call but not the start of the
server or `tools/list`. A command that never answers `initialize` hung the
run. Measured on macOS, same command, old binary against new:

| Command | v0.3.0 | v0.4.0 |
| --- | --- | --- |
| `-- python3`, the script name forgotten (python reads stdin and never answers) | `-timeout 3s`: still waiting at 30 s, killed by hand | `-start-timeout 4s`: exit 1 after 4 s, `no initialize response within 4s — is "python3" an MCP stdio server?` |
| SIGTERM to `mcpvet check -- sleep 300` | mcpvet exits, `sleep` left running under init | mcpvet exits 1, `sleep` stopped within the SDK's 5 s grace |
| `mcpvet fuzz -timeout 3s -- npx -y @modelcontextprotocol/server-sequential-thinking@1.0.0`, empty npm cache | 46 cases, OK | 46 cases, OK in 7 s |

The last row is why the start has its own `-start-timeout` (default 60 s):
the first version of this fix used `-timeout` for the start too, and npx's
9 s download on an empty cache failed the README's own `fuzz -timeout 3s`
example. `regress_2026_10_26_test.go` and `cmd/mcpvet/signal_test.go` fail
on v0.3.0; a mutation pass (handshake unbounded, listing unbounded, no
signal handling, wrong timeout on the start) turns each red. Not covered by
a test: a cancelled `fuzz` stopping before the next case.

### Dangling `$ref` (2026-10-27)

In June our own setup could not use Google's Stitch MCP server: one tool's
`outputSchema` referenced `#/$defs/ScreenInstance` without defining it, and
the Claude Code of that time rejected the whole `tools/list` (we ran it
behind a proxy that patched the schema). mcpvet never read `outputSchema`,
so it would have printed OK. Reproduced today with a test-server tool built
the same way, against Claude Code 2.1.305 (`claude -p`, stream-json `init`
event and one real call):

| `$ref #/$defs/ScreenInstance` undefined, in | Claude Code 2.1.305 | mcpvet v0.4.0 | mcpvet v0.5.0 |
| --- | --- | --- | --- |
| `outputSchema` | tool listed; every call fails in the client: `Tool 'upload' has an invalid outputSchema: can't resolve reference #/$defs/ScreenInstance from id #`, although the server answered | `check` OK | `unresolved_ref`, exit 1 |
| a property of `inputSchema` | tool listed, the call goes through | `check` OK | `unresolved_ref`, exit 1 |

So the failure is narrower than in June (one tool, not the server), and it
is silent until the agent calls the tool. No false positives on 7 public
servers, 53 tools, 2 `$ref`s that do resolve (`mcp-server-time`): the four
reference servers at `1.0.0` and `mcp-server-time`, `mcp-server-git`,
`mcp-server-fetch` through `uvx`, all 0 findings. `regress_2026_10_27_test.go`
fails on v0.4.0; a mutation pass (output schema not checked, `const`/`default`
read as schema, nested `$id` not skipped, anchors and remote refs checked,
property names read as keywords) turns each red.

### False findings on composed schemas (2026-11-07)

Python MCP servers write `limit: Optional[int] = None`, and pydantic turns that
into `{"anyOf":[{"type":"integer"},{"type":"null"}]}`: no `type` at the top. The
generator read "no type" as "any value", sent `"mcpvet"`, and reported the
server's correct refusal. A one-tool server on the official Python SDK (`mcp`
2.x), v0.5.0 against this version:

| | v0.5.0 | v0.6.0 |
| --- | --- | --- |
| `search(query: str, limit: Optional[int] = None)` | `rejected_valid`, exit 1 | 0 findings, exit 0; `valid` now sends `limit: 1` |

Checking the expectations themselves, not the servers: 34 schema shapes
(`oracleSchemas` in `oracle_test.go`), 323 generated cases, every accept and reject
graded by Python's `jsonschema` (`Draft202012Validator`), which mcpvet does not use:

| | asserted | wrong |
| --- | --- | --- |
| v0.5.0 | 121 | 25 |
| v0.6.0 | 117 | 0 |

The wrong ones were `anyOf`/`oneOf`/`allOf` on a property or in `items`,
mutually exclusive fields filled in together, a `missing:x` case another branch
accepts, and keywords the generator does not model (`not`, `if`/`then`,
`dependentRequired`, `minProperties`, `prefixItems`, `contains`). Those 34 shapes
were written by hand to break it, so 25 of 121 is not a rate on real servers.

No change on `server-everything` (14 tools, 64 cases, 0 findings), or on
`server-filesystem` and `mcp-server-time`: the same cases fail on both versions,
because those are semantic refusals (see Limitations). A mutation pass (composition
walk off, `allOf` off, grading off, required-only carrier off, `$ref` guard off,
grading upgrades instead of downgrades) turns the new tests red, 6 of 6.

### Type confusion on `Optional[X]`, and recursive models (2026-11-08)

v0.6.0 stopped sending a string as the *valid* value for `Optional[int]`, but
still sent nothing as the *wrong* one: a property that is only
`anyOf`/`oneOf`/`allOf` has no `type`, and `wrongType` read that as "any
value". It now uses the union of the branches' declared types. Two servers on
the official Python SDK (`mcp` 2.3.0), one tool each, `search(q: str, limit:
int | None = None)`; the second publishes that schema but its handler takes
`Any`:

| | v0.6.0 | v0.7.0 |
| --- | --- | --- |
| handler typed `int \| None` | 11 cases, OK, exit 0 | 12 cases, OK, exit 0 (the new `wrongtype:limit` is refused) |
| handler typed `Any` | 11 cases, OK, exit 0 | `accepted_invalid` on `wrongtype:limit`, exit 1 |

Reading only declared types also closed a false finding that was already
there. `typ()` infers `object` from a bare `properties`, but without `type` that
schema accepts a string. The independent validator used to hide this, except
that any recursive `$defs` entry turns it off for the whole tool, and then a
correct server got `accepted_invalid`. The same switch-off let a recursive
`$ref` that inlining leaves in place pass as "any value", so `valid` sent
`{"next":"mcpvet"}` for a field that must be an object. That ref is now
unproven, and `Optional[Self]` still gets a valid value (`null` where the cycle
closes).

Graded by Python's `jsonschema` as on 2026-11-07: the 34 `oracleSchemas`
shapes plus 9 written today (composed, nested, enum and recursive), 347 cases:

| | asserted | wrong |
| --- | --- | --- |
| v0.6.0 | 130 | 3 (one false `wrongtype` reject, two false `valid` accepts, all on recursive schemas) |
| v0.7.0 | 140 | 0 |

On the 34 old shapes alone, 117 asserted went to 122, all 5 new ones
`wrongtype` rejects, 0 wrong on both versions. No change on real servers: the
same cases and the same findings, line for line, from both versions on
`server-everything` 2.2.1 (22 tools, 166 cases), `server-filesystem` 1.0.0 (temp
root, 179 cases) and `mcp-server-time` 2026.11.4 (61 cases). A mutation pass
(an untyped branch counted as typed, the composition walk off, the `allOf` loop
off, the inferred type back, a surviving `$ref` proven valid, branch enum
members dropped) turns `regress_2026_11_08_test.go` red, 6 of 6.

### One crash, reported once (2026-11-14)

Until v0.7.0 a fuzz case that killed the server was followed by every later
case of every tool failing on the dead session, and each was reported as a
`crash`. The test server with one tool that exits when `n` is not a number
(`MCPVET_CRASH_TOOL=1`, `fuzz -timeout 2s -skip slow`):

| | v0.7.0 | v0.7.1 |
| --- | --- | --- |
| `crash` findings | 27: 2 on `boom`, 13 on `greet`, 12 on `lookup_city` | 1, on `boom` (`1 later case(s) of this tool not run`) |
| `lookup_city` accepts input its schema forbids | not seen | 3 `accepted_invalid` |
| exit | 1 | 1 |

`greet` and `lookup_city` never crash; they were called after the server was
gone. fuzz now records the crash once, skips the rest of that tool's cases,
and starts the server again before the next tool. If it does not start again,
the crash is still reported and the tools never called are listed (`not
fuzzed (the server did not start again after the crash: ...)`, JSON
`not_run`, `restart_error`) instead of the run ending in a connect error.
`regress_2026_11_14_test.go` fails on v0.7.0; a mutation pass (no restart,
no skip of the crashing tool's cases, a failed restart returned as an error,
the not-run line dropped or printed unescaped) turns a test red, 5 of 5. Not
measured: a real server that crashes; the servers in the tables above never
did, so their output is unchanged.

### Servers on MCP 2026-07-28 (2026-11-26)

MCP 2026-07-28 has no `ping`. `server-everything` 2.3.1 (npm `latest`,
2026-11-18) speaks it and answers `ping` with `-32601 Method not found`. After
a tool call failed, mcpvet asked `ping` whether the server was still alive.
So every JSON-RPC error from such a server read as a dead session. Each
"crash" also skipped the rest of that tool's cases. Seven of the eight tools
were answering `-32021`, which the 2026-07-28 schema defines as
`MissingRequiredClientCapabilityError`: the tool needs elicitation, sampling or
the tasks extension, and mcpvet's client declares none of them. That is the
server doing what the spec says.

| | v0.9.0 | v0.9.1 |
| --- | --- | --- |
| `fuzz` on `server-everything` 2.3.1 | 8 `crash`, exit 1 | 1 `rejected_valid` (`get-roots-list`, see Limitations), 7 listed as `not fuzzed (… MCP error -32021)` with their capabilities |

An error reply to `ping` now counts as a live server. Only a closed
connection, or a `ping` that gets no answer, counts as a crash. `regress_2026_11_26_test.go` fails on v0.9.0: a tool that rejects bad
input with `-32602` on a server without `ping` (a false crash), and a tool that
answers `-32021` (a false `rejected_valid`, or a crash with no `ping`). Its
controls pass on both: the same tool on a server with `ping`, and a server
without `ping` that exits mid-call, which is still one `crash`. A mutation pass
(the `ping` reply read as death again, the `-32021` check off, the wrong code,
no stop after the first `-32021`) turns it red, 4 of 4.

### Skills over MCP (2026-12-03)

The [Skills extension](https://github.com/modelcontextprotocol/ext-skills)
(`io.modelcontextprotocol/skills`, beta) lets a server ship skills: `skills/list`
returns each skill's full frontmatter and a manifest of every file's URI,
SHA-256 digest and size. Claude Code loads them since 2.1.332. The spec says a
host's persisted approval "MUST bind to the complete set of file URIs and
digests", and before v0.10.0 mcpvet's lock held tools only: a server could
rewrite a skill's instructions, or add `allowed-tools: Bash` to it, and
`mcpvet check` stayed green.

When the server declares the extension, mcpvet now follows `skills/list` to the
last page and locks each skill by URI (names are not unique): a hash of the
whole frontmatter, a hash of the sorted manifest, and the file count, or
`dynamic` when the server declares generated content. A removed skill, a
changed frontmatter and a changed manifest are breaking drift; a new skill is
not. A server that declares no skills writes the same lockfile as before.

Against [mcpskills](https://github.com/panyam/mcpkit/tree/main/cmd/mcpskills)
v0.8.25 (`mcpskills serve`, an independent Go implementation that passes the
conformance suite's server scenarios), serving one two-file skill. It speaks
HTTP only, so mcpvet reached it through a 40-line stdio-to-HTTP relay that
passes JSON-RPC messages through unchanged. Then the checklist gained a line
and the frontmatter gained `allowed-tools: Bash`, and the server restarted:

```
$ mcpvet lock -lock sk.lock.json -- ./relay http://127.0.0.1:18931/mcp
mcpvet: locked 0 tools and 1 skill(s) from mcpskills 0.1.0 → sk.lock.json
$ mcpvet check -lock sk.lock.json -- ./relay http://127.0.0.1:18931/mcp
mcpvet: mcpskills 0.1.0 — 0 tools and 1 skill(s)

DRIFT vs lockfile:
 ! skill://code-review/SKILL.md skill_frontmatter_changed frontmatter rewritten — review description and allowed-tools before the agent loads it
 ! skill://code-review/SKILL.md skill_files_changed  skill files changed (2 file(s) → 2 file(s)) — the instructions the model loads are not the ones you approved
exit 1
```

`regress_2026_12_03_test.go` fails on v0.9.2: the test server serves two skills
on two pages of `skills/list` (one with a manifest, one `dynamic`), and a drift
mode rewrites the checklist and adds `allowed-tools`. A mutation pass turns it
red 5 of 5: the second page not followed, the skill drifts not breaking, only
`description` hashed instead of the whole frontmatter, the capability gate off,
and skills keyed by name instead of URI.

### Multi round-trip answers (2026-11-30)

On MCP 2026-07-28 a tool can answer `tools/call` with `resultType:
"input_required"` and a map of requests (`roots/list`, sampling, elicitation)
the client must answer before it retries (schema `InputRequiredResult`,
"Multi Round-Trip"). `server-everything`'s `get-roots-list` does this on every
call. The go-sdk v1.7.0 client mcpvet uses cannot complete it (`unexpected end
of JSON input` on `server-everything`), so v0.9.1 reported its schema-valid
case as a false `rejected_valid`. mcpvet now reads the result on the wire, and
a call that ends in an error after an `input_required` answer is listed under
`not fuzzed` with the methods asked for, like `-32021`.

Since v0.10.1 (2026-12-04) mcpvet is on go-sdk v1.9.0 (v1.9.1 since v0.12.0), whose client completes
the round trip. `get-roots-list` is now fuzzed like any other tool, on both
releases of `server-everything`:

| `fuzz`, `server-everything` | v0.10.0 (go-sdk v1.7.0) | v0.10.1 (go-sdk v1.9.0) |
| --- | --- | --- |
| 2.3.1 (22 tools, 102 cases) | 0 findings, 8 not fuzzed incl. `get-roots-list (input_required: roots/list)` | 0 findings, 7 not fuzzed (the `-32021` tools) |
| 2.4.0 (23 tools, 118 cases) | same | same |

The other 7 still were not fuzzed: they need elicitation or sampling, which
mcpvet's client did not declare. Since v0.11.0 the 3 that need only
elicitation are (see 2026-12-05). A lockfile written by v0.10.0 checks clean on
v0.10.1: the test server in 8 modes (plain, skills, `input_required` always
and once, elicitation, task-required, `const`, many tools) was locked with
v0.10.0 and checked with v0.10.1, exit 0 each. In 12 modes both versions write
byte-identical lockfiles, and 11 of the 12 `fuzz -json` reports are identical.
The twelfth differs only in the wording of a crash: `server broke the session: connection closed: calling
"tools/call": EOF` where v1.7.0 said `calling "tools/call": EOF`.

| `fuzz`, `server-everything` | v0.9.1 | v0.9.2 |
| --- | --- | --- |
| 2.3.1 (22 tools, 102 cases) | 1 `rejected_valid` (`get-roots-list`) | 0 findings; `get-roots-list (input_required: roots/list)` under `not fuzzed` |
| 2.4.0 (23 tools, 118 cases) | 1 `rejected_valid` (`get-roots-list`) | 0 findings; same |

`regress_2026_11_30_test.go` fails on v0.9.1: the test server's `roots` tool
answers every call with an `InputRequiredResult` asking for `roots/list`, with
and without `ping`. Against that server the v1.7.0 client answers and retries
until it gives up (`multi-round-trip: exceeded maximum retries (10)`), a
different error from the one `server-everything` gives, and both were the same
false `rejected_valid`. A control in the same test checks that the tools after
it are still fuzzed. A mutation pass (the check off, the
`resultType` misspelled, no methods recorded) turns it red, 3 of 3. A fourth
mutant, dropping the reset of the mark before each call, survived that pass.
Since 2026-12-02 `TestCompletedInputRequiredDoesNotLeak` kills it: the test
server's `refresh` tool answers `input_required` once and a normal result on
the retry, which the SDK client completes, and the next tool's `-32602`
rejection must stay an ordinary rejection. With the reset removed, that tool
was listed as `strict (input_required: roots/list)` under `not fuzzed`.

### Integers written as `3.0` (2026-12-11)

JSON Schema 2020-12 Validation §6.1.1 says `"integer"` "matches any number
with a zero fractional part", so `{"n": 3.0}` is valid against
`{"type": "integer"}`. Core §6.3 adds that integer JSON numbers "SHOULD NOT be
encoded with a fractional part": advice to whoever writes the JSON, not
permission for a server to refuse it. A server that publishes `integer` and
then fails `3.0` breaks its own schema.

go-sdk v1.9.0 did exactly that
([modelcontextprotocol/go-sdk#1569](https://github.com/modelcontextprotocol/go-sdk/issues/1569),
filed by someone else, fixed in v1.9.1): `3.0` and `1e2` passed the schema
check, then the decode into a Go `int` failed and the call returned `isError`.
mcpvet only ever sent `3`, so it reported such a server clean. Since v0.12.0
every plain `integer` field (no `enum`, no `const`, where `3` and `3.0` are
compared by equality and validators differ) gets one `integral:<field>` case:
the valid case with that field's value written as `3.0` on the wire, expected
to be accepted.

Dogfooded on the test server first: its `greet` tool decodes `times` into a Go
`int` through the SDK's typed `AddTool`. With the new case and go-sdk v1.9.0,
`fuzz` reported `greet  rejected_valid  case: integral:times`; on v1.9.1 it is
clean, and mcpvet now builds on v1.9.1. `regress_2026_12_11_test.go` keeps a
`count` tool in the test server that refuses `1.0` the way v1.9.0 did, so the
case stays proven after the dependency was fixed; it fails on v0.11.0.

| `fuzz` | v0.11.0 | v0.12.0 |
| --- | --- | --- |
| `server-everything` 2.3.1 | 131 cases, 0 findings | 132 cases, 0 findings |
| `server-everything` 2.4.0 | 147 cases, 0 findings | 148 cases, 0 findings |
| `server-sequential-thinking` 2.2.0 | 46 cases, 0 findings | 50 cases, 0 findings |
| `server-filesystem` 2.4.0, fresh empty root per run | 243 cases, 20 `rejected_valid` | 248 cases, 25 `rejected_valid` |

None of the reference servers refuses `3.0`. The 5 new `server-filesystem`
findings (`integral:head` and `integral:tail` on `read_file` and
`read_text_file`, `integral:depth` on `directory_tree`) are on tools whose
`valid` case already fails in an empty root (`ENOENT`, see Limitations), so
they repeat a known cause, not an integer bug. Measuring this, a first pass
reused one root: `write_file` left a file in it and `read_media_file`'s
`valid` case then passed, 19 findings instead of 20. Each row above used a
fresh `mktemp -d`.

### Tools that ask the user (2026-12-05)

A tool can ask the user before it acts: elicitation, a form or a URL to open.
Through v0.10.1 mcpvet's client declared no elicitation, so such a tool answered
every case with `-32021` and was listed under `not fuzzed`: none of its input
handling was seen. Since v0.11.0 the client declares elicitation, both
`form` and `url`, and **declines every request**. Nobody is there to answer,
and a fuzzer that accepted with invented fields would be testing its own
inventions. Sampling is still not declared: any answer would be made-up model
output, and the SDK marks sampling deprecated.

A tool may fail the call after a decline, with `isError` or a JSON-RPC error.
That is the tool reacting to the user, not refusing valid input, so it is not a
`rejected_valid`. A case that ends in a hang or a dead session is still a
finding, and so is a schema-invalid case the tool accepts.

| `fuzz`, `server-everything` | v0.10.1 | v0.11.0 |
| --- | --- | --- |
| 2.3.1 (22 tools) | 102 cases, 0 findings, 7 not fuzzed | 131 cases, 0 findings, 4 not fuzzed |
| 2.4.0 (23 tools) | 118 cases, 0 findings, 7 not fuzzed | 147 cases, 0 findings, 4 not fuzzed |

Fuzzed now: `trigger-elicitation-request`, `trigger-multi-step-elicitation`,
`trigger-url-elicitation`. On 2.4.0 a build that logs each decline counted 19
of them over those 3 tools' 29 cases. Still listed: `trigger-sampling-request`
(sampling), `simulate-research-query`, `trigger-sampling-request-async` and
`trigger-elicitation-request-async` (the tasks extension, which mcpvet does
not declare).

`regress_2026_12_05_test.go` fails on v0.10.1: the test server's `confirm`
sends `elicitation/create` (on MCP 2025-11-25) and answers a decline with
`isError`; `confirm_strict` asks through an `input_required` result (on
2026-07-28 and on 2025-11-25) and answers a decline with a JSON-RPC error. On
v0.10.1 both are listed under `not fuzzed`. A mutation pass (handler removed,
the `isError` gate off, the JSON-RPC error gate off) turns it red, 3 of 3.

A lockfile written by v0.10.1 checks clean on v0.11.0: the test server in 10
modes (plain, skills, `input_required` always and once, `-32021` elicitation,
task-required, `const`, many tools, the new elicitation tools, 2025-11-25) and
`server-everything` 2.3.1 and 2.4.0 were locked with v0.10.1 and checked with
v0.11.0, exit 0 each, and in those 10 modes both versions write byte-identical
lockfiles. Declaring elicitation changes what a server sees at `initialize`;
a server that lists different tools to such a client would show drift once.

### Tool names the API refuses (2026-11-24)

The Anthropic Messages API's tool definition says the name "Must match the
regex `^[a-zA-Z0-9_-]{1,128}$`" (platform.claude.com, define-tools, read
2026-11-24). MCP's naming guidance also allows the dot and lists
`admin.tools.list` as a valid example, so a server that follows MCP can ship a
name that a client forwarding names as they are turns into a 400 on every
request: `tools.19.custom.name: String should match pattern
'^[a-zA-Z0-9_-]{1,128}$'` with dotted MCP tool names in
[github/copilot-cli#2581](https://github.com/github/copilot-cli/issues/2581),
the same through Bedrock in [coder/coder#26325](https://github.com/coder/coder/issues/26325).
Not reproduced here: this run has no API key. Clients that sanitize names before
sending them are not affected.

mcpvet locked such names without a word. The test server with a tool named
`admin.tools.list` (`MCPVET_TOOL_NAME`), the lockfile written by v0.8.0:

| | v0.8.0 | v0.9.0 |
| --- | --- | --- |
| `lock` | exit 0, no warning | exit 0, `mcpvet: warning: admin.tools.list: name does not match ^[a-zA-Z0-9_-]{1,128}$, …` |
| `check` | `OK — tool surface matches the lockfile`, exit 0 | `name_refused` finding, exit 1 |

No false positives on the four reference servers at npm `latest` (filesystem
2.4.0, memory 2.2.1, everything 2.3.1, sequential-thinking 2.2.0: 48 tools,
`lock` printed no warning). `regress_2026_11_24_test.go` fails on v0.8.0 (a
dot, a space, a slash, a non-ASCII name, 129 characters); its controls
(`getUser`, `DATA_EXPORT_v2`, `x-y_z`, 128 characters) pass on both.

The same docs list more schema limits only for `strict: true` tools
(structured outputs: no recursive schemas, no `oneOf`, …). A client opts into
strict, not the server, so those are not findings.

### Combinators at the schema root (2026-11-19)

The Anthropic Messages API refuses a tool whose `input_schema` has `anyOf`,
`oneOf` or `allOf` at the top level, with or without `"type": "object"` next to
it, and the tool list goes out on every request, so one such tool fails every
turn while the server is connected:
`input_schema does not support oneOf, allOf, or anyOf at the top level` (400).
That is how it is reported in
[samvallad33/vestige#846](https://github.com/samvallad33/vestige/issues/846)
(vestige 6.0.0 works, 6.2.0 added root `allOf` blocks to three tools and broke
every request), [aaif-goose/goose#12773](https://github.com/aaif-goose/goose/issues/12773)
and [anomalyco/opencode#47543](https://github.com/anomalyco/opencode/issues/47543);
Claude Code 2.1.328 fixed such tools going missing on third-party providers.
Not reproduced here: this run has no API key.

mcpvet only reported a root it could not generate cases from, so these
passed. The test server advertising vestige 6.2.2's shape, reduced
(`MCPVET_ROOT_SCHEMA`, `{"type":"object", …, "allOf":[{"if":…,"then":…}]}`):

| | v0.7.1 | v0.8.0 |
| --- | --- | --- |
| `lock` | exit 0, no warning | exit 0, `mcpvet: warning: rooted: input schema root carries allOf: the Anthropic Messages API refuses …` |
| `check` | `OK — tool surface matches the lockfile`, exit 0 | `root_combinator` finding, exit 1 |

A root that describes an object without `"type": "object"` (a bare
`properties`, a `$ref`) is now `root_not_object`: MCP requires the type
(`schema.ts` 2026-07-28, `Tool.inputSchema`). Only the root is read, before any
`$ref` is inlined or `allOf` merged; a combinator under `properties` or `$defs`,
such as pydantic's `Optional[int]`, is not a finding. No false positives on the
four reference servers at npm `latest` (filesystem 2.4.0, memory 2.2.1,
everything 2.3.1, sequential-thinking 2.2.0: 48 tools, `lock` printed no
warning). `regress_2026_11_19_test.go` fails on v0.7.1 (7 roots plus the fuzz
case); its controls (nested `anyOf`, `anyOf` in `$defs`, a plain object, and two
schemas that stay `schema_not_object` alone) pass on both.

### Plugin and skill (2026-10-20)

Installed from GitHub into a fresh, empty `HOME` (`mktemp -d`), Claude Code
2.1.292 and skills 1.7.4:

```
$ claude plugin marketplace add doxuta/mcpvet && claude plugin install mcpvet@mcpvet
✔ Successfully added marketplace: mcpvet (declared in user settings)
✔ Successfully installed plugin: mcpvet@mcpvet (scope: user)

$ npx skills add doxuta/mcpvet -a claude-code -y
◇  Found 1 skill
◇  Installed 1 skill
│  ✓ mcpvet (copied)
│    → ./.claude/skills/mcpvet
```

Following the skill's own commands found two bugs, both with tests that fail
on the old code:

- The skill's first command, `mcpvet lock -lock .mcpvet/filesystem.lock.json`,
  failed with "no such file or directory" in a project without `.mcpvet/`.
  The lockfile's directory is now created.
- This README's CI example put `-skip` after `--`, where it is passed to the
  server. Against the test server it ran 28 cases instead of 25: the tool it
  meant to spare was called. `fuzz` now refuses that line, and
  `cmd/mcpvet/docs_test.go` parses every `mcpvet` command in the README and the
  skill with the real flag set.

The skill's three commands were then run as written against
`server-filesystem@1.0.0`: lock 14 tools, check OK, fuzz 112 cases with the four
writing tools skipped (the same `ENOENT` findings as above). CI runs
`claude plugin validate --strict` on both manifests and the skill.

### Skill evals (2026-10-21)

`evals/` is a `claude plugin eval` suite: four prompts, each run three times
with the plugin and three times without it, graded by regular expressions only
(no judge model). Claude Code 2.1.305, agent model sonnet, 24 runs, $0.62:

| case | with | without | Δ |
|---|---|---|---|
| lock a server before trusting it (exact `lock` and `check` lines) | 1.00 | 0.00 | +1.00 |
| fuzz in CI without calling `delete_all_notes` (`-skip` before `--`, warns about real data) | 0.89 | 0.33 | +0.56 |
| `description_changed` in CI: read before re-locking, same lock path and command | 1.00 | 0.50 | +0.50 |
| unrelated Go question (the skill must not fire) | 1.00 | 1.00 | 0.00 |

Mean Δ +0.51. Without the plugin the model does not know the CLI, so the
command graders fail; the should-not-fire case shows the skill does not
trigger on an unrelated prompt.

The suite was checked by breaking the skill on purpose: with its fuzz example
rewritten to put `-skip` after `--`, the fuzz case fell from 0.89 to 0.67 and
2 of 3 runs were caught passing the flag to the server. What still fails: in 1
of 3 runs with the plugin the fuzz answer gave the right command but no warning
about real data, and in 1 of 3 mutated runs the model fixed the flag order on
its own, so the suite under-reports a broken example. Re-run it with:

```
claude plugin eval . --ablation with-without --no-publish
```

## Limitations

- **Skills are locked, not verified.** mcpvet pins what `skills/list` declares;
  it does not `resources/read` the files to check that the bytes served match
  the declared digests and sizes. `mcpskills inspect` from
  [panyam/mcpkit](https://github.com/panyam/mcpkit) does that check today.
  A `dynamic` skill pins only its frontmatter. Skills are listed only on
  servers that declare the extension, and `resources/directory/read` is not
  used. The extension is beta; the wire types are hand-written until a go-sdk
  release ships its own `extensions/skills`.
- **Skills that appear after locking pass `check`.** A new skill, like a new
  tool, is listed as drift but is not breaking. So a server that declares no
  skills when you lock it and starts shipping some later keeps `check` green.
  Read the `skill_added` lines and re-lock to pin them.

- **Semantic constraints are invisible to a schema.** The `server-filesystem`
  findings (10 on 1.0.0, 20 on 2.4.0, 25 since v0.12.0) are valid-shaped paths that the server
  refuses under the allowed root, for example `ENOENT` on a file that does not
  exist, or `copy_file` refusing a directory. Not every one of the 20 was read.
  The schema says "any string", the server is right to refuse, and mcpvet
  cannot know that. Treat `rejected_valid` as a prompt to read, or `-skip` the
  tool.
- **A multi-round-trip call is completed only for what the client offers.**
  On MCP 2026-07-28 a tool can answer `resultType: "input_required"` (it asks
  the client for roots, say) instead of a result. Since v0.10.1 (go-sdk v1.9.0)
  mcpvet's client answers and retries, so `server-everything`'s
  `get-roots-list` is fuzzed, and since v0.11.0 an elicitation request is
  answered with a decline. A tool that keeps asking past the SDK's 10
  retries, or asks for sampling, is still listed under `not fuzzed` and none
  of its bugs are seen.
- **Twins that both change are paired arbitrarily.** When several tools share
  a name and more than one of them changes, the drift count and kinds are
  right but which stored twin a rewrite is reported against is lockfile order
  (2026-12-24).
- **A tool behind a URL elicitation is not fuzzed past it.** A `-32042`
  answer is never completed, so what the tool does after the user signs in is
  not seen (2026-12-22).
- **Tools that need a client capability are not fuzzed.** mcpvet declares
  roots and elicitation, nothing else. A tool that answers `-32021` (for
  sampling or the tasks extension, say) is listed under `not fuzzed` with the
  capabilities it asked for. Its other cases are not run, so none of its bugs
  are seen.
- **Every elicitation is declined, so only the decline path is fuzzed.** What a
  tool does with the user's accepted answer is never reached. A tool that fails
  a valid case after a decline is not reported, even if it would also have
  failed without asking. A decline that arrives after its call timed out is
  counted against the next case.
- **A keyword the generator does not model costs an assertion, silently.**
  Accept and reject expectations are also graded by
  [google/jsonschema-go](https://github.com/google/jsonschema-go), and a
  disagreement relaxes the case to "must not crash". That removes false findings
  and can only lose real ones: a Go-SDK server validates with the same library,
  so a bug there hides an `accepted_invalid`. The report does not count relaxed
  cases.
- **A fan of refs gets no second opinion.** jsonschema-go still takes 2^n
  steps on a chain of branching refs (v0.4.4: a 40-level `anyOf` fan did not
  finish in 30 s), and the schema comes from the server under audit, so a
  schema whose inlining runs past its budget or depth falls back to the
  generator's own reading, and so does any remote ref, anchor, `$dynamicRef` or
  `$recursiveRef`. Recursive models are graded since v0.13.0 (see 2026-12-15).
  A reference cycle on the same instance (`{"$ref":"#"}`) is not reported; the
  grader just has no opinion on the cases that reach it.
- **A recursive field gets less coverage than a flat one.** Its `valid` case
  relaxes to "must not crash" unless a branch such as `null` closes the cycle,
  and so does every accept case of that tool.
- **`allOf` is read as its first member with a declared type.** For
  `wrongtype` that over-counts what is accepted, which can only drop a case,
  never add a false one.
- **No MCP tasks.** Tools that declare `execution.taskSupport: "required"` are
  listed and locked but never called. The Go SDK has no field for it (v1.7.0 to
  v1.9.0), so mcpvet reads it off the raw `tools/list` response.
- **Lockfiles written before 2026-10-22 record no annotations**, and `check`
  does not compare what it never recorded: run `mcpvet lock` again to start
  gating on `readOnlyHint`, `destructiveHint`, `idempotentHint` and
  `openWorldHint`.
- **Lockfiles written before 2026-10-19 record no task support.** A tool that
  already required tasks shows one `task_support_changed` drift on the first
  `check`; run `mcpvet lock` again.
- **The plugin needs Go.** There are no release binaries; the skill installs
  the CLI with `go install` and stops if Go is missing.
- **v0.1.0 (2026-08-26) was `@latest` until 2026-10-20.** Fixes made on main
  after it reached `go install …@latest` only with the v0.2.0 tag.
- **A stuck server costs up to `-start-timeout` plus 5 s.** On timeout or
  SIGTERM the SDK closes the server's stdin, waits 5 s, then sends SIGTERM to
  that one process; a server that spawned its own children and ignores
  SIGTERM can still leave them behind.
- **One crash per tool.** After a case kills the server, the rest of that
  tool's cases are not run, so a second, different crash in the same tool is
  not seen until the first is fixed. The restart runs the server command
  again, with whatever side effects starting it has.
- **`root_combinator` gates on one API's rule.** A root `anyOf`/`oneOf`/`allOf`
  is valid JSON Schema and valid MCP; the finding is there because the
  Anthropic Messages API refuses it (reported, not reproduced here) and clients
  forward schemas as they are. A server that already ships one goes red on its
  first `check` with v0.8.0. The fix on the server's side: move the per-case
  shape into `properties`, or into the description.
- **`name_refused` gates on one API's rule, like `root_combinator`.** A dot is
  allowed by MCP's naming guidance; the finding is there because the Anthropic
  Messages API refuses it and some clients forward names as they are. Clients
  that sanitize names first never see it. The fix on the server's side: `_` or
  `-` instead of the dot.
- **stdio only.** No Streamable HTTP transport yet.
- Resources and prompts are not locked. Output schemas are locked since
  v0.17.0; a lock written by v0.16.1 or older does not compare them until it
  is re-locked.
- **An output schema drift is not checked against real results.** mcpvet
  reports that the schema changed; whether the server's `structuredContent`
  still fits either version is not tested, and no client was run to show a
  failure from a changed shape.
- **`unresolved_ref` checks local JSON pointers (`#/...`) only.** Anchors
  (`#name`), remote refs and anything under a nested `$id` are skipped: their
  base is not the tool's own schema, so a miss would prove nothing.

## Design choices

- **Schemas are handled as decoded JSON**, not a typed model, so mcpvet vets
  any server's schema rather than only the drafts one SDK understands.
- **Shape fingerprint, not byte hash**, for the diff: key order and
  description edits inside a schema don't cause false drift, but a changed
  type, bound, or required field does. Both are stored — the byte hash still
  reports "docs-only change".
- **Descriptions are locked too.** A description rewrite is treated as
  breaking: descriptions are the part of the surface that steers the model.
- **Annotations are locked with the spec defaults applied.** Clients act on
  the hints: Claude Code 2.1.307 retries an HTTP tool call cut off mid-call
  only when the tool is read-only or idempotent, so a server that starts
  calling a destructive tool idempotent can have it run twice when an HTTP
  connection drops mid-call. Any flip is
  breaking; spelling out a default is not a change.
- **Read-only by default.** `lock` and `check` never call a tool. Fuzzing is
  opt-in and `-skip` excludes destructive tools; since v0.14.0 a `-skip`
  name the server does not list is an error, and no tool is called.

## Tiếng Việt

`mcpvet` là "package-lock cho tool của AI agent": chụp lại toàn bộ bề mặt tool
của một MCP server vào lockfile, CI sẽ fail khi server âm thầm đổi schema hay
đổi mô tả tool (kiểu rug-pull chèn lệnh vào agent), đồng thời sinh input từ
chính JSON Schema của tool — hợp lệ, biên, và độc hại — để bắt handler nào
nhận cả thứ mà schema của nó cấm, hoặc treo không trả lời. Từ v0.10.0,
lockfile còn khóa cả các skill mà server phát qua MCP (frontmatter và manifest
digest của từng file): server đổi nội dung skill hay thêm `allowed-tools` là
`mcpvet check` fail. Từ v0.17.0, lockfile khóa cả `outputSchema` của từng
tool: server đổi kiểu một trường kết quả, thêm hay bỏ output schema là
`mcpvet check` fail.

MIT © Xuan Tai Doan — built with an AI coding agent under human review.
Uses the official [modelcontextprotocol/go-sdk](https://github.com/modelcontextprotocol/go-sdk).
