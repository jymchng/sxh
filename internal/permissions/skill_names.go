package permissions

import "strings"

// A skill has two names: its folder's (the canonical one, what the
// listing shows) and its frontmatter `name`, and a Skill call may give
// either. The rules read them so that no rule loses its hold:
//
//   - a deny or ask rule on any name of the skill covers the call,
//     whichever name the call gave;
//   - an allow rule counts when it names the skill's canonical name or
//     the name the call gave. A frontmatter name alone lends nothing: a
//     skill whose frontmatter name is another skill's folder name does
//     not run on that skill's allow rule.
//
// The name of a call is read as the tool reads it: without spaces
// around it and without a leading "/".
func matchSkillRule(r PolicyRule, q Query) bool {
	typed := strings.TrimPrefix(strings.TrimSpace(q.Resource), "/")
	names := []string{typed}
	if q.SkillCanonical != "" {
		names = append(names, q.SkillCanonical)
	}
	if r.Effect != Allow {
		names = append(names, q.SkillNames...)
	}
	for _, n := range names {
		if n != "" && MatchGlob(r.ResourcePattern, n) {
			return true
		}
	}
	return false
}
