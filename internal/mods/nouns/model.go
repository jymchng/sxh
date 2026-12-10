package nouns

import (
	"context"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// completeRequest reads $.model.complete's request.
func completeRequest(v host.Value) (events.CompleteRequest, error) {
	r := events.CompleteRequest{Model: jsrt.StringField(v, "model"), Effort: jsrt.StringField(v, "effort")}
	if n, ok := field(v, "maxTokens").(float64); ok {
		r.MaxTokens = int(n)
	}
	r.System = blocksText(field(v, "system"))
	switch p := field(v, "prompt").(type) {
	case string:
		r.Prompt = p
	case []any:
		if len(p) > 0 && jsrt.StringField(p[0], "role") != "" {
			for _, m := range p {
				r.Messages = append(r.Messages, events.Message{Role: jsrt.StringField(m, "role"), Text: blocksText(field(m, "content"))})
			}
		} else {
			r.Prompt = blocksText(p)
		}
	}
	if from, ok := field(v, "from").(*jsrt.Object); ok {
		r.Fork, r.FromAgentID = true, jsrt.StringField(from, "agentId")
	}
	if r.Prompt == "" && len(r.Messages) == 0 {
		return r, fmt.Errorf("takes { model, prompt }")
	}
	return r, nil
}

// blocksText joins a string or text blocks.
func blocksText(v host.Value) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var b strings.Builder
		for _, blk := range x {
			if s, ok := blk.(string); ok {
				b.WriteString(s)
			} else if jsrt.StringField(blk, "type") == "text" || jsrt.StringField(blk, "text") != "" {
				b.WriteString(jsrt.StringField(blk, "text"))
			}
		}
		return b.String()
	}
	return ""
}

func completeValue(r events.CompleteResult) host.Value {
	if !r.Answered {
		o := jsrt.NewObject("isAnswered", false, "reason", r.Reason)
		if r.Reason == "api-error" {
			var st any
			if r.Status > 0 {
				st = float64(r.Status)
			}
			o.Set("status", st)
			o.Set("message", r.Message)
		}
		return o
	}
	u := jsrt.NewObject("input_tokens", float64(r.Usage.Input), "output_tokens", float64(r.Usage.Output),
		"cache_read_input_tokens", float64(r.Usage.CacheRead), "cache_creation_input_tokens", float64(r.Usage.CacheWrite))
	o := jsrt.NewObject("isAnswered", true, "text", r.Text, "usage", u)
	if r.Model != "" {
		o.Set("model", r.Model)
	}
	return o
}

func complete(c *host.Call, req events.CompleteRequest) (host.Value, error) {
	b, err := backend(c)
	if err != nil {
		return nil, err
	}
	r, err := b.ModsComplete(c.Ctx, c.Session.ID, req, nil)
	if err != nil {
		return nil, err
	}
	return completeValue(r), nil
}

const classifyPrompt = "Classify the text below into exactly one of these labels: %s.\nAnswer with the label only, nothing else.\n\n<text>\n%s\n</text>"

func init() {
	host.RegisterNoun(host.NounFunc{N: "model", M: []host.Method{
		{Name: "complete", Event: host.EventSame, Call: func(c *host.Call) (host.Value, error) {
			req, err := completeRequest(c.Input)
			if err != nil {
				return nil, err
			}
			return complete(c, req)
		}},
		{Name: "fork", Event: host.EventSame, Call: func(c *host.Call) (host.Value, error) {
			p := jsrt.StringField(c.Input, "prompt")
			if p == "" {
				return nil, fmt.Errorf("takes { prompt, effort? }")
			}
			return complete(c, events.CompleteRequest{Prompt: p, Effort: jsrt.StringField(c.Input, "effort"), Fork: true})
		}},
		{Name: "classify", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			text, ok := arg(c, 0).(string)
			labels, lok := arg(c, 1).([]any)
			if !ok || !lok || len(labels) == 0 {
				return nil, fmt.Errorf("takes (text, labels)")
			}
			e := jsrt.NewObject("text", text, "labels", labels)
			if m := jsrt.StringField(arg(c, 2), "model"); m != "" {
				e.Set("model", m)
			}
			return e, nil
		}, Call: func(c *host.Call) (host.Value, error) {
			labels, _ := field(c.Input, "labels").([]any)
			var names []string
			for _, l := range labels {
				if s, ok := l.(string); ok {
					names = append(names, s)
				}
			}
			b, err := backend(c)
			if err != nil {
				return nil, err
			}
			r, err := b.ModsComplete(c.Ctx, c.Session.ID, events.CompleteRequest{Model: jsrt.StringField(c.Input, "model"), MaxTokens: 64,
				Prompt: fmt.Sprintf(classifyPrompt, strings.Join(names, ", "), jsrt.StringField(c.Input, "text"))}, nil)
			if err != nil || !r.Answered {
				return jsrt.Undefined{}, err
			}
			got := strings.ToLower(strings.Trim(strings.TrimSpace(r.Text), "\"'`."))
			for _, n := range names {
				if strings.ToLower(n) == got {
					return n, nil
				}
			}
			for _, n := range names {
				if strings.Contains(got, strings.ToLower(n)) {
					return n, nil
				}
			}
			return jsrt.Undefined{}, nil
		}},
		{Name: "stream", Kind: host.StreamMethod, Wrap: streamWrap, Stream: func(c *host.Call) (host.Stream, error) {
			req, err := completeRequest(c.Arg(0))
			if err != nil {
				return nil, err
			}
			b, err := backend(c)
			if err != nil {
				return nil, err
			}
			ch := make(chan host.Value, 64)
			var res events.CompleteResult
			var rerr error
			ctx, cancel := context.WithCancel(c.Ctx)
			done := make(chan struct{})
			go func() {
				defer close(done)
				defer close(ch)
				res, rerr = b.ModsComplete(ctx, c.Session.ID, req, func(t string) {
					select {
					case ch <- jsrt.NewObject("text", t):
					case <-ctx.Done():
					}
				})
			}()
			return &host.ChanStream{C: ch, Stop: cancel, Result: func() (host.Value, error) {
				<-done
				cancel()
				if rerr != nil {
					return nil, rerr
				}
				return completeValue(res), nil
			}}, nil
		}},
	}})
}
