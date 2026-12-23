package term

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestProbeHyperlinksAndProgress(t *testing.T) {
	cases := []struct {
		env        map[string]string
		links, pct bool
	}{
		{map[string]string{"TERM": "xterm-256color"}, false, false},
		{map[string]string{"TERM": "xterm-kitty"}, true, false},
		{map[string]string{"TERM_PROGRAM": "iTerm.app"}, true, false},
		{map[string]string{"TERM_PROGRAM": "ghostty"}, true, true},
		{map[string]string{"WT_SESSION": "x"}, true, true},
		{map[string]string{"VTE_VERSION": "7600"}, true, false},
		{map[string]string{"VTE_VERSION": "4200"}, false, false},
		{map[string]string{"TERM_PROGRAM": "iTerm.app", "SXH_TUI_HYPERLINKS": "0", "SXH_TUI_PROGRESS": "1"}, false, true},
		{map[string]string{"SXH_TUI_HYPERLINKS": "on", "WT_SESSION": "1", "SXH_TUI_PROGRESS": "off"}, true, false},
	}
	for i, c := range cases {
		if got := ProbeHyperlinks(MapEnv(c.env)); got != c.links {
			t.Errorf("%d %v: hyperlinks = %v, want %v", i, c.env, got, c.links)
		}
		if got := ProbeProgress(MapEnv(c.env)); got != c.pct {
			t.Errorf("%d %v: progress = %v, want %v", i, c.env, got, c.pct)
		}
	}
}

func TestProbeMouseClicksOptOut(t *testing.T) {
	c := Probe(MapEnv(map[string]string{"TERM": "xterm"}), true, false)
	if !c.Mouse || !c.MouseClicks {
		t.Fatalf("defaults: mouse=%v clicks=%v", c.Mouse, c.MouseClicks)
	}
	c = Probe(MapEnv(map[string]string{"TERM": "xterm", "SXH_TUI_DISABLE_MOUSE_CLICKS": "1"}), true, false)
	if !c.Mouse || c.MouseClicks {
		t.Fatalf("clicks opt-out: mouse=%v clicks=%v", c.Mouse, c.MouseClicks)
	}
	c = Probe(MapEnv(map[string]string{"TERM": "xterm", "SXH_TUI_DISABLE_MOUSE": "1"}), true, false)
	if c.Mouse || c.MouseClicks {
		t.Fatalf("mouse opt-out: mouse=%v clicks=%v", c.Mouse, c.MouseClicks)
	}
}

// fakeTools replaces the clipboard command runner for one test.
func fakeTools(t *testing.T, have map[string]bool, fail map[string]bool) *[]string {
	t.Helper()
	var ran []string
	oldLook, oldCmd := LookPath, CopyCommand
	LookPath = func(name string) (string, error) {
		if have[name] {
			return "/usr/bin/" + name, nil
		}
		return "", errors.New("not found")
	}
	CopyCommand = func(_ context.Context, argv []string, s string) error {
		ran = append(ran, strings.Join(argv, " ")+"<-"+s)
		if fail[argv[0]] {
			return errors.New("failed")
		}
		return nil
	}
	t.Cleanup(func() { LookPath, CopyCommand = oldLook, oldCmd })
	return &ran
}

func TestClipboardChain(t *testing.T) {
	// Native first, tmux only inside tmux, nothing native over SSH.
	chain := func(env map[string]string) string {
		var out []string
		for _, c := range ClipboardChain(MapEnv(env)) {
			out = append(out, c[0])
		}
		return strings.Join(out, ",")
	}
	if got := chain(map[string]string{"WAYLAND_DISPLAY": "w", "DISPLAY": ":0", "TMUX": "/t"}); got != "wl-copy,xclip,xsel,pbcopy,tmux" {
		t.Errorf("desktop+tmux chain = %q", got)
	}
	if got := chain(map[string]string{}); got != "pbcopy" {
		t.Errorf("bare chain = %q", got)
	}
	if got := chain(map[string]string{"SSH_TTY": "/dev/pts/1", "DISPLAY": ":0"}); got != "" {
		t.Errorf("ssh chain = %q (native tools would copy on the remote host)", got)
	}
	if got := chain(map[string]string{"SSH_TTY": "/dev/pts/1", "TMUX": "/t"}); got != "tmux" {
		t.Errorf("ssh+tmux chain = %q", got)
	}
}

