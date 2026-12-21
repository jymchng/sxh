package history

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// rep is unit repeated n times with the last cut characters removed (the
// Bash tool that carried the probe text drops trailing blanks and line
// ends).
func rep(unit string, n, cut int) string {
	r := []rune(strings.Repeat(unit, n))
	return string(r[:len(r)-cut])
}

// TestEstimateTextClaudeCode353 holds Claude Code 2.1.353's own estimates
// (D353-92), each measured to the token with a live probe: the text was a
// tool result after the last reported usage, and the smallest reported
// usage at which auto-compact starts gave the estimate
// (docs/cc-parity/captures/cc-2.1.353/auto-compact-estimate-rule). Every
// value is matched exactly. The old rule (4 bytes per token) fails all
// but a few rows.
func TestEstimateTextClaudeCode353(t *testing.T) {
	cases := []struct {
		id   string
		text string
		want int64
	}{
		{"a*5", rep("a", 5, 0), 1},
		{"a*200", rep("a", 200, 0), 134},
		{"a*1", rep("a", 1, 0), 1},
		{"a*10", rep("a", 10, 0), 2},
		{"a*2", rep("a", 2, 0), 1},
		{"a*3", rep("a", 3, 0), 1},
		{"a*20", rep("a", 20, 0), 7},
		{"a*50", rep("a", 50, 0), 28},
		{"a*100", rep("a", 100, 0), 63},
		{"a*101", rep("a", 101, 0), 64},
		{"hello_*2", rep("hello ", 2, 1), 3},
		{"a*400", rep("a", 400, 0), 276},
		{"hello_*1", rep("hello ", 1, 1), 1},
		{"hello_*10", rep("hello ", 10, 1), 15},
		{"hello_*50", rep("hello ", 50, 1), 75},
		{"hello_*100", rep("hello ", 100, 1), 151},
		{"hello_*200", rep("hello ", 200, 1), 302},
		{"w12_*100", rep("aaaaaaaaaaaa ", 100, 1), 291},
		{"w14_*100", rep("aaaaaaaaaaaaaa ", 100, 1), 331},
		{"w6_*100", rep("aaaaaa ", 100, 1), 171},
		{"w10_*100", rep("aaaaaaaaaa ", 100, 1), 251},
		{"w8_*100", rep("aaaaaaaa ", 100, 1), 211},
		{"w13_*100", rep("aaaaaaaaaaaaa ", 100, 1), 311},
		{"w2_*100", rep("aa ", 100, 1), 91},
		{"Hello_*100", rep("Hello ", 100, 1), 269},
		{"getUserName_*60", rep("getUserName ", 60, 1), 359},
		{"w15_*100", rep("aaaaaaaaaaaaaaa ", 100, 1), 351},
		{"w18_*50", rep("aaaaaaaaaaaaaaaaaa ", 50, 1), 256},
		{"w16_*100", rep("aaaaaaaaaaaaaaaa ", 100, 1), 371},
		{"HELLO_*100", rep("HELLO ", 100, 1), 439},
		{"helloWorld_*100", rep("helloWorld ", 100, 1), 415},
		{"hELLO_*100", rep("hELLO ", 100, 1), 431},
		{"w40_*50", rep("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa ", 50, 1), 1037},
		{"w24_*50", rep("aaaaaaaaaaaaaaaaaaaaaaaa ", 50, 1), 469},
		{"1*300", rep("1", 300, 0), 98},
		{"HelloWorld_*100", rep("HelloWorld ", 100, 1), 533},
		{"A_*150", rep("A ", 150, 1), 214},
		{"Ab_*100", rep("Ab ", 100, 1), 209},
		{"aB_*100", rep("aB ", 100, 1), 209},
		{"AB_*100", rep("AB ", 100, 1), 217},
		{"12345_*100", rep("12345 ", 100, 1), 227},
		{"a__*150", rep("a  ", 150, 2), 114},
		{"a________*100", rep("a        ", 100, 8), 106},
		{"12_*100", rep("12 ", 100, 1), 182},
		{"1a_*100", rep("1a ", 100, 1), 233},
		{"a1_*100", rep("a1 ", 100, 1), 233},
		{"a\\n\\n*100", rep("a\n\n", 100, 2), 190},
		{"x=1;*80", rep("x=1;", 80, 0), 387},
		{"a\\n*150", rep("a\n", 150, 1), 285},
		{"1.5_*100", rep("1.5 ", 100, 1), 457},
		{"б*300", rep("б", 300, 0), 126},
		{"a\\t*150", rep("a\t", 150, 1), 106},
		{"{}();*60", rep("{}();", 60, 0), 277},
		{"a\\n____*100", rep("a\n    ", 100, 5), 210},
		{"a_\\n*100", rep("a \n", 100, 2), 195},
		{"é*200", rep("é", 200, 0), 320},
		{".,*150", rep(".,", 150, 0), 277},
		{"カ*200", rep("カ", 200, 0), 154},
		{"漢*200", rep("漢", 200, 0), 214},
		{"漢字*100", rep("漢字", 100, 0), 214},
		{"ひ*200", rep("ひ", 200, 0), 154},
		{"ひらがな*50", rep("ひらがな", 50, 0), 154},
		{"булок_*60", rep("булок ", 60, 1), 129},
		{"café_*60", rep("café ", 60, 1), 163},
		{"😀*100", rep("😀", 100, 0), 184},
		{"한*200", rep("한", 200, 0), 262},
		{".*300", rep(".", 300, 0), 36},
		{"α*200", rep("α", 200, 0), 148},
		{"日本語_*60", rep("日本語 ", 60, 1), 196},
		{"ا*200", rep("ا", 200, 0), 144},
		{"。*200", rep("。", 200, 0), 125},
		{"ह*200", rep("ह", 200, 0), 180},
		{"ท*200", rep("ท", 200, 0), 180},
		{"“*200", rep("“", 200, 0), 125},
		{"—*200", rep("—", 200, 0), 125},
		{"a.*150", rep("a.", 150, 0), 291},
		{"a_._*100", rep("a . ", 100, 1), 204},
		{"=*300", rep("=", 300, 0), 36},
		{"a._*100", rep("a. ", 100, 1), 199},
		{"a_=_*100", rep("a = ", 100, 1), 204},
		{"{*300", rep("{", 300, 0), 36},
		{"a_{_*100", rep("a { ", 100, 1), 204},
		{"_*300", rep("_", 300, 0), 36},
		{"a=_*100", rep("a= ", 100, 1), 199},
		{"=*5000", rep("=", 5000, 0), 506},
		{"a{_*100", rep("a{ ", 100, 1), 199},
		{"a=*150", rep("a=", 150, 0), 291},
		{"=*20000", rep("=", 20000, 0), 2006},
		{"==_*100", rep("== ", 100, 1), 173},
		{"=*100", rep("=", 100, 0), 16},
		{"=*1000", rep("=", 1000, 0), 106},
		{"a___*100", rep("a _ ", 100, 1), 204},
		{"=*40", rep("=", 40, 0), 10},
		{"=*17", rep("=", 17, 0), 7},
		{"-*300", rep("-", 300, 0), 36},
		{"a{*150", rep("a{", 150, 0), 291},
		{"a_*150", rep("a_", 150, 0), 291},
		{"===_*100", rep("=== ", 100, 1), 213},
		{"a__*100", rep("a_ ", 100, 1), 199},
		{"a_-_*100", rep("a - ", 100, 1), 204},
		{"=.=_*100", rep("=.= ", 100, 1), 213},
		{"==a*100", rep("==a", 100, 0), 234},
		{"/*300", rep("/", 300, 0), 36},
		{"a-_*100", rep("a- ", 100, 1), 199},
		{"a_/_*100", rep("a / ", 100, 1), 204},
		{"\"*300", rep("\"", 300, 0), 36},
		{"a-*150", rep("a-", 150, 0), 291},
		{"a/_*100", rep("a/ ", 100, 1), 199},
		{"a_\"_*100", rep("a \" ", 100, 1), 204},
		{"a\"_*100", rep("a\" ", 100, 1), 199},
		{"a/*150", rep("a/", 150, 0), 291},
		{"a\"*150", rep("a\"", 150, 0), 291},
		{"a\\t_*100", rep("a\t ", 100, 2), 76},
		{"==..*75", rep("==..", 75, 0), 156},
		{"A*300", rep("A", 300, 0), 274},
		{"1*17", rep("1", 17, 0), 4},
		{"·*100", rep("·", 100, 0), 65},
		{"─*100", rep("─", 100, 0), 65},
		{"a＿*100", rep("a＿", 100, 0), 158},
		{"a\\r\\n*100", "a\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na\na", 190},
		{"aא*100", rep("aא", 100, 0), 138},
		{"english", "The token estimate is used when the provider gives no count. It decides when the conversation is compacted, so a low estimate starts compaction too late: the next request can then be refused for being too long. Code, upper case, line ends and punctuation all cost more than plain English words.", 87},
		{"japanese", "これは日本語のテキストです。漢字とかなが混ざっています。トークン数の見積もりは、圧縮を始める時期を決めます。", 47},
		{"go-code", "package main\n\nimport (\n\t\"errors\"\n\t\"fmt\"\n\t\"os\"\n)\n\n// Config holds the settings of the HTTP server.\ntype Config struct {\n\tAddr    string `json:\"addr\"`\n\tMaxConn int    `json:\"max_conn\"`\n}\n\nfunc loadConfig(path string) (*Config, error) {\n\tdata, err := os.ReadFile(path)\n\tif err != nil {\n\t\treturn nil, fmt.Errorf(\"read %s: %w\", path, err)\n\t}\n\tif len(data) == 0 {\n\t\treturn nil, errors.New(\"empty config\")\n\t}\n\tcfg := &Config{Addr: \":8080\", MaxConn: 128}\n\treturn cfg, nil\n}\n\nfunc main() {\n\tcfg, err := loadConfig(\"/etc/app/config.json\")\n\tif err != nil {\n\t\tfmt.Fprintln(os.Stderr, err)\n\t\tos.Exit(1)\n\t}\n\tfmt.Printf(\"listening on %s (max %d)\\n\", cfg.Addr, cfg.MaxConn)\n}", 334},
		{"json-pretty", "{\n  \"name\": \"sxh\",\n  \"version\": \"0.1.109\",\n  \"scripts\": {\n    \"build\": \"go build ./...\",\n    \"test\": \"go test ./internal/history -run Estimate\"\n  },\n  \"dependencies\": [\n    {\n      \"id\": 1024,\n      \"enabled\": true,\n      \"ratio\": 0.75\n    },\n    {\n      \"id\": 2048,\n      \"enabled\": false,\n      \"ratio\": null\n    }\n  ]\n}", 153},
		{"russian", "Съешь же ещё этих мягких французских булок, да выпей чаю. Оценка числа токенов решает, когда начинается сжатие.", 44},
		{"spanish", "El rápido zorro marrón salta sobre el perro perezoso. La estimación decide cuándo empieza la compactación, ¿verdad? ¡Sí!", 49},
		{"korean", "한글 텍스트의 토큰 수를 추정합니다. 압축 시점이 달라집니다.", 36},
		{"chinese", "这是一个中文句子,用来测试令牌估计。压缩开始得更早。", 28},
		{"paths", "/usr/local/lib/python3/site-packages/foo.py\n/home/user/.config/app/settings.local.json\nC:\\Users\\dev\\AppData\\Roaming\\npm\\node_modules", 71},
		{"markdown", "# Title\n\n- item **one** with `code`\n- item _two_: see [link](https://example.com/a/b?c=1&d=2)\n\n```sh\ngit -c safe.directory=* log --oneline -n 5 | head -3\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |", 106},
		{"emoji-mix", "Done ✅ — 3 files changed 🚀🚀 (see “notes”)…", 21},
		{"log", "2026-12-21T00:48:44.592Z INFO  [worker-7] request id=9f3c2a71 status=200 bytes=18234 dur=12.5ms\n2026-12-21T00:48:44.909Z WARN  [worker-2] retry 3/5 after ECONNRESET (10.0.0.17:8443)", 130},
	}
	bytes4 := 0
	for _, c := range cases {
		if got := EstimateText(c.text); got != c.want {
			t.Errorf("%s: EstimateText = %d, Claude Code 2.1.353 measured %d", c.id, got, c.want)
		}
		if int64(len(c.text)+3)/4 == c.want {
			bytes4++
		}
	}
	if bytes4 > len(cases)/10 {
		t.Errorf("%d of %d rows equal bytes/4: the table no longer tells the rules apart", bytes4, len(cases))
	}
}

