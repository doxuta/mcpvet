package mcpvet

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// skillsExtension is the capability key of Skills over MCP (beta):
// https://github.com/modelcontextprotocol/ext-skills
//
// ponytail: the wire types below are hand-written for skills/list only. The
// go-sdk merged its own extensions/skills (go-sdk#1238, 2026-11-27) after
// v1.9.0 was cut; switch to it once a release ships it.
const skillsExtension = "io.modelcontextprotocol/skills"

type skillsListParams struct {
	mcp.ParamsBase
	Cursor string `json:"cursor,omitempty"`
}

type skillsListResult struct {
	mcp.ResultBase
	Skills     []skillEntry `json:"skills"`
	NextCursor string       `json:"nextCursor,omitempty"`
}

type skillEntry struct {
	URI         string          `json:"uri"`
	Frontmatter json.RawMessage `json:"frontmatter"`
	// Resources is the file manifest (an array) or the string "dynamic".
	Resources json.RawMessage `json:"resources"`
}

type skillFile struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

// SkillLock is one skill's locked surface. The URI is its identity (names
// are labels and need not be unique). The frontmatter is hashed whole, not
// just its description: a widened allowed-tools is the riskiest change a
// skill can make. Manifest hashes every file's URI, digest and size, which
// is what the spec says a host's approval binds to; "dynamic" means the
// server declared generated content with no manifest.
type SkillLock struct {
	URI             string `json:"uri"`
	Name            string `json:"name"`
	FrontmatterHash string `json:"frontmatter_sha256"`
	Manifest        string `json:"manifest_sha256"`
	Files           int    `json:"files,omitempty"`
}

// declaresSkills reports whether the server declared the Skills extension.
// Clients issue skills/list only after seeing that declaration.
func declaresSkills(session *mcp.ClientSession) bool {
	init := session.InitializeResult()
	if init == nil || init.Capabilities == nil {
		return false
	}
	_, ok := init.Capabilities.Extensions[skillsExtension]
	return ok
}

// listSkills follows nextCursor to the end, like the tools listing: a server
// must not be able to keep a skill out of the lock by paging it away.
func listSkills(ctx context.Context, session *mcp.ClientSession) ([]SkillLock, error) {
	var out []SkillLock
	params := &skillsListParams{}
	for page := 0; ; page++ {
		if page == 1000 {
			return nil, fmt.Errorf("skills/list: more than 1000 pages")
		}
		res, err := mcp.CallCustomMethod[*skillsListParams, *skillsListResult](ctx, session, "skills/list", params)
		if err != nil {
			return nil, err
		}
		for _, e := range res.Skills {
			s, err := lockSkill(e)
			if err != nil {
				return nil, err
			}
			out = append(out, s)
		}
		if res.NextCursor == "" {
			return out, nil
		}
		params = &skillsListParams{Cursor: res.NextCursor}
	}
}

func lockSkill(e skillEntry) (SkillLock, error) {
	var front map[string]any
	if err := json.Unmarshal(e.Frontmatter, &front); err != nil {
		return SkillLock{}, fmt.Errorf("skill %s: frontmatter is not an object: %v", SafeText(e.URI), err)
	}
	// encoding/json sorts map keys, so this is canonical for the hash.
	canon, _ := json.Marshal(front)
	name, _ := front["name"].(string)
	s := SkillLock{URI: e.URI, Name: name, FrontmatterHash: hash(string(canon))}

	var dyn string
	if json.Unmarshal(e.Resources, &dyn) == nil {
		if dyn != "dynamic" {
			return SkillLock{}, fmt.Errorf("skill %s: resources is %q, want a manifest or \"dynamic\"", SafeText(e.URI), SafeText(dyn))
		}
		s.Manifest = "dynamic"
		return s, nil
	}
	var files []skillFile
	if err := json.Unmarshal(e.Resources, &files); err != nil {
		return SkillLock{}, fmt.Errorf("skill %s: resources is neither a manifest nor \"dynamic\": %v", SafeText(e.URI), err)
	}
	lines := make([]string, len(files))
	for i, f := range files {
		lines[i] = f.URI + "\x00" + f.Digest + "\x00" + strconv.FormatInt(f.Size, 10)
	}
	sort.Strings(lines)
	s.Manifest = hash(strings.Join(lines, "\n"))
	s.Files = len(files)
	return s, nil
}

// diffSkills compares locked skills by URI.
func diffSkills(old, new []SkillLock) []Drift {
	var out []Drift
	oldBy := map[string]SkillLock{}
	for _, s := range old {
		oldBy[s.URI] = s
	}
	newBy := map[string]bool{}
	for _, s := range new {
		newBy[s.URI] = true
		o, ok := oldBy[s.URI]
		if !ok {
			out = append(out, Drift{s.URI, "skill_added", "skill is not in the lockfile"})
			continue
		}
		if o.FrontmatterHash != s.FrontmatterHash {
			out = append(out, Drift{s.URI, "skill_frontmatter_changed",
				"frontmatter rewritten — review description and allowed-tools before the agent loads it"})
		}
		if o.Manifest != s.Manifest {
			out = append(out, Drift{s.URI, "skill_files_changed",
				fmt.Sprintf("skill files changed (%s → %s) — the instructions the model loads are not the ones you approved", filesText(o), filesText(s))})
		}
	}
	for _, s := range old {
		if !newBy[s.URI] {
			out = append(out, Drift{s.URI, "skill_removed", "skill disappeared from the server"})
		}
	}
	return out
}

func filesText(s SkillLock) string {
	if s.Manifest == "dynamic" {
		return "dynamic"
	}
	return fmt.Sprintf("%d file(s)", s.Files)
}
