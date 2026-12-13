package mcp

// Skills served by an MCP server (the skills extension of revision
// 2026-07-28), as Claude Code 2.1.337 reads them: skills/list gives
// entries {uri, frontmatter, resources}, where uri is the address of the
// skill's SKILL.md ("<scheme>:<...>/<name>/SKILL.md") and resources the
// skill's files with their sha256 digest and size. Loading a skill reads
// its SKILL.md with resources/read and checks it against the entry.
// Built from a best guess: the bundle's schemas and texts.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Limits of Claude Code's skill listing.
const (
	maxSkillsPerServer = 100
	maxSkillPages      = 20
	maxSkillListBytes  = 512 << 10
	maxSkillFiles      = 512
	maxSkillURIBytes   = 2048
	maxSkillBytes      = 16 << 20
	maxSkillMDBytes    = 1 << 20
	maxFrontmatterJSON = 4 * 1024
)

// SkillFile is one file of an MCP skill.
type SkillFile struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

// SkillEntry is one valid skill of a server's skills/list.
type SkillEntry struct {
	// URI is the address of the skill's SKILL.md.
	URI         string         `json:"uri"`
	Frontmatter map[string]any `json:"frontmatter"`
	Files       []SkillFile    `json:"resources"`
	// Name and Description are the frontmatter's; Root is the skill's
	// directory address (URI without "/SKILL.md"); SkillMD its file.
	Name        string    `json:"-"`
	Description string    `json:"-"`
	Root        string    `json:"-"`
	SkillMD     SkillFile `json:"-"`
}

// Text returns a string field of the frontmatter ("" when absent).
func (e SkillEntry) Text(key string) string {
	s, _ := e.Frontmatter[key].(string)
	return s
}

