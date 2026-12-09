package automodesetup

// Answers are the answers of the setup dialog.
type Answers struct {
	// Posture is "enterprise" (Work), "open-source", "personal" (Hobby)
	// or "mixed".
	Posture string `json:"posture"`
	// Scope is "project" (the dialog always answers this) or "all".
	Scope string `json:"scope"`
	// Depth is "both", "shell", "repos" or "here": the optional reads.
	Depth string `json:"depth"`
}

// Postures, Scopes and Depths are the valid answers, in Claude Code's
// order.
var (
	Postures = []string{"personal", "open-source", "enterprise", "mixed"}
	Scopes   = []string{"all", "project"}
	Depths   = []string{"both", "shell", "repos", "here"}
)

// Consent is what the answers allow the scan to read beyond the project.
type Consent struct {
	AllProjects  bool // other projects' sessions, the GitHub org
	ShellHistory bool
	HomeRepos    bool
}

// ConsentOf maps the answers to the optional reads; unknown answers
// allow nothing.
func ConsentOf(a Answers) Consent {
	if a.Scope != "all" && a.Scope != "project" {
		return Consent{}
	}
	all := a.Scope == "all"
	switch a.Depth {
	case "both":
		return Consent{AllProjects: all, ShellHistory: true, HomeRepos: true}
	case "shell":
		return Consent{AllProjects: all, ShellHistory: true}
	case "repos":
		return Consent{AllProjects: all, HomeRepos: true}
	case "here":
		return Consent{AllProjects: all}
	}
	return Consent{}
}

// DepthOf is the depth answer of the two optional reads.
func DepthOf(shell, repos bool) string {
	switch {
	case shell && repos:
		return "both"
	case shell:
		return "shell"
	case repos:
		return "repos"
	}
	return "here"
}

func oneOf(s string, list []string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
