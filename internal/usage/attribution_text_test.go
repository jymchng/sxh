package usage

import (
	"testing"

	"github.com/sxh-io/sxh/internal/protocol/dto"
)

// TestAttributionText: Claude Code's formatBehaviors (2.1.339's /usage
// text: "Approximate · sessions on this machine only · shares overlap"
// above the Last 24h / Last 7d blocks and their Top lists).
func TestAttributionText(t *testing.T) {
	var many []dto.UsageShare
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
		many = append(many, dto.UsageShare{Name: n, Pct: 3})
	}
	a := &dto.UsageAttribution{
		Day: dto.UsageBehaviors{Requests: 1, Sessions: 1,
			Recommendations: []dto.UsageRecommendation{{Pct: 7, Title: "Compact before you step away", Detail: "3 cache misses"}, {Pct: 34, Title: "Start fresh when you switch tasks"}},
			Skills:          []dto.UsageShare{{Name: "review", Pct: 12}}, MCPServers: []dto.UsageShare{{Name: "github", Pct: 9}}},
		Week: dto.UsageBehaviors{Requests: 40, Sessions: 3, Agents: many, Plugins: []dto.UsageShare{{Name: "tools", Pct: 5}}},
	}
	want := "What's contributing to your usage?\n" +
		"Approximate · sessions on this machine only · shares overlap\n" +
		"\n" +
		"Last 24h · 1 request · 1 session\n" +
		"   7%  Compact before you step away · 3 cache misses\n" +
		"  34%  Start fresh when you switch tasks\n" +
		"  Top skills: /review 12%\n" +
		"  Top MCP servers: github 9%\n" +
		"\n" +
		"Last 7d · 40 requests · 3 sessions\n" +
		"  Top subagents: a 3%, b 3%, c 3%, d 3%, e 3%, f 3%, g 3%, h 3%, +2 more\n" +
		"  Top plugins: tools 5%"
	if got := AttributionText(a); got != want {
		t.Fatalf("text:\n%s\nwant:\n%s", got, want)
	}
	if got := AttributionText(&dto.UsageAttribution{Day: dto.UsageBehaviors{Requests: 3}}); got != "" {
		t.Fatalf("empty windows: %q", got)
	}
}
