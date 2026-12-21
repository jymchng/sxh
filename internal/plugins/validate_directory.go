package plugins

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DirectoryFinding is one finding of the plugin directory checks that
// Claude Code's `plugin validate` prints after the manifest's own
// errors and warnings (2.1.353; captures/cc-2.1.353/plugin-validate).
// The plugin directory is the catalog that plugins are submitted to.
type DirectoryFinding struct {
	Code     string `json:"code"`
	Title    string `json:"title"`
	Severity string `json:"severity"` // error, warning
	// Blocking is true for a problem the directory refuses a
	// submission for.
	Blocking bool `json:"blocking"`
	// Hold is false in every finding of these checks.
	Hold    bool   `json:"hold"`
	File    string `json:"file"`
	Field   string `json:"field"`
	Message string `json:"message"`
	Fix     string `json:"fix,omitempty"`
}

// DirectoryReport is the "directory" member of the validation report.
type DirectoryReport struct {
	Findings []DirectoryFinding `json:"findings"`
	// Undecided are the codes of rules that could not be decided,
	// because a file of the plugin could not be used; Incomplete is
	// then true and --profile directory fails. Notes say which files.
	Undecided  []string `json:"undecided"`
	Incomplete bool     `json:"incomplete"`
	Notes      []string `json:"notes"`
}

// Blocking counts the findings the directory refuses a submission for.
func (d *DirectoryReport) Blocking() int {
	n := 0
	if d != nil {
		for _, f := range d.Findings {
			if f.Blocking {
				n++
			}
		}
	}
	return n
}

// Warnings counts the directory's warnings.
func (d *DirectoryReport) Warnings() int {
	if d == nil {
		return 0
	}
	return len(d.Findings) - d.Blocking()
}

// readmeMinWords is the fewest words of a README the directory takes.
const readmeMinWords = 40

// directoryChecks runs the checks sxh has of the plugin directory's:
// the README (missing, or under 40 words), the licence (a LICENSE file
// or `license` in plugin.json) and the icon (missing, or not a PNG or
// SVG). A README or LICENSE at the repository root also counts for a
// plugin in a sub-folder.
func directoryChecks(p *Plugin, keys map[string]json.RawMessage) *DirectoryReport {
	d := &DirectoryReport{Findings: []DirectoryFinding{}, Undecided: []string{}, Notes: []string{}}
	manifestRel := ManifestName
	if rel, err := filepath.Rel(p.Dir, p.ManifestPath); err == nil {
		manifestRel = filepath.ToSlash(rel)
	}
	d.Findings = append(d.Findings, directoryEarly(p, keys, manifestRel)...)
	folders := []string{p.Dir}
	if root := repositoryRoot(p.Dir); root != "" && root != p.Dir {
		folders = append(folders, root)
	}

	readme, readmeName := "", ""
	for _, dir := range folders {
		if name := findFile(dir, func(n string) bool { return strings.EqualFold(n, "README.md") }); name != "" {
			readme, readmeName = filepath.Join(dir, name), name
			break
		}
	}
	switch {
	case readme == "":
		d.Findings = append(d.Findings, DirectoryFinding{
			Code: "README_MISSING", Title: "README missing", Severity: "error", Blocking: true, File: "README.md",
			Message: "This plugin has no README.md. People who install it and the directory's automated review read the README to learn what it does; the first line of a README in the plugin folder also stands in as the listing summary when plugin.json has no description.",
			Fix:     "Add a README.md to the plugin folder describing what the plugin does, how to use it, and any setup it needs, in at least 40 words. A README at the repository root also counts for a plugin in a sub-folder.",
		})
	default:
		b, _ := os.ReadFile(readme)
		if n := len(strings.Fields(string(b))); n < readmeMinWords {
			word := "words"
			if n == 1 {
				word = "word"
			}
			d.Findings = append(d.Findings, DirectoryFinding{
				Code: "README_TRIVIAL", Title: "README too short or couldn’t be read", Severity: "error", Blocking: true, File: readmeName,
				Message: fmt.Sprintf("README has %d %s; at least 40 are required so the listing has a usable description.", n, word),
				Fix:     "Add a few sentences on what the plugin does, how to use it and any setup it needs: at least 40 words in all.",
			})
		}
	}

	licensed := strings.TrimSpace(p.Manifest.License) != ""
	for _, dir := range folders {
		if licensed {
			break
		}
		licensed = findFile(dir, func(n string) bool {
			base := strings.ToUpper(strings.TrimSuffix(n, filepath.Ext(n)))
			return base == "LICENSE" || base == "LICENCE" || base == "COPYING"
		}) != ""
	}
	if !licensed {
		d.Findings = append(d.Findings, DirectoryFinding{
			Code: "LICENSE_MISSING", Title: "License missing", Severity: "error", Blocking: true, File: "LICENSE",
			Message: "This plugin has no LICENSE file and plugin.json has no `license`. The directory requires one of them.",
			Fix:     "Add a LICENSE file to the plugin folder, or set `license` (an SPDX id) in plugin.json. A LICENSE at the repository root also counts for a plugin in a sub-folder.",
		})
	}

	icon := ""
	var listed string
	if json.Unmarshal(keys["icon"], &listed) == nil && listed != "" {
		icon = filepath.ToSlash(strings.TrimPrefix(listed, "./"))
	}
	listedMissing := false
	if icon != "" {
		switch abs, err := confine(p.Dir, icon); {
		case strings.HasPrefix(listed, "https://"):
			icon = "" // a listing URL, not a file to check
			listed = "https://"
		case err != nil:
			listedMissing = true
		default:
			st, err := os.Stat(abs)
			listedMissing = err != nil || !st.Mode().IsRegular()
		}
	}
	if icon == "" && listed == "" {
		for _, rel := range []string{".claude-plugin/icon.png", ".claude-plugin/icon.svg", "assets/icon.png", "assets/icon.svg", "icon.png", "icon.svg"} {
			if st, err := os.Stat(filepath.Join(p.Dir, filepath.FromSlash(rel))); err == nil && st.Mode().IsRegular() {
				icon = rel
				break
			}
		}
	}
	switch {
	case listed == "https://":
	case listedMissing:
		d.Findings = append(d.Findings, DirectoryFinding{
			Code: "ICON_INVALID", Title: "Icon can’t be used", Severity: "warning", File: manifestRel, Field: "icon",
			Message: fmt.Sprintf("manifest `icon` points at %q, which is not a file in the plugin.", listed),
		})
	case icon == "":
		d.Findings = append(d.Findings, DirectoryFinding{
			Code: "ICON_MISSING", Title: "No icon", Severity: "warning", File: manifestRel, Field: "icon",
			Message: "No icon found in the plugin. The validator looked for `icon` in plugin.json and for a file at .claude-plugin/icon.png or .svg, assets/icon.png or .svg, or a similar path.",
			Fix:     "Add a square PNG to the plugin folder at .claude-plugin/icon.png, or a square JPEG at .claude-plugin/icon.jpg with `icon` in plugin.json set to it: 512 to 2048 px on each side, under 2 MB. SVG and WebP are not accepted. That file may become the listing icon only once: the first time the plugin is saved or submitted in the developer portal. Adding or changing it later does not change the icon.",
		})
	case !usableIcon(p.Dir, icon):
		d.Findings = append(d.Findings, DirectoryFinding{
			Code: "ICON_INVALID", Title: "Icon can’t be used", Severity: "warning", File: icon,
			Message: "Icon file is not a usable SVG/PNG (unrecognised format, or an SVG with script, event handlers, foreignObject, animation, style or non-fragment references).",
		})
	}
	directoryLate(d, p, keys, manifestRel)
	return d
}

