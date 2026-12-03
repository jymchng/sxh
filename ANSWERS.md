# Answers to the owner

Every answer given to the project owner in the chat is also recorded here,
newest first (rule in `CLAUDE.md` and `AGENTS.md`, "Answers to the owner").

## 2026-12-03 10:40

**Asked:** add the provider custom-header option; does sxh support OpenAI
Chat Completions; update the sxh-test config and give the command to run
it in `/root/typescript_projects/larpable`; record answers in ANSWERS.md.

**Answer:**
- **Custom headers are in `main`.** Per provider:
  - `headers` holds literal values that aren't secret.
  - `header_env` maps a header name to the environment variable holding its value, so keys stay out of the file.
  - `custom_headers_env` names a variable of `Name: Value` lines, in Claude Code's `ANTHROPIC_CUSTOM_HEADERS` format.
  - `SXH_PROVIDER_CUSTOM_HEADERS` does the same for the default provider.
- **How they apply.**
  - A configured `Authorization` header (for anthropic, also `x-api-key`) replaces the key header and is sent once. `api_key_env` is then optional.
  - The headers are also sent when sxh lists a provider's models.
  - Values never appear in error messages, the log, the database or protocol responses.
  - Details are in `docs/configuration.md`, "Custom request headers".
- **Chat Completions:** yes. The `openai` provider type uses `POST {base_url}/chat/completions` with streaming.
- **sxh-test** is rebuilt. Its `config.json` has a new default provider `commandcode`; `local` (gpt-6-luna) stays available through `/model`:
  ```json
  "commandcode": {"type": "openai", "model": "deepseek/deepseek-v4.1-flash",
    "base_url": "https://api.commandcode.ai/provider/v1",
    "header_env": {"Authorization": "CMD_API_KEY"}, "timeout": "120s"}
  ```
  `CMD_API_KEY` already holds `Bearer …`, so sxh sends it as is.
- **Run on larpable:**
  ```sh
  /root/golang_projects/sxh-test/sxh daemon stop
  cd /root/typescript_projects/larpable
  export CMD_API_KEY="Bearer <your key>"
  /root/golang_projects/sxh-test/bin/sxh-tui --config /root/golang_projects/sxh-test/config.json --workspace "$PWD"
  ```
- **Cautions about larpable.**
  - It has uncommitted changes in `docs/evidence/ports/`; commit first or use a branch.
  - It has a `.env.local` that the model can read.
  - No request was sent to Command Code while testing, because that would have used your key.

## 2026-12-03 09:40

**Asked:** completed tasks kept showing under the spinner; how is configuration management going; how to use an OpenAI-compatible provider (Command Code, DeepSeek) in sxh.

**Answer:**
- **Finished todo lists are cleared,** as in Claude Code, in both the daemon and the TUI (`38580d5`). The transcript's Update Todos block keeps the finished list.
- **Configuration:** 5 of 10 CFG rows are done and 5 partly done.
  - Profiles are on `main` (`5404f63`), with env values redacted below approver.
  - Still to come after the binary rename: the `sxh profile` CLI, the `--profile`, `--settings` and `--setting-sources` flags, `/profile`, and the profile shown in `/status`.
- **Provider setup:** answered above. The custom-header option it needed is now in `main`.
