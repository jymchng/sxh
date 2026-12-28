package theme

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestBuiltinsResolve(t *testing.T) {
	cases := []struct {
		name     string
		wantName string
		dark     bool
		ansi16   bool
	}{
		{"", "dark", true, false},
		{"auto", "dark", true, false},
		{"dark", "dark", true, false},
		{" DARK ", "dark", true, false},
		{"light", "light", false, false},
		{"dark-daltonized", "dark-daltonized", true, false},
		{"light-daltonized", "light-daltonized", false, false},
		{"ansi16", "ansi16", true, true},
		{"ansi", "ansi16", true, true},
		{"dark-ansi", "ansi16", true, true},
		{"light-ansi", "light-ansi", false, true},
	}
	for _, c := range cases {
		th, ok := Builtin(c.name)
		if !ok || th == nil {
			t.Fatalf("Builtin(%q) not found", c.name)
		}
		if th.Name != c.wantName || th.Dark != c.dark || th.ANSI16 != c.ansi16 || th.NoColor {
			t.Errorf("Builtin(%q) = {Name:%q Dark:%v ANSI16:%v NoColor:%v}, want {%q %v %v false}",
				c.name, th.Name, th.Dark, th.ANSI16, th.NoColor, c.wantName, c.dark, c.ansi16)
		}
		// Every theme colours the core roles.
		for _, tok := range []Token{Accent, Subtle, Error, Success, Warning, CodeKeyword, CodeString} {
			if th.Spec(tok).FG == nil {
				t.Errorf("Builtin(%q): %s has no foreground", c.name, tok)
			}
		}
		if th.Spec(SelectionBg).IsZero() || th.Spec(SearchCurrent).IsZero() {
			t.Errorf("Builtin(%q): selection/search unstyled", c.name)
		}
	}
	for _, name := range Names() {
		if _, ok := Builtin(name); !ok {
			t.Errorf("Names() lists %q but Builtin rejects it", name)
		}
	}
	if _, ok := Builtin("solarized"); ok {
		t.Error("Builtin(solarized) found")
	}
	if Default().Name != "dark" || !Default().Dark {
		t.Errorf("Default() = %q", Default().Name)
	}
}

// TestFullThemesComplete checks the 256-colour themes give every token a
// style except Text (the terminal's own foreground).
func TestFullThemesComplete(t *testing.T) {
	for _, name := range []string{"dark", "light", "dark-daltonized", "light-daltonized"} {
		th, _ := Builtin(name)
		for i := 0; i < NumTokens; i++ {
			tok := Token(i)
			if tok == Text {
				if !th.Spec(tok).IsZero() {
					t.Errorf("%s: Text should be the terminal default, got %+v", name, th.Spec(tok))
				}
				continue
			}
			if th.Spec(tok).IsZero() {
				t.Errorf("%s: token %s has no style", name, tok)
			}
		}
	}
}

func TestAccent(t *testing.T) {
	dark, _ := Builtin("dark")
	light, _ := Builtin("light")
	if got := dark.Color(Accent); got != ansi.IndexedColor(179) {
		t.Errorf("dark accent = %v, want 179", got)
	}
	if got := light.Color(Accent); got != ansi.IndexedColor(136) {
		t.Errorf("light accent = %v, want 136", got)
	}
	if got := dark.Render(Accent, "sxh"); !strings.Contains(got, "38;5;179") || ansi.Strip(got) != "sxh" {
		t.Errorf("dark Render(Accent) = %q", got)
	}
	if got := light.Render(Accent, "sxh"); !strings.Contains(got, "38;5;136") {
		t.Errorf("light Render(Accent) = %q", got)
	}
	if dark.Color(Text) != nil {
		t.Error("Color(Text) should be nil (terminal default)")
	}
}

func TestDaltonizedAvoidsRedGreen(t *testing.T) {
	dark, _ := Builtin("dark")
	dd, _ := Builtin("dark-daltonized")
	// The removed band and marker are the dark theme's, as in Claude
	// Code 2.1.358 (live): only the added side moves to blue.
	for _, tok := range []Token{Success, Error, DiffAddedBg, DiffAddedMarker} {
		if dark.Spec(tok) == dd.Spec(tok) {
			t.Errorf("dark-daltonized %s equals dark", tok)
		}
	}
	if dark.Spec(Accent) != dd.Spec(Accent) {
		t.Error("daltonized should keep the accent")
	}
}

