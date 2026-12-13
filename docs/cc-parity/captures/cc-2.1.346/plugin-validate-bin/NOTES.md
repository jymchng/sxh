# `claude plugin validate` and a plugin's `bin/` (2.1.346)

Probe 2026-12-13, Claude Code 2.1.346, throw-away config folder. The
plugin `binp` has a manifest (name, version, description, author) and one
executable file `bin/tool`.

- `strict.txt`: `claude plugin validate --strict <dir>`. The file in
  `bin/` is reported under its own heading `Validating plugin: <dir>/bin`
  as one `❯` line with no "Found N warnings" line above it, `Provides:`
  lists `bin: tool`, and the run ends with `✔ Validation passed`, exit 0.
  (The plugin-directory checks that follow are not part of the result.)
- `report.json`: the `--json` report. The remark is in
  `contents[].notes`, not in `warnings`.

sxh: `internal/plugins/validate.go` (`Report.Notes`, `Report.Bin`,
`BinNote`), `internal/plugins/plugincli/plugincli.go` writeValidation;
test `TestPluginValidateBinNote`.
