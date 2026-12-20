# First switch to auto mode (D353-113)

How made: Claude Code 2.1.352 and 2.1.353 (linux-x64 native builds), offline and never signed in: `env -i`, a fresh HOME and CLAUDE_CONFIG_DIR under /var/tmp/cc353/t353b, a dummy ANTHROPIC_API_KEY, ANTHROPIC_BASE_URL set to the parity stub (tests/parity/cmd/parity-stub) with the scripted replies in stub-script.json where present, CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1, a dead HTTPS_PROXY with NO_PROXY=127.0.0.1,localhost. Interactive captures: tmux on a private socket (`tmux -S`), 120x45 unless the file name gives a width, `capture-pane -e -p` (.ansi keeps the colours and OSC 8 links). Date: 2026-12-20/21. Paths in the files are the scratch folders; no home path, host name, key or e-mail address.

Session started in default mode (`permissions.defaultMode: "default"`), Shift+Tab until auto mode. 2.1.352 prints the long `∷ Auto mode lets Claude handle permission prompts automatically …` notice in the transcript; 2.1.353 prints nothing.