func TestNoColorKeepsCues(t *testing.T) {
	for _, name := range append(Names(), "light-ansi") {
		base, _ := Builtin(name)
		nc := base.WithNoColor()
		if !nc.NoColor || nc.Name != base.Name || nc.Dark != base.Dark || nc.ANSI16 != base.ANSI16 {
			t.Errorf("%s: WithNoColor flags = %+v", name, nc)
		}
		if nc.Gen() == base.Gen() {
			t.Errorf("%s: WithNoColor kept Gen", name)
		}
		for i := 0; i < NumTokens; i++ {
			sp := nc.Spec(Token(i))
			if sp.FG != nil || sp.BG != nil {
				t.Errorf("%s: %s still has colour %+v", name, Token(i), sp)
			}
			if r := nc.Render(Token(i), "x"); strings.Contains(r, "38;") || strings.Contains(r, "48;") ||
				strings.Contains(r, "[3") && !strings.Contains(r, "[3m") {
				t.Errorf("%s: %s renders colour SGR %q", name, Token(i), r)
			}
		}
		if !nc.Spec(SelectionBg).Reverse {
			t.Errorf("%s: selection not reverse video", name)
		}
		if sc := nc.Spec(SearchCurrent); !sc.Reverse || !sc.Bold {
			t.Errorf("%s: current search match = %+v", name, sc)
		}
		if !nc.Spec(DiffAddedWord).Underline || !nc.Spec(DiffRemovedWord).Underline {
			t.Errorf("%s: changed diff words not underlined", name)
		}
		if !nc.Spec(TextStrong).Bold {
			t.Errorf("%s: TextStrong not bold", name)
		}
		if !nc.Spec(UserMessageBg).IsZero() {
			t.Errorf("%s: UserMessageBg = %+v, want zero", name, nc.Spec(UserMessageBg))
		}
		// Attribute-only tokens keep their attributes.
		if !nc.Spec(Heading1).Bold || !nc.Spec(CodeComment).Italic {
			t.Errorf("%s: heading/comment attributes lost", name)
		}
		// The original is untouched.
		if name == "dark" && base.Color(Accent) == nil {
			t.Error("WithNoColor mutated its receiver")
		}
	}
	th, err := Resolve("light", t.TempDir(), true)
	if err != nil || !th.NoColor || th.Dark {
		t.Errorf("Resolve(light, noColor) = %+v, %v", th, err)
	}
}

