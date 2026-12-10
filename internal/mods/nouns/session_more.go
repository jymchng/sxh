package nouns

// $.session.append and $.session.load (Claude Code 2.1.341, checked
// live: the refusals' wording, the answer's shape).

import (
	"crypto/rand"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// rowNameRE is a plugin's row name after "<plugin>.".
var rowNameRE = regexp.MustCompile(`^[a-z][a-z0-9]{0,63}$`)

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// appendRow reads and checks $.session.append's { message, agentId? }.
func appendRow(c *host.Call, a host.Value) (events.AppendRow, error) {
	refuse := func(why string) (events.AppendRow, error) { return events.AppendRow{}, fmt.Errorf("refused: %s", why) }
	m, ok := field(a, "message").(*jsrt.Object)
	if !ok {
		return events.AppendRow{}, fmt.Errorf("takes { message: { type, content, name?, data? }, agentId? }")
	}
	row := events.AppendRow{Plugin: c.Mod.Name, Type: jsrt.StringField(m, "type"), AgentID: jsrt.StringField(a, "agentId")}
	if row.Type != "user" && row.Type != "system" {
		return refuse(fmt.Sprintf("a %s row (a plugin appends user and system rows)", row.Type))
	}
	blocks, _ := field(m, "content").([]any)
	for _, b := range blocks {
		typ := jsrt.StringField(b, "type")
		if typ != "text" {
			return refuse(fmt.Sprintf("a %s block the conversation does not take from a plugin (a row a plugin appends carries text blocks)", typ))
		}
		row.Texts = append(row.Texts, jsrt.StringField(b, "text"))
	}
	name := jsrt.StringField(m, "name")
	named := false
	if name != "" {
		prefix, rest, ok := strings.Cut(name, ".")
		named = ok && prefix == c.Mod.Name && rowNameRE.MatchString(rest) && rest != "constructor"
	}
	if row.Type == "system" && !named && len(row.Texts) != 1 {
		return refuse("a notice that is not one text block")
	}
	if name != "" && !named {
		return refuse(fmt.Sprintf("the name %q (a row's name is %s.<a lowercase letter, then letters and digits>)", name, c.Mod.Name))
	}
	if row.Type == "user" && len(row.Texts) == 0 && !named {
		return refuse("a row with no text block")
	}
	row.Name = name
	if d, has := m.Get("data"); has && !isUndef(d) {
		row.Data, row.HasData = d, true
	}
	return row, nil
}

// sessionMore are $.session.append and load.
var sessionMore = sessionMoreMethods()

func sessionMoreMethods() []host.Method {
	return []host.Method{
		{Name: "append", Event: "session.append", Input: func(c *host.Call) (host.Value, error) {
			a := arg(c, 0)
			row, err := appendRow(c, a)
			if err != nil {
				return nil, err
			}
			e := jsrt.NewObject("message", events.AppendMessage(row), "door", "plugin",
				"origin", jsrt.NewObject("kind", "plugin", "name", c.Mod.Name), "uuid", newUUID())
			if row.AgentID != "" {
				e.Set("agentId", row.AgentID)
			}
			return e, nil
		}, Call: func(c *host.Call) (host.Value, error) {
			b, err := backend(c)
			if err != nil {
				return nil, err
			}
			row, err := appendRow(c, c.Input)
			if err != nil {
				return nil, err
			}
			row.UUID = jsrt.StringField(c.Input, "uuid")
			id, err := b.ModsAppend(c.Ctx, c.Session.ID, row)
			if err != nil {
				return nil, err
			}
			return jsrt.NewObject("message", events.AppendMessage(row), "uuid", id), nil
		}},
		{Name: "load", Event: "session.load", Input: func(c *host.Call) (host.Value, error) {
			a := arg(c, 0)
			o, ok := a.(*jsrt.Object)
			if !ok {
				return nil, fmt.Errorf("takes { id?, messages? }")
			}
			e := jsrt.NewObject()
			if id, has := o.Get("id"); has && !isUndef(id) {
				s, isStr := id.(string)
				if !isStr {
					return nil, fmt.Errorf("id is not a string")
				}
				e.Set("id", s)
			}
			if ms, has := o.Get("messages"); has && !isUndef(ms) {
				list, isList := ms.([]any)
				if !isList {
					return nil, fmt.Errorf("messages is not a list")
				}
				e.Set("messages", list)
			}
			return e, nil
		}, Call: func(c *host.Call) (host.Value, error) {
			s := session(c)
			if s == nil {
				return nil, fmt.Errorf("refused: no terminal draws this session")
			}
			before := c.Session.ID
			v, err := s.ClientCall(c.Ctx, c.Mod.Name, "session.load", c.Input, true)
			if err != nil {
				return nil, fmt.Errorf("refused: no terminal draws this session")
			}
			if skip := jsrt.StringField(v, "skip"); skip != "" {
				return jsrt.NewObject("skip", skip), nil
			}
			if id := jsrt.StringField(c.Input, "id"); id != "" {
				return jsrt.NewObject("id", id), nil
			}
			// /clear: the mods move to the new session (session.create
			// {cleared_from}); answer the id they are bound to then.
			h := c.Host()
			deadline := time.Now().Add(15 * time.Second)
			for h != nil && time.Now().Before(deadline) {
				if now := h.Session().ID; now != before {
					return jsrt.NewObject("id", now), nil
				}
				select {
				case <-c.Ctx.Done():
					return nil, c.Ctx.Err()
				case <-time.After(20 * time.Millisecond):
				}
			}
			return jsrt.NewObject("skip", "the terminal did not bind a new conversation"), nil
		}},
	}
}