// TestEstimateTextModelClaudeCode353 holds the measurements with a named
// model. The models that send the token budget reminder append it to the
// tool result as a block of its own, so the measured value is the
// estimate of the text followed by that block.
func TestEstimateTextModelClaudeCode353(t *testing.T) {
	const reminder = "<system-reminder>\n<total_tokens>14933990 tokens left</total_tokens>\n</system-reminder>"
	hello100 := rep("hello ", 100, 1)
	hello400 := rep("hello ", 400, 1)
	cases := []struct {
		model, text string
		want        int64
	}{
		// The second set of weights.
		{"claude-opus-4-6", hello100 + reminder, 133},
		{"claude-opus-4-6", hello400 + reminder, 442},
		{"claude-opus-4-6", rep("a", 100, 0) + reminder, 82},
		{"claude-opus-4-5", hello100 + reminder, 133},
		{"claude-sonnet-4-6", hello100 + reminder, 133},
		{"claude-sonnet-4-5", hello100 + reminder, 133},
		{"claude-haiku-4-5", hello100 + reminder, 133},
		{"claude-haiku-4-5-20251001", hello100 + reminder, 133},
		{"claude-sonnet-4-20250514", hello100 + reminder, 133},
		{"claude-sonnet-4-0", hello100 + reminder, 133},
		{"claude-3-7-sonnet-20250219", hello100 + reminder, 133},
		{"us.anthropic.claude-sonnet-4-5-20250929-v1:0", hello100 + reminder, 133},
		{"my-claude-opus-4-6-proxy", hello100 + reminder, 133},
		// The default weights.
		{"claude-opus-4-7", hello100 + reminder, 189},
		{"claude-opus-4-7[1m]", hello100 + reminder, 189},
		{"claude-opus-4-7", hello400 + reminder, 642},
		{"claude-opus-5-5", hello100, 151},
		{"claude-fable-5-2", hello100, 151},
		{"claude-haiku-5", hello100, 151},
		{"claude-sonnet-4-7", hello100, 151},
		{"claude-mythos-1", hello100, 151},
		{"gpt-6-luna", hello100, 151},
		{"opus", hello100, 151},
		{"sonnet", hello100, 151},
		{"claude-opus-4-1", hello100, 151},
		{"claude-opus-4-1-20250805", hello100, 151},
		{"claude-opus-4-0", hello100, 151},
		{"claude-opus-4-20250514", hello100, 151},
		{"claude-sonnet-3-7", hello100, 151},
		{"", hello100, 151},
	}
	for _, c := range cases {
		if got := EstimateTextModel(c.model, c.text); got != c.want {
			t.Errorf("%s: EstimateTextModel = %d, Claude Code 2.1.353 measured %d", c.model, got, c.want)
		}
	}
}