func TestParseColor(t *testing.T) {
	ok := []struct {
		in   string
		want ansi.Color
	}{
		{"#d77757", ansi.TrueColor(0xd77757)},
		{"#D77757", ansi.TrueColor(0xd77757)},
		{"  #abc ", ansi.TrueColor(0xaabbcc)},
		{"#000", ansi.TrueColor(0)},
		{"rgb(215,119,87)", ansi.TrueColor(0xd77757)},
		{"RGB( 1 , 2 , 3 )", ansi.TrueColor(0x010203)},
		{"ansi256(0)", ansi.IndexedColor(0)},
		{"ansi256( 247 )", ansi.IndexedColor(247)},
		{"ansi256(255)", ansi.IndexedColor(255)},
		{"ansi:red", ansi.Red},
		{"ansi:brightWhite", ansi.BrightWhite},
		{"ANSI:Bright_Black", ansi.BrightBlack},
		{"ansi:cyan", ansi.Cyan},
	}
	for _, c := range ok {
		got, err := ParseColor(c.in)
		if err != nil {
			t.Errorf("ParseColor(%q) error %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("ParseColor(%q) = %#v, want %#v", c.in, got, c.want)
		}
	}
	bad := []string{
		"", "red", "#12", "#12345", "#1234567", "#ggg", "#zzzzzz",
		"rgb(1,2)", "rgb(1,2,3,4)", "rgb(256,0,0)", "rgb(-1,0,0)", "rgb(a,b,c)", "rgb(1,2,3",
		"ansi256(256)", "ansi256(-1)", "ansi256(x)", "ansi256()",
		"ansi:mauve", "ansi:", "hsl(0,0%,0%)",
	}
	for _, in := range bad {
		if got, err := ParseColor(in); err == nil {
			t.Errorf("ParseColor(%q) = %v, want error", in, got)
		}
	}
}

func TestTokenRoundTrip(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < NumTokens; i++ {
		tok := Token(i)
		name := tok.String()
		if name == "" || name == "token?" {
			t.Fatalf("token %d has no name", i)
		}
		if seen[name] {
			t.Errorf("duplicate token name %q", name)
		}
		seen[name] = true
		got, ok := ParseToken(name)
		if !ok || got != tok {
			t.Errorf("ParseToken(%q) = %v %v, want %v", name, got, ok, tok)
		}
		if got, ok := ParseToken(strings.ToUpper(name)); !ok || got != tok {
			t.Errorf("ParseToken(%q) is not case-insensitive", strings.ToUpper(name))
		}
	}
	if _, ok := ParseToken("nope"); ok {
		t.Error("ParseToken(nope) ok")
	}
	if Token(NumTokens).String() != "token?" || Token(250).String() != "token?" {
		t.Error("out-of-range token String")
	}
	if !Default().Spec(Token(250)).IsZero() {
		t.Error("out-of-range Spec should be zero")
	}
	if Accent.String() != "accent" || DiffAddedWord.String() != "diffAddedWord" {
		t.Errorf("names: %q %q", Accent, DiffAddedWord)
	}
}

func TestGenChanges(t *testing.T) {
	a, _ := Builtin("dark")
	b, _ := Builtin("dark")
	if a.Gen() == b.Gen() {
		t.Error("two Builtin calls share a Gen")
	}
	red := Spec{FG: ansi.Red, Bold: true}
	o := a.WithOverrides("mine", map[Token]Spec{Accent: red, Token(250): {Bold: true}})
	if o.Gen() == a.Gen() {
		t.Error("WithOverrides kept Gen")
	}
	if o.Name != "mine" || !o.Dark {
		t.Errorf("override theme = %q dark=%v", o.Name, o.Dark)
	}
	if o.Spec(Accent) != red {
		t.Errorf("override not applied: %+v", o.Spec(Accent))
	}
	if a.Color(Accent) != ansi.IndexedColor(179) {
		t.Error("WithOverrides mutated its receiver")
	}
	if o.Spec(Subtle) != a.Spec(Subtle) {
		t.Error("WithOverrides changed a token it was not given")
	}
	nc := o.WithNoColor()
	if ov := nc.WithOverrides("x", nil); !ov.NoColor || ov.Gen() == nc.Gen() {
		t.Error("WithOverrides drops NoColor or keeps Gen")
	}
	ansi16, _ := Builtin("ansi16")
	if ov := ansi16.WithOverrides("y", nil); !ov.ANSI16 {
		t.Error("WithOverrides drops ANSI16")
	}
}

func TestRenderPerLine(t *testing.T) {
	sp := Spec{FG: ansi.IndexedColor(179), Bold: true}
	got := sp.Render("one\n\ntwo")
	lines := strings.Split(got, "\n")
	if len(lines) != 3 {
		t.Fatalf("Render lines = %q", lines)
	}
	for _, i := range []int{0, 2} {
		l := lines[i]
		if !strings.HasPrefix(l, "\x1b[") || !strings.HasSuffix(l, "\x1b[m") {
			t.Errorf("line %d %q not self-contained (open and reset on the same line)", i, l)
		}
	}
	if lines[1] != "" {
		t.Errorf("empty line styled: %q", lines[1])
	}
	if ansi.Strip(got) != "one\n\ntwo" {
		t.Errorf("text changed: %q", ansi.Strip(got))
	}
	if single := sp.Render("x"); strings.Count(single, "\x1b[m") != 1 {
		t.Errorf("single line = %q", single)
	}
	if (Spec{}).Render("plain\ntext") != "plain\ntext" {
		t.Error("zero spec should not style")
	}
	if sp.Render("") != "" {
		t.Error("empty string should stay empty")
	}
	th := Default()
	if got := th.Render(Subtle, "a\nb"); strings.Count(got, "\x1b[m") != 2 {
		t.Errorf("Theme.Render per line = %q", got)
	}
}

func TestSpecMergeAndStyle(t *testing.T) {
	a := Spec{FG: ansi.Red, BG: ansi.Blue, Italic: true}
	b := Spec{FG: ansi.Green, Bold: true}
	m := a.Merge(b)
	if m.FG != ansi.Green || m.BG != ansi.Blue || !m.Bold || !m.Italic {
		t.Errorf("Merge = %+v", m)
	}
	if !(Spec{}).IsZero() || (Spec{Strikeout: true}).IsZero() || (Spec{BG: ansi.Red}).IsZero() {
		t.Error("IsZero")
	}
	all := Spec{Bold: true, Faint: true, Italic: true, Underline: true, Reverse: true, Strikeout: true}
	r := all.Render("x")
	for _, code := range []string{"1", "2", "3", "4", "7", "9"} {
		if !strings.Contains(r, ";"+code+";") && !strings.Contains(r, "["+code+";") &&
			!strings.Contains(r, ";"+code+"m") && !strings.Contains(r, "["+code+"m") {
			t.Errorf("attribute %s missing from %q", code, r)
		}
	}
	dark := Default()
	merged := dark.RenderMerged("+ x", DiffAddedBg, DiffAddedMarker)
	if !strings.Contains(merged, "48;5;22") || !strings.Contains(merged, "38;5;114") {
		t.Errorf("RenderMerged = %q, want bg 22 and fg 114", merged)
	}
}

func writeTheme(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name+".json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadCustom(t *testing.T) {
	dir := t.TempDir()
	p := writeTheme(t, dir, "ember", `{
		"base": "light",
		"overrides": {
			"accent": "#d77757",
			"subtle": "ansi256(247)",
			"diffAddedWord": "rgb(0,255,0)",
			"error": {"fg": "ansi:brightRed", "bold": true, "underline": true},
			"selectionBg": {"bg": "#123", "reverse": true},
			"link": {"fg": "not-a-colour", "underline": true},
			"warning": "chartreuse",
			"bogusToken": "#ffffff",
			"rule": 42
		}
	}`)
	th, err := Load(p)
	if th == nil {
		t.Fatalf("Load returned no theme: %v", err)
	}
	if err == nil {
		t.Fatal("Load of a file with broken entries returned no diagnostic")
	}
	for _, want := range []string{"bogusToken", "warning", "link.fg", "rule"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("diagnostic %q does not mention %q", err, want)
		}
	}
	light, _ := Builtin("light")
	if th.Name != "ember" || th.Dark {
		t.Errorf("Name=%q Dark=%v", th.Name, th.Dark)
	}
	if got := th.Color(Accent); got != ansi.TrueColor(0xd77757) {
		t.Errorf("accent = %#v", got)
	}
	if got := th.Color(Subtle); got != ansi.IndexedColor(247) {
		t.Errorf("subtle = %#v", got)
	}
	// A background token's string form sets the background.
	if sp := th.Spec(DiffAddedWord); sp.BG != ansi.TrueColor(0x00ff00) || sp.FG != nil {
		t.Errorf("diffAddedWord = %+v, want bg #00ff00", sp)
	}
	if sp := th.Spec(Error); sp.FG != ansi.BrightRed || !sp.Bold || !sp.Underline {
		t.Errorf("error = %+v", sp)
	}
	if sp := th.Spec(SelectionBg); sp.BG != ansi.TrueColor(0x112233) || !sp.Reverse {
		t.Errorf("selectionBg = %+v", sp)
	}
	// Broken entries leave the base style in place: the theme stays usable.
	for _, tok := range []Token{Link, Warning, Rule} {
		if th.Spec(tok) != light.Spec(tok) {
			t.Errorf("broken override of %s changed it: %+v, base %+v", tok, th.Spec(tok), light.Spec(tok))
		}
	}
	if th.Spec(Suggestion) != light.Spec(Suggestion) {
		t.Error("untouched token changed")
	}
}

