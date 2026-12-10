package render

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/modjs"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// Client surface modules run on the drawing side (the TUI), with no `$`.
// The daemon bundles each one a drawing names (TypeScript and TSX
// stripped, imports inlined) and ships the plain JavaScript once per
// content digest as mods.client_module; the element carries the digest
// as "code_digest".

// shipClients bundles and sends the Client modules of a drawing.
func (s *Session) shipClients(h *host.Host, tree any) {
	walkClients(tree, func(el map[string]any) {
		props, _ := el["props"].(map[string]any)
		mod, _ := props["module"].(string)
		if mod == "" {
			return
		}
		plugin, _ := el["plugin"].(string)
		root := ""
		if plugin != "" {
			if m := h.Mod(plugin); m != nil {
				root = m.Info().Root
			}
		}
		if root == "" {
			for _, m := range h.Mods() {
				r := m.Info().Root
				if _, err := os.Stat(filepath.Join(r, mod)); err == nil {
					root, plugin = r, m.Info().Name
					el["plugin"] = plugin
					break
				}
			}
		}
		if root == "" {
			return
		}
		full := filepath.Clean(filepath.Join(root, mod))
		if !strings.HasPrefix(full, filepath.Clean(root)+string(filepath.Separator)) {
			s.debug(plugin + ": Client " + mod + ": the module is outside the plugin folder")
			return
		}
		b, err := modjs.Build(modjs.Options{Root: root, Entry: full})
		if err != nil {
			s.debug(plugin + ": Client " + mod + ": " + err.Error())
			el["fault"] = err.Error()
			return
		}
		el["code_digest"] = b.Digest
		key := plugin + "\x00" + mod + "\x00" + b.Digest
		s.mu.Lock()
		if s.shipped == nil {
			s.shipped = map[string]bool{}
		}
		sent := s.shipped[key]
		s.shipped[key] = true
		s.mu.Unlock()
		if !sent {
			s.ephemeral(event.ModsClientModule, map[string]any{"plugin": plugin, "module": mod, "code_digest": b.Digest, "code": b.Code})
		}
	})
}

func walkClients(n any, fn func(map[string]any)) {
	el, ok := n.(map[string]any)
	if !ok {
		return
	}
	if el["type"] == "Client" {
		fn(el)
	}
	if kids, ok := el["children"].([]any); ok {
		for _, k := range kids {
			walkClients(k, fn)
		}
	}
}

// ClientModule answers a Client module's code again (a client that
// attached after it was shipped): mods.render callers may ask with
// fresh, or read it here.
func (s *Session) ClientModule(plugin, module string) (code, digest string, err error) {
	h := s.Host()
	if h == nil {
		return "", "", os.ErrNotExist
	}
	m := h.Mod(plugin)
	if m == nil {
		return "", "", os.ErrNotExist
	}
	b, err := modjs.Build(modjs.Options{Root: m.Info().Root, Entry: filepath.Join(m.Info().Root, module)})
	if err != nil {
		return "", "", err
	}
	return b.Code, b.Digest, nil
}
