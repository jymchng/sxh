package plugins

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// MCPB bundles (Claude Code 2.1.351, capture
// cc-2.1.351/r2-gaps-b/mcpb-plugin-no-args.txt): a plugin's mcpServers
// (or an entry of its array) may name a .mcpb or .dxt archive, by a
// path inside the plugin or an https URL. The archive is unpacked once
// per content in <plugins folder>/mcpb/<sha256[:20]> (or the folder
// CLAUDE_CODE_PLUGIN_MCPB_DIR names), and its manifest.json's
// server.mcp_config is the server, named by the manifest's name.

const (
	mcpbMaxArchive  = 512 << 20  // bytes downloaded or read
	mcpbMaxUnpacked = 1024 << 20 // bytes unpacked
	mcpbMaxFiles    = 20000
)

// IsMCPBRef reports whether an mcpServers string names an MCPB archive.
func IsMCPBRef(s string) bool {
	l := strings.ToLower(s)
	if i := strings.IndexAny(l, "?#"); i >= 0 && isURL(l) {
		l = l[:i]
	}
	return strings.HasSuffix(l, ".mcpb") || strings.HasSuffix(l, ".dxt")
}

func isURL(s string) bool {
	return strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")
}

// MCPBDir is the folder bundles are unpacked in.
func MCPBDir() string {
	if v, _ := envx.Lookup("CLAUDE_CODE_PLUGIN_MCPB_DIR"); strings.TrimSpace(v) != "" {
		if abs, err := filepath.Abs(strings.TrimSpace(v)); err == nil {
			return abs
		}
	}
	if d := UserPluginsDir(sxhhome.Dir()); d != "" {
		return filepath.Join(d, "mcpb")
	}
	return filepath.Join(os.TempDir(), "sxh-mcpb")
}

// mcpbMeta is <key>.metadata.json beside the unpacked folders: what a
// source was unpacked to, so an unchanged file is not read again and a
// URL is not fetched again.
type mcpbMeta struct {
	Source         string   `json:"source"`
	ContentHash    string   `json:"contentHash"`
	ExtractedPath  string   `json:"extractedPath"`
	CachedAt       string   `json:"cachedAt"`
	LastChecked    string   `json:"lastChecked"`
	SourceIdentity string   `json:"sourceIdentity,omitempty"`
	PluginIDs      []string `json:"pluginIds"`
}

// loadMCPB unpacks (or finds unpacked) the bundle a plugin names and
// reads its manifest.
func loadMCPB(pluginDir, pluginID, source string) (*mcp.Bundle, error) {
	if strings.TrimSpace(source) != source || strings.ContainsAny(source, "\t\r\n") {
		return nil, fmt.Errorf("MCPB path or URL has a blank character at its start or end, or a tab or line break. Some are invisible: the plugin's author should retype it.")
	}
	root := MCPBDir()
	sum := sha256.Sum256([]byte(pluginDir + "\x00" + source))
	metaPath := filepath.Join(root, hex.EncodeToString(sum[:8])+".metadata.json")
	var meta mcpbMeta
	if b, err := os.ReadFile(metaPath); err == nil {
		_ = json.Unmarshal(b, &meta)
	}

	var data []byte
	identity := ""
	if isURL(source) {
		if !strings.HasPrefix(source, "https://") {
			return nil, fmt.Errorf("Couldn't download MCPB from %s: only https URLs are fetched", source)
		}
		if meta.ExtractedPath != "" && bundleReady(meta.ExtractedPath) {
			return readBundle(source, meta.ExtractedPath)
		}
		b, err := downloadMCPB(source)
		if err != nil {
			return nil, fmt.Errorf("Failed to download MCPB from %s: %v", source, err)
		}
		data = b
	} else {
		abs, err := confine(pluginDir, source)
		if err != nil {
			return nil, err
		}
		st, err := os.Stat(abs)
		if err != nil {
			return nil, fmt.Errorf("MCPB file not found: %s", source)
		}
		if st.Size() > mcpbMaxArchive {
			return nil, fmt.Errorf("Couldn't unpack MCPB %s: it is larger than %d MB", source, mcpbMaxArchive>>20)
		}
		identity = fmt.Sprintf("%d:%d", st.Size(), st.ModTime().UnixNano())
		if meta.SourceIdentity == identity && meta.ExtractedPath != "" && bundleReady(meta.ExtractedPath) {
			return readBundle(source, meta.ExtractedPath)
		}
		if data, err = os.ReadFile(abs); err != nil {
			return nil, fmt.Errorf("MCPB local file read failed: %v", err)
		}
	}
	h := sha256.Sum256(data)
	hash := hex.EncodeToString(h[:])
	dest := filepath.Join(root, hash[:20])
	if !bundleReady(dest) {
		if err := unpackMCPB(root, dest, data); err != nil {
			return nil, fmt.Errorf("Failed to extract MCPB %s: %v", source, err)
		}
	}
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	meta = mcpbMeta{Source: source, ContentHash: hash, ExtractedPath: dest, CachedAt: now, LastChecked: now, SourceIdentity: identity, PluginIDs: []string{pluginID}}
	if b, err := json.MarshalIndent(meta, "", "  "); err == nil {
		_ = sxhhome.WriteFileAtomic(metaPath, b, 0o644)
	}
	return readBundle(source, dest)
}

