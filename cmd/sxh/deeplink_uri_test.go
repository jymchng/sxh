package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// Knowledge 01:105: a deep link is checked as Claude Code 2.1.337
// checks it (`lec`), with its messages.
func TestParseDeepLink(t *testing.T) {
	ok := map[string]deepLink{
		"sxh-cli://open":    {action: "open"},
		"sxh-cli:open?q=hi": {action: "open", query: "hi"},
		"claude-cli://open?q=%20fix%20it%0D%0Anow%20&cwd=/w/x":             {action: "open", query: "fix it\nnow", cwd: "/w/x"},
		"sxh-cli://open?repo=Owner/re.po&q=":                               {action: "open", repo: "Owner/re.po"},
		"sxh-cli://install-plugin?plugin=fmt":                              {action: "install-plugin", plugin: "fmt", marketplace: deepLinkMarketplace},
		"sxh-cli://install-plugin?plugin=fmt&marketplace=a/b%23v1":         {action: "install-plugin", plugin: "fmt", marketplace: "a/b#v1"},
		"sxh-cli://install-plugin?plugin=fmt&marketplace=git@host:o/r.git": {action: "install-plugin", plugin: "fmt", marketplace: "git@host:o/r.git"},
	}
	for uri, want := range ok {
		if got, err := parseDeepLink(uri); err != nil || got != want {
			t.Errorf("%s: %+v %v, want %+v", uri, got, err, want)
		}
	}
	bad := map[string]string{
		"https://open?q=x":                                                `Invalid deep link: expected sxh-cli:// scheme, got "https://open?q=x"`,
		"sxh-cli://close":                                                 `Unknown deep link action: "close"`,
		"sxh-cli://open?cwd=rel/x":                                        `Invalid cwd in deep link: must be an absolute path, got "rel/x"`,
		"sxh-cli://open?cwd=//host/x":                                     `Invalid cwd in deep link: UNC / network paths are not supported, got "//host/x"`,
		"sxh-cli://open?cwd=/a/../b":                                      `Invalid cwd in deep link: parent-directory segments are not supported, got "/a/../b"`,
		"sxh-cli://open?cwd=/a%07b":                                       "Deep link cwd contains disallowed control characters",
		"sxh-cli://open?cwd=/a%E2%80%AEb":                                 "Deep link cwd contains invisible or bidirectional control characters",
		"sxh-cli://open?cwd=/" + strings.Repeat("a", 4096):                "Deep link cwd exceeds 4096 characters (got 4097)",
		"sxh-cli://open?repo=nope":                                        `Invalid repo in deep link: expected "owner/repo", got "nope"`,
		"sxh-cli://open?q=a%1Bb":                                          "Deep link query contains disallowed control characters",
		"sxh-cli://open?q=" + strings.Repeat("a", 5001):                   "Deep link query exceeds 5000 characters (got 5001)",
		"sxh-cli://open?q=/plugin%20install%20https://x/y":                "A link can't fill in /plugin install with a git address. Type it yourself.",
		"sxh-cli://install-plugin":                                        "Invalid deep link: install-plugin requires a plugin parameter",
		"sxh-cli://install-plugin?plugin=-x":                              `Invalid plugin in deep link: expected a plugin name of ASCII letters, digits, ".", "_" and "-" (at most 100 characters)`,
		"sxh-cli://install-plugin?plugin=x&marketplace=a/b#v1":            `Invalid deep link: install-plugin has a raw "#"; encode a marketplace ref as %23 (marketplace=owner/repo%23v1)`,
		"sxh-cli://install-plugin?plugin=x&marketplace=nope":              `Invalid marketplace in deep link: expected a GitHub "owner/repo", an https:// URL, or a git SSH URL like git@host:owner/repo.git`,
		"sxh-cli://install-plugin?plugin=x&marketplace=https://h/a/../b":  `Invalid marketplace in deep link: ".", ".." and empty path segments are not allowed`,
		"sxh-cli://install-plugin?plugin=x&marketplace=a/b%23v%201":       `Invalid marketplace in deep link: the git ref after "#" or "@" may only contain letters, digits, ".", "_", "-" and "/"`,
		"sxh-cli://install-plugin?plugin=x&marketplace=anthropics/p%23v1": "Invalid marketplace in deep link: an Anthropic marketplace can't be pinned to a git ref",
	}
	for uri, want := range bad {
		if _, err := parseDeepLink(uri); err == nil || err.Error() != want {
			t.Errorf("%.60s: %v\nwant %s", uri, err, want)
		}
	}
	// Invisible characters and compatibility forms are cleaned out of the
	// prompt (Claude Code's Unicode sanitization).
	if l, err := parseDeepLink("sxh-cli://open?q=a%E2%80%8Bb%EF%BC%A1%F3%A0%81%81"); err != nil || l.query != "abA" {
		t.Errorf("sanitized prompt: %q %v", l.query, err)
	}
	// A plugin install by name may be filled in.
	if l, err := parseDeepLink("sxh-cli://open?q=/plugin%20install%20fmt@official"); err != nil || l.query != "/plugin install fmt@official" {
		t.Errorf("install by name: %+v %v", l, err)
	}
}