func TestCopyFallsThroughToOSC52(t *testing.T) {
	ran := fakeTools(t, map[string]bool{"xclip": true, "tmux": true}, map[string]bool{"xclip": true})
	m, err := Copy(MapEnv(map[string]string{"DISPLAY": ":0", "TMUX": "/t"}), "hi")
	if err != nil || m != CopyTmux {
		t.Fatalf("copy = %v, %v; want tmux after xclip failed", m, err)
	}
	if len(*ran) != 2 || !strings.HasPrefix((*ran)[1], "tmux load-buffer -w -<-hi") {
		t.Fatalf("ran %q", *ran)
	}
	ran = fakeTools(t, map[string]bool{"wl-copy": true}, nil)
	if m, err := Copy(MapEnv(map[string]string{"WAYLAND_DISPLAY": "w"}), "x"); err != nil || m != CopyNativeTool {
		t.Fatalf("wayland copy = %v, %v", m, err)
	}
	// The arguments of Claude Code 2.1.354 (D354-102), clipboard first;
	// a failing primary selection does not fail the copy.
	for _, c := range []struct{ env, tool, want string }{
		{"WAYLAND_DISPLAY", "wl-copy", "wl-copy --type text/plain<-x|wl-copy --primary --type text/plain<-x"},
		{"DISPLAY", "xclip", "xclip -selection clipboard<-x|xclip -selection primary<-x"},
		{"DISPLAY", "xsel", "xsel --clipboard --input<-x|xsel --primary --input<-x"},
	} {
		ran = fakeTools(t, map[string]bool{c.tool: true}, nil)
		fake := CopyCommand
		CopyCommand = func(ctx context.Context, argv []string, s string) error {
			_ = fake(ctx, argv, s)
			if strings.Contains(strings.Join(argv, " "), "primary") {
				return errors.New("no primary selection")
			}
			return nil
		}
		if m, err := Copy(MapEnv(map[string]string{c.env: "w"}), "x"); err != nil || m != CopyNativeTool || strings.Join(*ran, "|") != c.want {
			t.Errorf("%s: %v, %v, ran %q; want %q", c.tool, m, err, *ran, c.want)
		}
	}
	fakeTools(t, nil, nil)
	m, err = Copy(MapEnv(map[string]string{"DISPLAY": ":0"}), "x")
	if !errors.Is(err, ErrNoClipboardTool) || m != CopyOSC52 {
		t.Fatalf("no tools: %v, %v; want OSC 52 fallback", m, err)
	}
	if err := CopyNative(MapEnv(nil), "x"); !errors.Is(err, ErrNoClipboardTool) {
		t.Fatalf("CopyNative = %v", err)
	}
}