func bundleReady(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, "manifest.json"))
	return err == nil && st.Mode().IsRegular()
}

func readBundle(source, dir string) (*mcp.Bundle, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, fmt.Errorf("No manifest.json found in MCPB file: %s", source)
	}
	return mcp.NewBundle(source, dir, raw)
}

func downloadMCPB(url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, mcpbMaxArchive+1))
	if err != nil {
		return nil, err
	}
	if len(b) > mcpbMaxArchive {
		return nil, fmt.Errorf("it is larger than %d MB", mcpbMaxArchive>>20)
	}
	return b, nil
}

// unpackMCPB unpacks an archive into dest through a temporary folder
// beside it. Entries that leave the folder, links and devices are
// refused; the owner's execute bits are kept.
func unpackMCPB(root, dest string, data []byte) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("invalid zip data: %v", err)
	}
	if len(zr.File) > mcpbMaxFiles {
		return fmt.Errorf("MCPB zip entry validation failed: more than %d files", mcpbMaxFiles)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	tmp := filepath.Join(root, "t-"+hex.EncodeToString(rnd[:]))
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	var total int64
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		clean := path.Clean(name)
		if path.IsAbs(name) || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(name, "\x00") || filepath.VolumeName(name) != "" {
			return fmt.Errorf("MCPB zip entry validation failed: %q leaves the folder", f.Name)
		}
		mode := f.Mode()
		target := filepath.Join(tmp, filepath.FromSlash(clean))
		if mode.IsDir() || strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if !mode.IsRegular() {
			continue // links, devices: not unpacked
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		perm := os.FileMode(0o644)
		if mode.Perm()&0o100 != 0 {
			perm = 0o755
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
		if err != nil {
			rc.Close()
			return err
		}
		n, err := io.Copy(out, io.LimitReader(rc, mcpbMaxUnpacked-total+1))
		rc.Close()
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		if total += n; total > mcpbMaxUnpacked {
			return fmt.Errorf("MCPB zip entry validation failed: more than %d MB unpacked", mcpbMaxUnpacked>>20)
		}
	}
	if !bundleReady(tmp) {
		return fmt.Errorf("No manifest.json found in MCPB file")
	}
	if err := os.Rename(tmp, dest); err != nil {
		if bundleReady(dest) {
			return nil // unpacked by another load meanwhile
		}
		return err
	}
	return nil
}

// BundleProblem is a bundle server left out of a plugin's set.
type BundleProblem struct{ Path, Message string }

// ResolveBundles is a plugin's MCP servers with the saved option values
// filled in (settings pluginConfigs and the plugin secrets, as Claude
// Code 2.1.351 keeps them): each MCPB server's definition is generated
// from its user_config values, and ${user_config.KEY} in another server
// is replaced by the plugin's userConfig value. An MCPB server whose
// required option has no value, or a server that names an option
// without one, is left out with a problem.
func ResolveBundles(p *Plugin, pluginConfigs map[string]any) ([]mcp.ServerConfig, []BundleProblem) {
	return ResolveServers(p, pluginConfigs, nil)
}

// ResolveServers is ResolveBundles with the plugin secrets given (nil:
// StoredSecrets, read only when a server needs them).
func ResolveServers(p *Plugin, pluginConfigs map[string]any, secrets map[string]map[string]string) ([]mcp.ServerConfig, []BundleProblem) {
	out := make([]mcp.ServerConfig, 0, len(p.MCPServers))
	var probs []BundleProblem
	sec := func() map[string]map[string]string {
		if secrets == nil {
			secrets = StoredSecrets()
		}
		return secrets
	}
	var own map[string]any
	for _, s := range p.MCPServers {
		if s.Bundle != nil {
			values := BundleOptions(pluginConfigs, p, s.Bundle.Server)
			if hasSensitive(s.Bundle) {
				merged := map[string]any{}
				for k, v := range values {
					merged[k] = v
				}
				for k, v := range sec()[ServerSecretsKey(OptionID(p), s.Bundle.Server)] {
					merged[k] = v
				}
				values = merged
			}
			srv, missing := s.Bundle.Config(values)
			if len(missing) > 0 {
				probs = append(probs, BundleProblem{s.Source, fmt.Sprintf("MCPB %s requires user configuration; MCP server %q not started. Configure via: /plugin → Installed → %s → Configure", s.Bundle.Source, s.Bundle.Server, p.Name)})
				continue
			}
			s.MCPServer, s.Unexpanded = srv, srv
		} else if usesUserConfig(s.MCPServer) {
			if own == nil {
				own = SavedOptions(p, pluginConfigs, sec())
			}
			unset := map[string]bool{}
			s.MCPServer = substServer(s.MCPServer, own, unset)
			if len(unset) > 0 {
				probs = append(probs, BundleProblem{s.Source, UnsetOptionMessage(firstUnset(PluginOptionSchema(p), unset))})
				continue
			}
			kept := s.Missing[:0:0]
			for _, m := range s.Missing {
				if !strings.HasPrefix(m, "user_config.") {
					kept = append(kept, m)
				}
			}
			s.Missing = kept
		}
		out = append(out, s)
	}
	return out, probs
}

func hasSensitive(b *mcp.Bundle) bool {
	for _, f := range b.Fields {
		if f.Sensitive {
			return true
		}
	}
	return false
}

// usesUserConfig reports a ${user_config.KEY} reference in a server's
// command, args, env, url, headers or cwd.
func usesUserConfig(s config.MCPServer) bool {
	b, _ := json.Marshal(s)
	return userConfigRefRE.Match(b)
}

// substServer replaces ${user_config.KEY} in a server's definition.
func substServer(s config.MCPServer, values map[string]any, unset map[string]bool) config.MCPServer {
	f := func(v string) string { return substUserConfig(v, values, unset) }
	s.Command, s.URL, s.Cwd = f(s.Command), f(s.URL), f(s.Cwd)
	if s.Args != nil {
		args := make([]string, len(s.Args))
		for i, a := range s.Args {
			args[i] = f(a)
		}
		s.Args = args
	}
	sub := func(m map[string]string) map[string]string {
		if m == nil {
			return nil
		}
		out := make(map[string]string, len(m))
		for k, v := range m {
			out[k] = f(v)
		}
		return out
	}
	s.Env, s.Headers = sub(s.Env), sub(s.Headers)
	return s
}

// BundleOptions are the saved option values of a plugin's MCPB server:
// settings pluginConfigs["<plugin id>"].mcpServers["<server>"] (a
// --plugin-dir or folder plugin's id is <name>@inline), or under the
// plugin's bare name.
func BundleOptions(all map[string]any, p *Plugin, server string) map[string]any {
	ids := []string{p.ID(), p.Name}
	if p.Marketplace == "" {
		ids = []string{p.Name + "@" + InlineMarketplace, p.Name}
	}
	for _, id := range ids {
		c, _ := all[id].(map[string]any)
		servers, _ := c["mcpServers"].(map[string]any)
		if v, ok := servers[server].(map[string]any); ok {
			return v
		}
	}
	return nil
}