func TestLoadClean(t *testing.T) {
	dir := t.TempDir()
	p := writeTheme(t, dir, "plain", `{"overrides": {"accent": "ansi:yellow"}}`)
	th, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !th.Dark || th.Color(Accent) != ansi.Yellow {
		t.Errorf("default base should be dark: %+v", th)
	}
}

func TestLoadErrors(t *testing.T) {
	dir := t.TempDir()
	if th, err := Load(filepath.Join(dir, "missing.json")); err == nil || th != nil {
		t.Errorf("missing file: %v %v", th, err)
	}
	if th, err := Load(writeTheme(t, dir, "broken", `{"base": "dark",`)); err == nil || th != nil {
		t.Errorf("bad JSON: %v %v", th, err)
	}
	if th, err := Load(writeTheme(t, dir, "unknownbase", `{"base": "neon"}`)); err == nil || th != nil || !strings.Contains(err.Error(), "neon") {
		t.Errorf("unknown base: %v %v", th, err)
	}
}

func TestResolve(t *testing.T) {
	dir := t.TempDir()
	writeTheme(t, dir, "ember", `{"base": "dark", "overrides": {"accent": "#d77757"}}`)
	writeTheme(t, dir, "broken", `not json`)

	th, err := Resolve("ember", dir, false)
	if err != nil || th.Name != "ember" || th.Color(Accent) != ansi.TrueColor(0xd77757) {
		t.Errorf("Resolve(ember) = %+v, %v", th, err)
	}
	th, err = Resolve("light", dir, false)
	if err != nil || th.Name != "light" {
		t.Errorf("Resolve(light) = %+v, %v", th, err)
	}
	// A broken or missing custom theme falls back to the default with a diagnostic.
	for _, name := range []string{"broken", "nosuch"} {
		th, err = Resolve(name, dir, false)
		if err == nil {
			t.Errorf("Resolve(%s): no diagnostic", name)
		}
		if th == nil || th.Name != "dark" {
			t.Errorf("Resolve(%s) did not fall back to dark: %+v", name, th)
		}
	}
	th, _ = Resolve("nosuch", dir, true)
	if th == nil || !th.NoColor {
		t.Errorf("Resolve(nosuch, noColor) = %+v", th)
	}
}
