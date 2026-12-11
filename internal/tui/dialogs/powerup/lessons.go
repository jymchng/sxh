package powerup

// Lessons are Claude Code 2.1.337's power-ups (jq), in order, with the
// allowed substitutions ("Claude Code" → "sxh", Claude the assistant →
// "the model", CLAUDE.md → AGENTS.md since sxh's /init writes AGENTS.md,
// .claude/ → .sxh/, the `claude` program → `sxh`).
//
// A body is a list of blocks. A paragraph is text with {b:…} (bold, the
// accent colour) and {s:…} (the suggestion colour) spans; a leading "#"
// makes it dim. A demo is Claude Code's frame list: one frame per 3 s,
// lines with [colour:text] spans and a leading "#" for dim lines.
var Lessons = []Lesson{
	{ID: "at-mentions", Title: "Talk to your codebase", Tagline: "@ files, line refs", Body: []Block{
		P("Type {b:@} anywhere in your prompt to find and attach a file. The model reads it before answering."),
		Demo("> what does [suggestion:@]\n#type a file name…",
			"> what does [suggestion:@src/auth.ts]\n  [suggestion:❯ src/auth.ts]\n#   src/auth.test.ts",
			"> what does [suggestion:@src/auth.ts] do?\n#◐ Reading src/auth.ts…",
			"> what does [suggestion:@src/auth.ts] do?\nExports validateToken() which\nchecks JWT expiry and signature."),
		P("Reference specific lines with {s:src/app.ts:42} and the model jumps straight there. Works in both directions: the model cites files the same way, so you can open them in your editor."),
		P("#Also try: {s:@src/} to attach a whole directory."),
	}},
	{ID: "modes", Title: "Steer with modes", Tagline: "shift+tab, plan, auto", Body: []Block{
		P("Press {b:shift+tab} to cycle permission modes. Each mode changes how much the model asks before acting:"),
		{Modes: true},
		{Lines: []string{
			"  [success:default] — ask before every edit",
			"  [autoAccept:accept edits] — edit freely, ask for commands",
			"  [planMode:plan] — research and propose, never touch files",
			"  [warning:auto] — the model decides what is safe",
		}},
		P("#Use [planMode:plan] for big refactors you want to review first. Use [warning:auto] for long unattended tasks. Run {s:/permissions} to pre-allow specific commands so the model stops asking about them."),
	}},
	{ID: "undo", Title: "Undo anything", Tagline: "/rewind, esc twice", Body: []Block{
		P("The model checkpoints your files before every edit. Press {b:Esc Esc} to open {s:/rewind} and go back to any earlier point: code, conversation, or both."),
		Demo("[success:✓] Updated regex in parser.ts\n#[error:8 tests failing]",
			"#press Esc Esc\nRewind to:\n  [suggestion:❯ before parser.ts edit]",
			"#[success:✓] parser.ts restored\n> try a simpler approach\n#◐ thinking…"),
		P("Went down the wrong path? Rewind to before the detour and try a different prompt. Your git history stays clean."),
		P("#Also: {s:/clear} starts fresh and keeps your files. {s:/branch} forks the conversation to try two approaches."),
	}},
	{ID: "background", Title: "Run in the background", Tagline: "tasks, /tasks", Body: []Block{
		P("Long builds and test suites do not have to block you. Add {b:&} to any bash command and it runs in the background — you keep chatting, the model notifies you when it finishes."),
		Demo("> run the test suite [claude:&]\n#task started in background",
			"> now fix the lint in app.ts\n#◐ Editing app.ts…\n#[warning:◐] bun test · 12s",
			"> now fix the lint in app.ts\n[success:✓] Removed unused import\n#[warning:◐] bun test · 28s",
			"> now fix the lint in app.ts\n[success:✓] Removed unused import\n#[success:✓] bun test · 284 pass"),
		P("Run {s:/tasks} to see what's running. The model can read the output and react to failures."),
		P("#Subagents show up there too."),
	}},
	{ID: "memory", Title: "Teach the model your rules", Tagline: "AGENTS.md, /memory", Body: []Block{
		P("Drop a {s:AGENTS.md} file in your repo and the model reads it at the start of every session. Put your conventions there: test commands, style rules, do-not-touch directories."),
		Demo("#─ AGENTS.md ─\n#Run tests with: [suggestion:bun test]\n#Never edit src/legacy/",
			"> add tests for the cache\n#◐ reading AGENTS.md…",
			"> add tests for the cache\nWriting cache.test.ts,\nrunning [suggestion:bun test] to verify."),
		P("Run {s:/init} to generate a starter AGENTS.md from your codebase. Run {s:/memory} to edit it inline."),
		P("#Works at three levels: repo, your home directory (all projects), and per-directory overrides."),
	}},
	{ID: "mcp", Title: "Extend with tools", Tagline: "MCP, /mcp", Body: []Block{
		P("MCP servers give the model new tools: read your Slack, query your database, control your browser. Run {s:/mcp} to browse and connect servers."),
		Demo("> [suggestion:/mcp]\nConnected servers:\n  [success:✓] slack    [success:✓] github",
			"> anything urgent in #eng?\n#◐ [suggestion:slack] · reading channel…",
			"Boris posted about the merge\nfreeze. Also 3 PRs await\nyour review on github."),
		P(`Once connected, ask the model to "check my calendar" or "search our Notion".`),
		P("#From your shell, run {s:sxh mcp add my-server -- node ./my-server.js} to add one."),
	}},
	{ID: "automate", Title: "Automate your workflow", Tagline: "skills, hooks", Body: []Block{
		P("Save a prompt to {s:.sxh/skills/deploy/SKILL.md} and it becomes {s:/deploy}. Run {s:/skills} to see what you have."),
		Demo("> [suggestion:/deploy] staging\n#◐ skill: deploy",
			"[success:✓] built\n[success:✓] tests pass\n#◐ pushing to staging…",
			"[success:✓] deployed\n#[suggestion:staging.app.com]\n#PostToolUse hook ran prettier"),
		P("Hooks run your scripts on events: before a tool call, after a response, on session start. Use them to enforce rules or add context. Run {s:/hooks} to see what runs when."),
		P("#Run {s:/install-github-app} to let the model review PRs when tagged."),
	}},
	{ID: "subagents", Title: "Multiply yourself", Tagline: "subagents", Body: []Block{
		P(`The model can run subagents to work in parallel. Try "use subagents to search these 5 directories".`),
		Demo("> find any error handling bugs\n#◐ Running 3 subagents…",
			"#[warning:◐] agent-1 · scanning api\n#[warning:◐] agent-2 · scanning utils\n#[warning:◐] agent-3 · scanning cli",
			"#[success:✓] agent-1 · found reject\n#[warning:◐] agent-2 · scanning utils\n#[success:✓] agent-3 · no issues",
			"Found 2 issues:\n  [suggestion:api/fetch.ts:42] unhandled\n  [suggestion:utils/retry.ts:18] swallowed"),
		P("#Subagents run in isolated context. For true parallel sessions on separate branches, launch with {s:sxh --worktree}."),
	}},
	{ID: "cross-device", Title: "Code from anywhere", Tagline: "/remote-control, /teleport", Body: []Block{
		P("Run {s:/remote-control} to use this session from claude.ai/code or the Code tab in the Claude mobile app. It keeps running on this computer."),
		Demo("> [suggestion:/remote-control]\n#◐ connecting…",
			"[success:✓] connected\nsee this session at\n[suggestion:claude.ai/code/abc123]",
			"#─ on your phone ─\n#abc123 · running tests\n[warning:◐] 142 of 284",
			"#─ on your phone ─\n#abc123 · [success:✓] all pass\n> ship it"),
		P("Run {s:/teleport} to move a session between here and the cloud — send this one up to keep it going after you close the lid, or pull a cloud session into this terminal with full history."),
		P("#Kick off a long task, close your laptop, check progress from your phone."),
	}},
	{ID: "model-dial", Title: "Dial the model", Tagline: "/model, /effort", Body: []Block{
		P("Run {s:/model} to switch models. Fable for the hardest problems, Opus for complex work, Sonnet for most tasks, Haiku for quick questions. Each trades speed for depth."),
		Demo("> [suggestion:/effort] high\n#effort set to [claude:high]",
			"> why is the list page slow?\n#[claude:◐ thinking deeply…]",
			"Three hypotheses, ranked:\n 1. N+1 query in loader\n 2. missing index on users"),
		P("{s:/effort} controls how long the model thinks before answering. {b:high} for tricky bugs, {b:low} when you just need a quick edit."),
		P("#Also: {s:/fast} gives faster output from the same model."),
	}},
}