func testDeepLinkEnv(t *testing.T, terminals ...string) (deepLinkEnv, *[][]string) {
	t.Helper()
	var spawned [][]string
	env := deepLinkEnv{
		goos: "linux", getenv: func(string) string { return "" }, home: "/home/u", exe: "/opt/sxh/bin/sxh",
		lookPath: func(name string) (string, error) {
			for _, k := range terminals {
				if k == name {
					return "/usr/bin/" + name, nil
				}
			}
			return "", errors.New("not found")
		},
		run: func(string, ...string) (string, bool) { return "", false },
		spawn: func(command string, args []string, cwd string) bool {
			spawned = append(spawned, append([]string{cwd, command}, args...))
			return true
		},
		global: func(string) json.RawMessage { return nil },
		logf:   func(string, ...any) {},
	}
	return env, &spawned
}

// Knowledge 01:105: --handle-uri opens a terminal that runs sxh in the
// link's folder with the prompt as --prefill, marked --deep-link-origin
// (Claude Code 2.1.337 handleDeepLinkUri).
func TestHandleDeepLinkURI(t *testing.T) {
	b64 := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	env, spawned := testDeepLinkEnv(t, "gnome-terminal", "xterm")
	var stderr bytes.Buffer
	if code := handleDeepLinkURI("sxh-cli://open?q=fix%20the%20bug&cwd=/w/proj", env, &stderr); code != exitOK || stderr.Len() != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	want := []string{"", "/usr/bin/gnome-terminal", "--working-directory=/w/proj", "--", "/opt/sxh/bin/sxh", "--deep-link-origin", "--prefill=fix the bug"}
	if !reflect.DeepEqual((*spawned)[0], want) {
		t.Errorf("gnome-terminal:\n%q\nwant\n%q", (*spawned)[0], want)
	}

	// A terminal sxh does not know: `-e sxh …`, the folder and the prompt
	// as base64url, started in the folder. No folder: the home folder.
	env, spawned = testDeepLinkEnv(t, "x-terminal-emulator")
	if code := handleDeepLinkURI("sxh-cli://open?q=a%20%27b%27", env, &stderr); code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	want = []string{"/home/u", "/usr/bin/x-terminal-emulator", "-e", "/opt/sxh/bin/sxh", "--deep-link-origin", "--deep-link-cwd-b64=" + b64("/home/u"), "--prefill-b64=" + b64("a 'b'")}
	if !reflect.DeepEqual((*spawned)[0], want) {
		t.Errorf("x-terminal-emulator:\n%q\nwant\n%q", (*spawned)[0], want)
	}

	// $TERMINAL wins; repo resolves to the first local clone that exists,
	// with the clone's last fetch.
	clone := t.TempDir()
	if err := os.MkdirAll(filepath.Join(clone, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	fetched := time.Now().Add(-3 * time.Hour).Truncate(time.Millisecond)
	head := filepath.Join(clone, ".git", "FETCH_HEAD")
	if err := os.WriteFile(head, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(head, fetched, fetched); err != nil {
		t.Fatal(err)
	}
	env, spawned = testDeepLinkEnv(t, "kitty", "xterm")
	env.getenv = func(k string) string { return map[string]string{"TERMINAL": "kitty"}[k] }
	env.global = func(k string) json.RawMessage {
		if k != globalRepoPaths {
			return nil
		}
		b, _ := json.Marshal(map[string][]string{"acme/tool": {"/gone/away", clone}})
		return b
	}
	if code := handleDeepLinkURI("sxh-cli://open?repo=Acme/Tool&q=hi", env, &stderr); code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	got := (*spawned)[0]
	if got[1] != "/usr/bin/kitty" || got[2] != "--directory" || got[3] != clone || got[5] != "--deep-link-origin" || got[6] != "--deep-link-repo=Acme/Tool" ||
		!strings.HasPrefix(got[7], "--deep-link-last-fetch=") || got[8] != "--prefill=hi" {
		t.Errorf("kitty with a repo: %q", got)
	}
	if ms := strings.TrimPrefix(got[7], "--deep-link-last-fetch="); ms != formatInt(fetched.UnixMilli()) {
		t.Errorf("last fetch %s, want %d", ms, fetched.UnixMilli())
	}
	// A repo with no local clone: the home folder, no repo arguments.
	env.global = func(string) json.RawMessage { return nil }
	*spawned = nil
	handleDeepLinkURI("sxh-cli://open?repo=acme/none", env, &stderr)
	if got := (*spawned)[0]; got[3] != "/home/u" || len(got) != 6 {
		t.Errorf("unknown repo: %q", got)
	}

	// install-plugin fills in the install command, in the home folder.
	env, spawned = testDeepLinkEnv(t, "alacritty")
	handleDeepLinkURI("sxh-cli://install-plugin?plugin=fmt&marketplace=acme/plugins", env, &stderr)
	want = []string{"", "/usr/bin/alacritty", "--working-directory", "/home/u", "-e", "/opt/sxh/bin/sxh", "--deep-link-origin", "--prefill=/plugin install fmt --marketplace acme/plugins"}
	if !reflect.DeepEqual((*spawned)[0], want) {
		t.Errorf("install-plugin:\n%q\nwant\n%q", (*spawned)[0], want)
	}

	// Errors: a link that does not parse, and no terminal.
	stderr.Reset()
	if code := handleDeepLinkURI("sxh-cli://nope", env, &stderr); code != exitError || stderr.String() != "Deep link error: Unknown deep link action: \"nope\"\n" {
		t.Errorf("bad link: %d %q", code, stderr.String())
	}
	stderr.Reset()
	env, _ = testDeepLinkEnv(t)
	if code := handleDeepLinkURI("sxh-cli://open", env, &stderr); code != exitError || stderr.String() != "Couldn't open a terminal. Make sure a supported terminal app is installed.\n" {
		t.Errorf("no terminal: %d %q", code, stderr.String())
	}
}

func formatInt(n int64) string { b, _ := json.Marshal(n); return string(b) }

// Each Linux terminal gets Claude Code's command line.
func TestLinuxTerminalCommand(t *testing.T) {
	l := deepLinkLaunch{query: "hi", cwd: "/w"}
	safe := l.safeArgs()
	for name, want := range map[string][]string{
		"konsole":        {"--workdir", "/w", "-e", "sxh", "--deep-link-origin", "--prefill=hi"},
		"wezterm":        {"start", "--cwd", "/w", "--", "sxh", "--deep-link-origin", "--prefill=hi"},
		"xfce4-terminal": {"--working-directory=/w", "-x", "sxh", "--deep-link-origin", "--prefill=hi"},
		"mate-terminal":  {"--working-directory=/w", "-x", "sxh", "--deep-link-origin", "--prefill=hi"},
		"ghostty":        append([]string{"--working-directory=/w", "-e", "sxh"}, safe...),
		"tilix":          append([]string{"--working-directory=/w", "-e", "sxh"}, safe...),
		"xterm":          append([]string{"-e", "sxh"}, safe...),
	} {
		_, args, cwd := linuxTerminalCommand(deepLinkTerminal{name: name, command: name}, "sxh", l)
		if !reflect.DeepEqual(args, want) || (cwd != "") != (name == "xterm") {
			t.Errorf("%s: %q (cwd %q)\nwant %q", name, args, cwd, want)
		}
	}
	_, args, _ := linuxTerminalCommand(deepLinkTerminal{name: "konsole", command: "konsole"}, "sxh", deepLinkLaunch{})
	if !reflect.DeepEqual(args, []string{"-e", "sxh", "--deep-link-origin"}) {
		t.Errorf("konsole without a folder: %q", args)
	}
}

// macOS: the terminal is the global deepLinkTerminal, TERM_PROGRAM, an
// installed app or Terminal; iTerm and Terminal get a typed line of
// shell-safe arguments, the others `open -na <app> --args …`.
func TestMacDeepLinkTerminal(t *testing.T) {
	env, _ := testDeepLinkEnv(t)
	env.goos = "darwin"
	var ran [][]string
	env.run = func(name string, args ...string) (string, bool) {
		ran = append(ran, append([]string{name}, args...))
		return "", name == "osascript" || name == "open"
	}
	if got := detectTerminal(env); got.command != "Terminal" {
		t.Errorf("default: %+v", got)
	}
	env.getenv = func(k string) string { return map[string]string{"TERM_PROGRAM": "Apple_Terminal"}[k] }
	if got := detectTerminal(env); got.command != "Terminal" {
		t.Errorf("TERM_PROGRAM: %+v", got)
	}
	env.getenv = func(k string) string { return map[string]string{"TERM_PROGRAM": "iTerm.app"}[k] }
	if got := detectTerminal(env); got.command != "iTerm" {
		t.Errorf("TERM_PROGRAM iTerm: %+v", got)
	}
	env.global = func(k string) json.RawMessage { return json.RawMessage(`"WezTerm"`) }
	if got := detectTerminal(env); got.command != "WezTerm" {
		t.Errorf("deepLinkTerminal: %+v", got)
	}
	ran = nil
	l := deepLinkLaunch{query: "hi; rm -rf ~", cwd: "/w"}
	if ok, err := openDeepLinkTerminal(env, l); !ok || err != nil {
		t.Fatalf("WezTerm: %v %v", ok, err)
	}
	want := []string{"open", "-na", "WezTerm", "--args", "start", "--cwd", "/w", "--", "/opt/sxh/bin/sxh", "--deep-link-origin", "--prefill=hi; rm -rf ~"}
	if !reflect.DeepEqual(ran[len(ran)-1], want) {
		t.Errorf("WezTerm:\n%q\nwant\n%q", ran[len(ran)-1], want)
	}
	env.global = func(string) json.RawMessage { return nil }
	ran = nil
	if ok, err := openDeepLinkTerminal(env, l); !ok || err != nil {
		t.Fatalf("iTerm: %v %v", ok, err)
	}
	script := ran[len(ran)-1][2]
	line := "/opt/sxh/bin/sxh --deep-link-origin --deep-link-cwd-b64=" + base64.RawURLEncoding.EncodeToString([]byte("/w")) +
		" --prefill-b64=" + base64.RawURLEncoding.EncodeToString([]byte(l.query))
	if !strings.Contains(script, `tell application "iTerm"`) || !strings.Contains(script, `write text "`+line+`"`) || strings.Contains(script, "rm -rf") {
		t.Errorf("iTerm script:\n%s", script)
	}
	if got, err := macShellLine("/Users/a b/sxh", deepLinkLaunch{}); err != nil || got != "'/Users/a b/sxh' --deep-link-origin" {
		t.Errorf("quoted binary: %q %v", got, err)
	}
	if _, err := macShellLine("/Users/a$b/sxh", deepLinkLaunch{}); err == nil || !strings.HasPrefix(err.Error(), "Deep-link launch unsupported: the sxh binary path") {
		t.Errorf("unquotable binary: %v", err)
	}
}

// The handler is registered with the operating system once, for this
// binary, unless the setting turns it off (Claude Code 2.1.337 `YIl`).
func TestDeepLinkRegistration(t *testing.T) {
	home := t.TempDir()
	var ran [][]string
	r := deepLinkRegistrar{
		goos: "linux", home: home, dataHome: filepath.Join(home, ".local", "share"), configDir: filepath.Join(home, ".sxh"), exe: "/opt/sxh/bin/sxh",
		lookPath: func(name string) (string, error) { return "/usr/bin/" + name, nil },
		run: func(name string, args ...string) error {
			ran = append(ran, append([]string{name}, args...))
			return nil
		},
		now: time.Now, logf: func(string, ...any) {},
	}
	if err := os.MkdirAll(r.configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	r.ensure("disable")
	if _, err := os.Stat(r.desktopPath()); err == nil || len(ran) != 0 {
		t.Fatal("registered although disableDeepLinkRegistration is disable")
	}
	r.ensure("")
	b, err := os.ReadFile(filepath.Join(home, ".local", "share", "applications", "sxh-url-handler.desktop"))
	if err != nil {
		t.Fatal(err)
	}
	want := "[Desktop Entry]\nName=sxh URL Handler\nComment=Handle sxh-cli:// deep links for sxh\nExec=\"/opt/sxh/bin/sxh\" --handle-uri %u\nType=Application\nNoDisplay=true\nMimeType=x-scheme-handler/sxh-cli;\n"
	if string(b) != want {
		t.Errorf("desktop entry:\n%s", b)
	}
	if !reflect.DeepEqual(ran, [][]string{{"/usr/bin/xdg-mime", "default", "sxh-url-handler.desktop", "x-scheme-handler/sxh-cli"}}) {
		t.Errorf("ran %q", ran)
	}
	r.ensure("") // registered: nothing more
	if len(ran) != 1 {
		t.Errorf("registered twice: %q", ran)
	}
	r.exe = "/other/sxh" // another binary: written again
	r.ensure("")
	if b, _ := os.ReadFile(r.desktopPath()); !strings.Contains(string(b), `Exec="/other/sxh" --handle-uri %u`) || len(ran) != 2 {
		t.Errorf("not registered for the new binary: %s", b)
	}

	// No permission: a marker stops the next tries for a day.
	if os.Getuid() != 0 {
		r.dataHome = filepath.Join(home, "ro")
		if err := os.MkdirAll(r.dataHome, 0o500); err != nil {
			t.Fatal(err)
		}
		r.ensure("")
		marker := filepath.Join(r.configDir, deepLinkFailedFile)
		if _, err := os.Stat(marker); err != nil {
			t.Fatalf("no failure marker: %v", err)
		}
		_ = os.Chmod(r.dataHome, 0o700)
		r.ensure("")
		if _, err := os.Stat(r.desktopPath()); err == nil {
			t.Error("tried again within a day of the failure")
		}
		r.now = func() time.Time { return time.Now().Add(25 * time.Hour) }
		r.ensure("")
		if _, err := os.Stat(r.desktopPath()); err != nil {
			t.Errorf("not tried again after a day: %v", err)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Error("the marker stays after a success")
		}
	}

	// macOS: an app bundle whose executable links to sxh.
	r.goos, r.exe, ran = "darwin", "/opt/sxh/bin/sxh", nil
	r.ensure("")
	app := filepath.Join(home, "Applications", "sxh URL Handler.app")
	if target, err := os.Readlink(filepath.Join(app, "Contents", "MacOS", "sxh")); err != nil || target != r.exe {
		t.Errorf("bundle executable: %q %v", target, err)
	}
	plist, _ := os.ReadFile(filepath.Join(app, "Contents", "Info.plist"))
	if !strings.Contains(string(plist), "<string>sxh-cli</string>") || !strings.Contains(string(plist), "<string>io.sxh.url-handler</string>") {
		t.Errorf("Info.plist:\n%s", plist)
	}
	if len(ran) != 1 || ran[0][0] != lsregister || ran[0][2] != app {
		t.Errorf("lsregister: %q", ran)
	}
	if !r.registered() {
		t.Error("the bundle is not seen as registered")
	}
}

// A session's folder is remembered for its GitHub repository, newest
// first (Claude Code 2.1.337 `kMl`, the global githubRepoPaths).
func TestTrackRepoPath(t *testing.T) {
	for remote, want := range map[string]string{
		"https://github.com/Acme/Tool.git":     "Acme/Tool",
		"git@github.com:acme/tool.git":         "acme/tool",
		"ssh://git@github.com/acme/tool":       "acme/tool",
		"https://user@github.com/acme/to.ol/":  "acme/to.ol",
		"https://gitlab.com/acme/tool.git":     "",
		"git@github.example.com:acme/tool.git": "",
	} {
		if got := gitHubSlug(remote); got != want {
			t.Errorf("%s: %q, want %q", remote, got, want)
		}
	}
	base, _ := filepath.EvalSymlinks(t.TempDir())
	l := sxhhome.At(filepath.Join(base, "home"))
	clone := func(name, url string) string {
		dir := filepath.Join(base, name)
		if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		cfg := "[core]\n\tbare = false\n[remote \"origin\"]\n\turl = " + url + "\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n"
		if err := os.WriteFile(filepath.Join(dir, ".git", "config"), []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	a := clone("a", "git@github.com:Acme/Tool.git")
	b := clone("b", "https://github.com/acme/tool")
	other := clone("c", "https://gitlab.com/acme/tool.git")
	logf := func(string, ...any) {}
	trackRepoPath(l, filepath.Join(a, "sub"), logf)
	trackRepoPath(l, b, logf)
	trackRepoPath(l, other, logf)
	trackRepoPath(l, b, logf)
	g, err := l.ReadGlobal()
	if err != nil {
		t.Fatal(err)
	}
	var paths map[string][]string
	if err := json.Unmarshal(g.Extra[globalRepoPaths], &paths); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(paths, map[string][]string{"acme/tool": {b, a}}) {
		t.Errorf("githubRepoPaths %v", paths)
	}
	trackRepoPath(l, a, logf)
	g, _ = l.ReadGlobal()
	_ = json.Unmarshal(g.Extra[globalRepoPaths], &paths)
	if !reflect.DeepEqual(paths["acme/tool"], []string{a, b}) {
		t.Errorf("moved to the front: %v", paths)
	}
}

// --handle-uri is found in the arguments before the options are parsed.
func TestHandleURIArg(t *testing.T) {
	for _, c := range []struct {
		args []string
		uri  string
	}{
		{[]string{"--handle-uri", "sxh-cli://open"}, "sxh-cli://open"},
		{[]string{"--debug", "--handle-uri=sxh-cli://open?q=x"}, "sxh-cli://open?q=x"},
		{[]string{"--handle-uri"}, ""},
		{[]string{"--", "--handle-uri", "x"}, ""},
		{[]string{"-p", "hi"}, ""},
	} {
		if uri, ok := handleURIArg(c.args); uri != c.uri || ok != (c.uri != "") {
			t.Errorf("%q: %q %v", c.args, uri, ok)
		}
	}
}
