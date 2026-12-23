# Clipboard tools, GNOME's reduced motion, shell functions (2.1.354)

Made 2026-12-22 and 23 for OWN-112, offline: `env -i`, a new `HOME` and
`CLAUDE_CONFIG_DIR`, a dummy key, `ANTHROPIC_BASE_URL` on the parity stub
(`tests/parity/stub`), `HTTPS_PROXY` on a dead port, no login. The user
name is replaced by one of the same length.

- `clipboard-tools.txt`: how `/copy` of a certificate calls fake
  `wl-copy`, `xclip` and `xsel` (arguments in `<<>>`, then stdin). None is
  called over SSH.
- `gsettings-calls.txt`: what a fake `/usr/bin/gsettings` (bound over the
  real one with bwrap) is asked at the start. The spinner holds still when
  `reduced-motion` is `'reduce'`, or, when that key does not exist, when
  `enable-animations` is false; `prefersReducedMotion: false` in the
  settings keeps it moving.
- `shell-functions.txt`: `type` of functions and aliases in a Bash call of
  `-p`, with `/etc/profile.d` holding `module`, `ml`, helpers and an alias,
  by the files in HOME. `none`; `rc`: `~/.bashrc`; `bp`:
  `~/.bash_profile`; `both`; `prof`: `~/.bashrc` and a `~/.profile` that
  reads it; `ex`: a `~/.bash_profile` that execs another bash.