func TestNotifySeq(t *testing.T) {
	if got := NotifySeq(NotifyNone, "a", "b", false); got != "" {
		t.Errorf("none = %q", got)
	}
	if got := NotifySeq(NotifyBell, "a", "b", true); got != "\a" {
		t.Errorf("bell = %q", got)
	}
	got := NotifySeq(NotifyOSC9, "sxh · calc", "turn done", false)
	if got != "\x1b]9;sxh · calc: turn done\x07" {
		t.Errorf("osc9 = %q", got)
	}
	got = NotifySeq(NotifyOSC777, "sxh", "needs; approval\x1b]0;x\x07", false)
	if got != "\x1b]777;notify;sxh;needs, approval\x07" {
		t.Errorf("osc777 = %q (untrusted text must not break out of the OSC)", got)
	}
	got = NotifySeq(NotifyOSC9, "sxh", "done", true)
	if !strings.HasPrefix(got, "\x1bPtmux;\x1b\x1b]9;") || !strings.HasSuffix(got, "\x1b\\") {
		t.Errorf("tmux passthrough = %q", got)
	}
	for in, want := range map[string]NotifyChannel{"": NotifyNone, "bell": NotifyBell, "OSC": NotifyOSC9, "osc777": NotifyOSC777, "auto": NotifyAuto, "bogus": NotifyNone} {
		if got := ParseNotifyChannel(in); got != want {
			t.Errorf("parse %q = %q, want %q", in, got, want)
		}
	}
	for env, want := range map[string]NotifyChannel{"TERM_PROGRAM=iTerm.app": NotifyOSC9, "VTE_VERSION=7600": NotifyOSC777, "TERM=xterm": NotifyBell} {
		kv := strings.SplitN(env, "=", 2)
		if got := ResolveNotify(NotifyAuto, MapEnv(map[string]string{kv[0]: kv[1]})); got != want {
			t.Errorf("auto under %s = %q, want %q", env, got, want)
		}
	}
	if got := ResolveNotify(NotifyBell, MapEnv(nil)); got != NotifyBell {
		t.Errorf("explicit channel changed: %q", got)
	}
}

func TestTmuxWarnings(t *testing.T) {
	var asked []string
	run := func(args ...string) (string, error) {
		asked = append(asked, strings.Join(args, " "))
		if args[2] == "focus-events" {
			return "off", nil
		}
		return "on", nil
	}
	if w := TmuxWarnings(MapEnv(nil), run); w != nil || len(asked) != 0 {
		t.Fatalf("outside tmux: %v (asked %v)", w, asked)
	}
	w := TmuxWarnings(MapEnv(map[string]string{"TMUX": "/tmp/t,1,0"}), run)
	if len(w) != 1 || !strings.HasPrefix(w[0], "tmux focus-events off · add 'set -g focus-events on'") {
		t.Fatalf("warnings = %q", w)
	}
	for _, a := range asked {
		if !strings.HasPrefix(a, "show-options") {
			t.Fatalf("tmux configuration must only be read: %q", a)
		}
	}
	w = TmuxWarnings(MapEnv(map[string]string{"TMUX": "x"}), func(...string) (string, error) { return "off", nil })
	if len(w) != 2 || !strings.Contains(w[1], "extended-keys") {
		t.Fatalf("both off = %q", w)
	}
	w = TmuxWarnings(MapEnv(map[string]string{"TMUX": "x"}), func(...string) (string, error) { return "", errors.New("no server") })
	if len(w) != 0 {
		t.Fatalf("failed query warned: %q", w)
	}
}

func TestAlignTabColumns(t *testing.T) {
	in := "calc.py\tfile\t812\nREADME.md\tfile\t120\ntests\tdir\t4096\n日本語.txt\tfile\t3"
	want := "calc.py     file  812\n" +
		"README.md   file  120\n" +
		"tests       dir   4096\n" +
		"日本語.txt  file  3"
	if got := AlignTabColumns(in); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if got := AlignTabColumns("no tabs\nhere"); got != "no tabs\nhere" {
		t.Fatalf("changed text without tabs: %q", got)
	}
	// Tables end at a line without tabs.
	got := AlignTabColumns("a\tb\nheader\nlonger\tc")
	if got != "a  b\nheader\nlonger  c" {
		t.Fatalf("separate tables: %q", got)
	}
}

func TestSanitizeTabStopsUseDisplayWidth(t *testing.T) {
	// "日本" is 4 cells: the tab goes to column 8, not 6.
	got := Sanitize("日本\tx", ToolOutput)
	if Width(got[:strings.IndexByte(got, 'x')]) != 8 {
		t.Fatalf("tab after wide text: %q (x at cell %d)", got, Width(got[:strings.IndexByte(got, 'x')]))
	}
	got = Sanitize("ab\tx", Prose)
	if got != "ab  x" {
		t.Fatalf("prose tab = %q", got)
	}
}