// TestEstimateTextRule pins the parts of the rule one by one.
func TestEstimateTextRule(t *testing.T) {
	cases := []struct {
		name, text string
		want       int64
	}{
		{"empty", "", 0},
		{"a word: 0.46 + 0.2 a letter", "abcd", 1},                           // 1.26
		{"the 17th letter of a run costs 0.71", rep("a", 20, 0), 7},          // 0.46 + 3.2 + 2.84 = 6.5, half up
		{"a capital starts a run of its own", "getUserName", 6},              // 1.06 + 1.38 + 1.06 + 1.38 + 1.06
		{"a line end costs 1.25 a run, not a character", "a\n\n\nb", 3},      // 0.66 + 1.25 + 0.66
		{"blanks cost 0.05 each", "a" + strings.Repeat(" ", 20) + "b", 2},    // 0.66 + 1 + 0.66
		{"past 16, a repeated sign costs 0.1", strings.Repeat("=", 100), 16}, // 0.88 + 6.4 + 8.4
		{"past 16, a new sign costs 0.95", rep(".,", 150, 0), 277},
		{"a character outside the BMP is two units", "😀", 2}, // 2 * 0.92
		{"Han", "漢字", 2},    // 2 * 1.07
		{"Hangul", "한글", 3}, // 2 * 1.31
	}
	for _, c := range cases {
		if got := EstimateText(c.text); got != c.want {
			t.Errorf("%s: EstimateText(%q) = %d, want %d", c.name, c.text, got, c.want)
		}
	}
}

// EstimateRequest uses the weights of the request's model: an older
// Claude model's text counts for fewer tokens.
func TestEstimateRequestModel(t *testing.T) {
	text := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 40)
	req := func(model string) *providers.Request {
		return &providers.Request{
			Model: model, System: text,
			Tools:    []providers.ToolDef{{Name: "Read", Description: text, InputSchema: json.RawMessage(`{"type":"object"}`)}},
			Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: text}}}},
		}
	}
	cur := EstimateRequest(req("claude-opus-5-5"))
	if want := EstimateText(text) + EstimateTools(req("").Tools) + EstimateMessages(req("").Messages); cur != want {
		t.Fatalf("EstimateRequest = %d, want the sum of its parts %d", cur, want)
	}
	old := EstimateRequest(req("claude-sonnet-4-5"))
	if old >= cur || old < 3*EstimateTextModel("claude-sonnet-4-5", text) {
		t.Fatalf("older model = %d, current = %d", old, cur)
	}
	if EstimateRequest(nil) != 0 {
		t.Fatal("nil request")
	}
}