// findFile returns the name of the first regular file in dir that ok
// accepts.
func findFile(dir string, ok func(name string) bool) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() && ok(e.Name()) {
			return e.Name()
		}
	}
	return ""
}

// repositoryRoot is the nearest folder at or above dir that holds
// .git, or "".
func repositoryRoot(dir string) string {
	for d := dir; ; {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		up := filepath.Dir(d)
		if up == d {
			return ""
		}
		d = up
	}
}

// usableIcon reports whether the icon file is a PNG, a JPEG or an SVG
// without script (the format checks of the directory's that sxh has).
func usableIcon(dir, rel string) bool {
	abs, err := confine(dir, rel)
	if err != nil {
		return false
	}
	b, err := os.ReadFile(abs)
	if err != nil || len(b) < 24 {
		return false
	}
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")), bytes.HasPrefix(b, []byte("\xff\xd8\xff")):
		return true
	case bytes.HasPrefix(b, []byte("RIFF")) && string(b[8:12]) == "WEBP":
		// Claude Code 2.1.353 takes a WebP file named by `icon` here.
		return true
	}
	low := bytes.ToLower(b)
	if !bytes.Contains(low, []byte("<svg")) {
		return false
	}
	for _, bad := range []string{"<script", "<foreignobject", "<animate", "<set", "<style", " on"} {
		if bad == " on" {
			// An event handler attribute: on<name>=.
			for i := bytes.Index(low, []byte(bad)); i >= 0; {
				rest := low[i+3:]
				j := 0
				for j < len(rest) && rest[j] >= 'a' && rest[j] <= 'z' {
					j++
				}
				if j > 0 && j < len(rest) && rest[j] == '=' {
					return false
				}
				next := bytes.Index(rest, []byte(bad))
				if next < 0 {
					break
				}
				i += 3 + next
			}
			continue
		}
		if bytes.Contains(low, []byte(bad)) {
			return false
		}
	}
	return true
}
