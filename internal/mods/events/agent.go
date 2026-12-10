package events

import (
	"fmt"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

func init() {
	host.RegisterEvent(host.EventSpec{Name: "agent.offer", Pinned: []string{"agent", "source", "provider", "agentId"},
		Validate: validateOffer})
	host.RegisterEvent(host.EventSpec{Name: "agent.spawn",
		Pinned:   []string{"tool_use_id", "subagentType", "provider", "parentModel", "parentAgentId", "background", "fork", "isTeammate", "workflow", "resume"},
		Validate: validateSpawn})
	host.RegisterEvent(host.EventSpec{Name: "agent.report", Pinned: []string{"agentId", "parentAgentId", "copiedTo", "subagentType", "provider", "status"},
		Validate: validateReport})
}

// Provider is the origin of an agent type: the engine's, or the plugin
// that registered it ({plugin, tier}).
func Provider(plugin, tier string) *jsrt.Object {
	if plugin == "" {
		return host.EngineOrigin.Value()
	}
	if tier == "" {
		tier = "user"
	}
	return jsrt.NewObject("plugin", plugin, "tier", tier)
}

// AgentOffer is agent.offer's e.
func AgentOffer(agent, description, source string, provider *jsrt.Object, agentID string) *jsrt.Object {
	return withAgent(jsrt.NewObject("agent", agent, "description", description, "source", source, "provider", provider), agentID)
}

func validateOffer(r host.Value) error {
	v, ok := jsrt.Field(r, "isOffered")
	if !ok {
		return fmt.Errorf("isOffered is missing")
	}
	if _, b := v.(bool); !b {
		return fmt.Errorf("isOffered is not a boolean")
	}
	return nil
}

// Offered reads agent.offer's answer.
func Offered(r host.Value) bool {
	v, _ := jsrt.Field(r, "isOffered")
	b, ok := v.(bool)
	return !ok || b
}

// Spawn is what agent.spawn hears.
type Spawn struct {
	ToolUseID, Prompt, Description, SubagentType string
	Provider                                     *jsrt.Object
	Model, ParentModel, ParentAgentID            string
	PermissionMode                               string
	Background, Fork, Teammate                   bool
	ResumeAgentID, Name, Cwd                     string
}

// AgentSpawn is agent.spawn's e.
func AgentSpawn(s Spawn) *jsrt.Object {
	prov := s.Provider
	if prov == nil {
		prov = host.EngineOrigin.Value()
	}
	e := jsrt.NewObject("tool_use_id", s.ToolUseID, "prompt", s.Prompt, "description", s.Description,
		"subagentType", s.SubagentType, "provider", prov)
	if s.Model != "" {
		e.Set("model", s.Model)
	}
	e.Set("parentModel", s.ParentModel)
	if s.ParentAgentID != "" {
		e.Set("parentAgentId", s.ParentAgentID)
	}
	if s.PermissionMode != "" {
		e.Set("permissionMode", s.PermissionMode)
	}
	e.Set("background", s.Background)
	e.Set("fork", s.Fork)
	if s.Teammate {
		e.Set("isTeammate", true)
	}
	if s.ResumeAgentID != "" {
		e.Set("resume", jsrt.NewObject("agentId", s.ResumeAgentID))
	}
	if s.Name != "" {
		e.Set("name", s.Name)
	}
	if s.Cwd != "" {
		e.Set("cwd", s.Cwd)
	}
	return e
}

func validateSpawn(r host.Value) error {
	if d, ok := jsrt.Field(r, "deny"); ok {
		if _, s := d.(string); !s {
			return fmt.Errorf("deny is not a string")
		}
		return nil
	}
	return ev3Strings("model")(r)
}

// SpawnAnswer reads agent.spawn's answer: the model to run on, or a
// deny; the rewritten prompt and description are read from core's e.
func SpawnAnswer(r host.Value) (model, deny string) {
	if d, ok := jsrt.Field(r, "deny"); ok {
		s, _ := d.(string)
		return "", s
	}
	return jsrt.StringField(r, "model"), ""
}

// Report is what agent.report hears.
type Report struct {
	AgentID, ParentAgentID, SubagentType, Status, Text string
	Provider                                           *jsrt.Object
}

// AgentReport is agent.report's e.
func AgentReport(r Report) *jsrt.Object {
	prov := r.Provider
	if prov == nil {
		prov = host.EngineOrigin.Value()
	}
	e := jsrt.NewObject("agentId", r.AgentID)
	if r.ParentAgentID != "" {
		e.Set("parentAgentId", r.ParentAgentID)
	}
	e.Set("subagentType", r.SubagentType)
	e.Set("provider", prov)
	e.Set("status", r.Status)
	e.Set("text", r.Text)
	return e
}

func validateReport(r host.Value) error {
	if c, ok := jsrt.Field(r, "consumed"); ok {
		if _, s := c.(string); !s {
			return fmt.Errorf("consumed is not a string")
		}
		return nil
	}
	return ev3Strings("text")(r)
}

// ReportAnswer reads agent.report's answer: the text the parent gets,
// a warning to lead it, or consumed (the parent gets nothing).
func ReportAnswer(r host.Value) (text, warning, consumed string, isConsumed bool) {
	if c, ok := jsrt.Field(r, "consumed"); ok {
		s, _ := c.(string)
		return "", "", s, true
	}
	return jsrt.StringField(r, "text"), jsrt.StringField(r, "warning"), "", false
}
