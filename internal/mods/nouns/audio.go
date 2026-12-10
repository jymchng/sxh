package nouns

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// $.audio: play a clip, speak a text. As in Claude Code, `afplay` and
// `say` play on macOS; a Linux or Windows terminal has no player, so a
// clip resolves unplayed and speech rejects "no speech synthesizer on
// <platform>".
func init() {
	host.RegisterNoun(host.NounFunc{N: "audio", M: []host.Method{
		{Name: "play", Event: host.EventSame, Input: playInput, Call: play, Wrap: signalWrap("play")},
		{Name: "speak", Event: host.EventSame, Input: speakInput, Call: speak, Wrap: signalWrap("speak")},
	}})
}

// signalWrap strips options.signal (an AbortSignal cannot cross) and
// rejects at once when it aborts.
func signalWrap(name string) string {
	return `(call) => function ` + name + `(first, options) {
  const signal = options && options.signal;
  if (signal !== undefined && (signal === null || typeof signal.addEventListener !== 'function')) {
    return Promise.reject(new TypeError('$.audio.` + name + ` options.signal must be an AbortSignal'));
  }
  const rest = options ? Object.assign({}, options) : undefined;
  if (rest) delete rest.signal;
  if (rest && rest.shouldLoop === true && !signal) {
    return Promise.reject(new TypeError('$.audio.play with shouldLoop needs options.signal: the clip repeats until it aborts'));
  }
  if (!signal) return call(first, rest);
  if (signal.aborted) return Promise.reject(signal.reason);
  return new Promise((resolve, reject) => {
    const onAbort = () => reject(signal.reason);
    signal.addEventListener('abort', onAbort, { once: true });
    call(first, rest).then((v) => { signal.removeEventListener('abort', onAbort); resolve(v); }, reject);
  });
}`
}

func playInput(c *host.Call) (host.Value, error) {
	clip, ok := c.Arg(0).(*jsrt.Object)
	if !ok {
		return nil, errors.New("clip must be { asset }, { url } or { base64, mime }")
	}
	n := 0
	for _, k := range []string{"asset", "url", "base64"} {
		if _, has := clip.Get(k); has {
			n++
		}
	}
	if n != 1 {
		return nil, errors.New("clip must carry exactly one of asset, url, base64")
	}
	if a, has := clip.Get("asset"); has {
		s, ok := a.(string)
		if !ok {
			return nil, errors.New("clip.asset must be a string")
		}
		if filepath.IsAbs(s) || strings.HasPrefix(filepath.Clean(s), "..") {
			return nil, errors.New("asset must be a path inside the plugin")
		}
	}
	if b, has := clip.Get("base64"); has {
		if _, ok := b.(string); !ok {
			return nil, errors.New("clip.base64 must be a string")
		}
		if m, _ := clip.Get("mime"); m == nil {
			return nil, errors.New("clip.mime must be a string")
		}
	}
	e := jsrt.NewObject("clip", clip)
	if o, ok := c.Arg(1).(*jsrt.Object); ok {
		if g, has := o.Get("gain"); has {
			f, ok := g.(float64)
			if !ok || f < 0 || f > 1 {
				return nil, errors.New("options.gain must be a number from 0 to 1")
			}
			e.Set("gain", f)
		}
		if l, has := o.Get("shouldLoop"); has {
			if _, ok := l.(bool); !ok {
				return nil, errors.New("options.shouldLoop must be a boolean")
			}
			e.Set("shouldLoop", l)
		}
	}
	return e, nil
}

// play plays a plugin asset with afplay on macOS; elsewhere, and for a
// url or bytes, it resolves unplayed (Claude Code's terminal does the
// same on Linux and Windows).
func play(c *host.Call) (host.Value, error) {
	asset, _ := jsrt.Field(c.Input, "clip")
	a, _ := jsrt.Field(asset, "asset")
	path, ok := a.(string)
	if !ok || runtime.GOOS != "darwin" {
		return jsrt.Undefined{}, nil
	}
	full := filepath.Join(c.Mod.Root, path)
	if _, err := exec.LookPath("afplay"); err != nil {
		return jsrt.Undefined{}, nil
	}
	args := []string{full}
	if g, ok := jsrt.Field(c.Input, "gain"); ok {
		args = append([]string{"-v", fmt.Sprint(g)}, args...)
	}
	if err := exec.CommandContext(c.Ctx, "afplay", args...).Run(); err != nil && c.Ctx.Err() == nil {
		return nil, fmt.Errorf("could not play %s: %v", path, err)
	}
	return jsrt.Undefined{}, nil
}

func speakInput(c *host.Call) (host.Value, error) {
	t, ok := c.Arg(0).(string)
	if !ok {
		return nil, errors.New("takes a text")
	}
	e := jsrt.NewObject("text", t)
	if v, has := jsrt.Field(c.Arg(1), "voice"); has {
		if _, u := v.(jsrt.Undefined); !u {
			s, ok := v.(string)
			if !ok {
				return nil, errors.New("voice must be a string when given")
			}
			e.Set("voice", s)
		}
	}
	return e, nil
}

func speak(c *host.Call) (host.Value, error) {
	if runtime.GOOS != "darwin" {
		return nil, fmt.Errorf("no speech synthesizer on %s", runtime.GOOS)
	}
	if _, err := exec.LookPath("say"); err != nil {
		return nil, fmt.Errorf("no speech synthesizer on %s", runtime.GOOS)
	}
	text := jsrt.StringField(c.Input, "text")
	args := []string{}
	if v := jsrt.StringField(c.Input, "voice"); v != "" {
		args = append(args, "-v", v)
	}
	args = append(args, "--", text)
	ctx, cancel := context.WithCancel(c.Ctx)
	defer cancel()
	if err := exec.CommandContext(ctx, "say", args...).Run(); err != nil {
		return nil, fmt.Errorf("the utterance failed: %v", err)
	}
	return jsrt.NewObject("via", "system"), nil
}