var skillNameRE = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
var digestRE = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
var schemeRE = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*:/*[^/]`)

// SkillDeclines are Claude Code's reasons for not loading an entry
// ("Skill ... not loaded: <n> <reason>").
var SkillDeclines = map[string]string{
	"invalid_entry":         "with an entry that is not a valid skill entry",
	"uri_too_long":          fmt.Sprintf("with a URI longer than %d bytes", maxSkillURIBytes),
	"frontmatter_too_large": "with frontmatter larger than Claude Code reads",
	"invalid_name":          "with a name or last URI segment that is not a valid skill name",
	"name_mismatch":         "with a name that differs from the URI's last segment",
	"invalid_manifest":      "with a file list that omits SKILL.md, repeats a file, or leaves the skill directory",
	"too_many_resources":    fmt.Sprintf("with more than %d files", maxSkillFiles),
	"too_large":             "larger than 16 MiB",
	"skill_md_too_large":    "with a SKILL.md over 1 MB",
	"dynamic_declined":      "generated dynamically (no file list to verify)",
	"placeholder_uri":       "with a directory URI that holds a dollar sign, which a placeholder such as $ARGUMENTS in a skill's text uses (the server can write it as %24)",
	"unparseable_uri":       "with a directory URI whose scheme and host part a URL parser cannot read",
	"duplicate_uri":         "listed more than once (the first entry is used)",
	"duplicate_name":        "sharing a name and directory with another skill",
	"past_list_bytes":       "not within the first 512 KiB of the listing (the server must list fewer skills or shorten their entries)",
}

// ParseSkillEntry checks one skills/list entry as Claude Code does. It
// returns the entry, or the reason it is declined (a SkillDeclines key).
func ParseSkillEntry(raw json.RawMessage) (SkillEntry, string) {
	var loose struct {
		URI       any             `json:"uri"`
		Resources json.RawMessage `json:"resources"`
	}
	if json.Unmarshal(raw, &loose) != nil {
		return SkillEntry{}, "invalid_entry"
	}
	var files []map[string]any
	if json.Unmarshal(loose.Resources, &files) == nil && len(files) > maxSkillFiles {
		return SkillEntry{}, "too_many_resources"
	}
	if s, ok := loose.URI.(string); ok && len(s) > maxSkillURIBytes {
		return SkillEntry{}, "uri_too_long"
	}
	for _, f := range files {
		if s, ok := f["uri"].(string); ok && len(s) > maxSkillURIBytes {
			return SkillEntry{}, "uri_too_long"
		}
	}
	var e struct {
		URI         *string         `json:"uri"`
		Frontmatter map[string]any  `json:"frontmatter"`
		Resources   json.RawMessage `json:"resources"`
	}
	if json.Unmarshal(raw, &e) != nil || e.URI == nil || e.Frontmatter == nil || len(e.Resources) == 0 {
		return SkillEntry{}, "invalid_entry"
	}
	name, _ := e.Frontmatter["name"].(string)
	desc, ok := e.Frontmatter["description"].(string)
	if name == "" || !ok {
		return SkillEntry{}, "invalid_entry"
	}
	var dynamic string
	isDynamic := json.Unmarshal(e.Resources, &dynamic) == nil && dynamic == "dynamic"
	var list []SkillFile
	if !isDynamic {
		if err := json.Unmarshal(e.Resources, &list); err != nil {
			return SkillEntry{}, "invalid_entry"
		}
		for _, f := range list {
			if !digestRE.MatchString(f.Digest) || f.Size < 0 {
				return SkillEntry{}, "invalid_entry"
			}
		}
	}
	uri := *e.URI
	root, ok := strings.CutSuffix(uri, "/SKILL.md")
	if !ok || !schemeRE.MatchString(root) {
		return SkillEntry{}, "invalid_entry"
	}
	if strings.Contains(root, "$") {
		return SkillEntry{}, "placeholder_uri"
	}
	seg := root[strings.LastIndex(root, "/")+1:]
	if !validSkillName(name) || !validSkillName(seg) {
		return SkillEntry{}, "invalid_name"
	}
	if seg != name {
		return SkillEntry{}, "name_mismatch"
	}
	if _, err := url.Parse(root); err != nil {
		return SkillEntry{}, "unparseable_uri"
	}
	if fm, _ := json.Marshal(e.Frontmatter); len(fm) > maxFrontmatterJSON {
		return SkillEntry{}, "frontmatter_too_large"
	}
	if isDynamic {
		return SkillEntry{}, "dynamic_declined"
	}
	seen := map[string]bool{}
	var md *SkillFile
	var total int64
	for i, f := range list {
		if seen[f.URI] || (f.URI != uri && !strings.HasPrefix(f.URI, root+"/")) {
			return SkillEntry{}, "invalid_manifest"
		}
		seen[f.URI] = true
		if f.URI == uri {
			md = &list[i]
		}
		total += f.Size
	}
	if md == nil {
		return SkillEntry{}, "invalid_manifest"
	}
	if total > maxSkillBytes {
		return SkillEntry{}, "too_large"
	}
	if md.Size > maxSkillMDBytes {
		return SkillEntry{}, "skill_md_too_large"
	}
	return SkillEntry{URI: uri, Frontmatter: e.Frontmatter, Files: list, Name: name, Description: desc, Root: root, SkillMD: *md}, ""
}

func validSkillName(s string) bool {
	return utf8.RuneCountInString(s) <= 64 && s != "" && skillNameRE.MatchString(s)
}

// SkillListing is a server's skills: the valid entries and the count of
// declined ones by reason.
type SkillListing struct {
	Skills   []SkillEntry
	Declined map[string]int
}

// ListSkills reads skills/list (all pages, within Claude Code's limits:
// 100 skills, 20 pages, 512 KiB of entries). An error of the first page
// is returned; a later page's ends the listing with what was read.
func (c *Client) ListSkills(ctx context.Context) (SkillListing, error) {
	out := SkillListing{Declined: map[string]int{}}
	if !c.modern || !c.info.HasSkills {
		return out, errors.New("skills/list not sent: this connection is not known to use MCP protocol version 2026-07-28 or later")
	}
	seen := map[string]bool{}
	names := map[string]bool{}
	bytes := 0
	cursor := ""
	for page := 0; page < maxSkillPages && len(out.Skills) < maxSkillsPerServer; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var res struct {
			Skills     []json.RawMessage `json:"skills"`
			NextCursor string            `json:"nextCursor"`
		}
		if err := c.call(ctx, "skills/list", params, &res); err != nil {
			if page == 0 {
				return out, err
			}
			break
		}
		for _, raw := range res.Skills {
			if bytes += len(raw); bytes > maxSkillListBytes {
				out.Declined["past_list_bytes"]++
				continue
			}
			if len(out.Skills) >= maxSkillsPerServer {
				break
			}
			e, reason := ParseSkillEntry(raw)
			switch {
			case reason != "":
				out.Declined[reason]++
			case seen[e.URI]:
				out.Declined["duplicate_uri"]++
			case names[e.Name]:
				out.Declined["duplicate_name"]++
			default:
				seen[e.URI], names[e.Name] = true, true
				out.Skills = append(out.Skills, e)
			}
		}
		if bytes > maxSkillListBytes {
			break
		}
		cursor = res.NextCursor
		if cursor == "" {
			break
		}
	}
	return out, nil
}

// GetSkill asks the server for one skill's current entry (skills/get).
func (c *Client) GetSkill(ctx context.Context, uri string) (SkillEntry, string, error) {
	if !c.modern || !c.info.HasSkills {
		return SkillEntry{}, "", errors.New("skills/get not sent: this connection is not known to use MCP protocol version 2026-07-28 or later, or its server does not declare the skills extension")
	}
	var res struct {
		Skill json.RawMessage `json:"skill"`
	}
	if err := c.call(ctx, "skills/get", map[string]any{"uri": uri}, &res); err != nil {
		return SkillEntry{}, "", err
	}
	if len(res.Skill) == 0 {
		return SkillEntry{}, "invalid_entry", nil
	}
	e, reason := ParseSkillEntry(res.Skill)
	return e, reason, nil
}

// SkillLoadError is a SKILL.md that could not be used. Reason is a
// SkillLoadReasons key.
type SkillLoadError struct{ Reason string }

func (e *SkillLoadError) Error() string { return SkillLoadReasons[e.Reason] }

// SkillLoadReasons are Claude Code's texts ("The skill ... was not
// loaded, <text>").
var SkillLoadReasons = map[string]string{
	"not_found":              "because its SKILL.md file is not at the address that the server listed for it",
	"unexpected_contents":    "because the server's answer did not hold exactly its SKILL.md file, in a form that this app can read",
	"size_mismatch":          "because the content of its SKILL.md file does not match the size that the server listed for it",
	"digest_mismatch":        "because the content of its SKILL.md file does not match the checksum that the server listed for it",
	"no_frontmatter":         "because its SKILL.md file has no header",
	"unreadable_frontmatter": "because the header of its SKILL.md file is not written in a form that this app can read",
	"frontmatter_mismatch":   "because the header of its SKILL.md file does not match the details that the server listed for it",
}

// ReadSkillMD reads a skill's SKILL.md with resources/read and checks
// it against the entry: exactly that file, its listed size and sha256
// digest.
func (c *Client) ReadSkillMD(ctx context.Context, e SkillEntry) (string, error) {
	contents, err := c.ReadResource(ctx, e.URI)
	if err != nil {
		var rpcErr *RPCError
		if errors.As(err, &rpcErr) && rpcErr.Code == -32002 {
			return "", &SkillLoadError{Reason: "not_found"}
		}
		return "", err
	}
	if len(contents) != 1 || contents[0].URI != e.URI {
		return "", &SkillLoadError{Reason: "unexpected_contents"}
	}
	var data []byte
	switch rc := contents[0]; {
	case rc.Text != "":
		data = []byte(rc.Text)
	case rc.Blob != "":
		b, err := base64.StdEncoding.DecodeString(rc.Blob)
		if err != nil {
			return "", &SkillLoadError{Reason: "unexpected_contents"}
		}
		data = b
	default:
		data = nil
	}
	if int64(len(data)) != e.SkillMD.Size {
		return "", &SkillLoadError{Reason: "size_mismatch"}
	}
	sum := sha256.Sum256(data)
	if "sha256:"+hex.EncodeToString(sum[:]) != e.SkillMD.Digest {
		return "", &SkillLoadError{Reason: "digest_mismatch"}
	}
	return string(data), nil
}

// SkillVersion is the version an approval of an MCP skill is for
// (Claude Code 2.1.337 `tWe`): "sha256:" and the hex SHA-256 of the
// length-prefixed ("<bytes>:<text>") list of the server's name, the
// SKILL.md address, then each listed file's address and digest, the
// files sorted by the bytes of their address.
func SkillVersion(server string, e SkillEntry) string {
	files := append([]SkillFile(nil), e.Files...)
	sort.SliceStable(files, func(i, j int) bool { return files[i].URI < files[j].URI })
	parts := []string{server, e.URI}
	for _, f := range files {
		parts = append(parts, f.URI, f.Digest)
	}
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(strconv.Itoa(len(p)))
		b.WriteByte(':')
		b.WriteString(p)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return "sha256:" + hex.EncodeToString(sum[:])
}
