# Getting started with sxh

First [install sxh](installation.md). You need access to a model provider to
run prompts. For example, set an API key in your shell:

```sh
export ANTHROPIC_API_KEY="your-key"
# Alternatively: export OPENAI_API_KEY="your-key"
```

The daemon uses the configured provider if present, otherwise Anthropic if
`ANTHROPIC_API_KEY` is set, then OpenAI if `OPENAI_API_KEY` is set. Without
a provider it starts, but cannot answer prompts. If a daemon is already
running, run `sxh daemon stop` after changing the key; the next
invocation starts it again with the new environment. `sxh daemon
restart` is not enough for a key: it keeps the running daemon's
environment (see [API keys and the daemon](configuration.md#api-keys-and-the-daemon)).

## Write your settings

```sh
sxh config init
```

writes a starter `~/.sxh/settings.json` (with the provider that your
environment shows, by the name of its key variable, never the key) and
`~/.sxh/settings.example.jsonc`, a commented reference of every key.
This step is optional: sxh runs without a settings file. Change a key
later with `sxh config set <key> <value>`, open the file with
`sxh config edit`, and check it with `sxh config validate`
([Configuration, Quick start](configuration.md#quick-start)). For an
OpenAI-compatible endpoint:

```sh
sxh config init --provider-type openai --provider-url http://localhost:4000/v1 \
    --api-key-env LLM_KEY --model gpt-6-luna
```

## Start a session

Open a terminal in the project you want to work on:

```sh
cd /path/to/your/project
sxh
```

`sxh` starts the daemon on demand and opens the terminal client. Enter a
request such as `Explain the structure of this repository`. Review and
respond to any permission requests before the agent proceeds. You can also
start with a prompt or use headless mode:

```sh
sxh "explain this repository"
sxh -p "list the TODOs"
```

Headless mode prints the response and exits; it exits with code 11 if an
approval is pending. See [Permissions](permissions.md) for policy details.

### Run a source build against another workspace

After `make build` in the sxh checkout, run the binary directly and point it
at the project and daemon configuration you want to use:

```sh
/path/to/sxh/bin/sxh --daemon-settings /path/to/daemon-settings.json --workspace /path/to/project
```

Alternatively, export `SXH_DAEMON_SETTINGS=/path/to/daemon-settings.json`
(a settings file for a daemon of its own: `providers`, `daemon.dataDir`,
`daemon.socket`), change into the
project directory, and run `/path/to/sxh/bin/sxh`. The workspace defaults to
the current directory. The client looks for `sxh-daemon` beside itself and
starts it when needed. Use the same configuration for daemon commands, for
example `sxh daemon status` and `sxh daemon stop`, so they address the intended
socket. See [Configuration](configuration.md#the-files).

## Return to work

The daemon owns the sessions, so closing the terminal client does not stop
them. From the same project directory, `sxh -c` continues the latest session;
`sxh --resume <id>` reattaches to a particular session. Use `sxh session list`
to list sessions and `sxh daemon status` to check the daemon. `sxh --help`
lists client flags and commands.

## Configure a compatible endpoint

To use an OpenAI-compatible server, create `~/.sxh/settings.json`
(or `$SXH_CONFIG_DIR/settings.json` when that variable is set):

```json
{
  "model": "main/your-model",
  "providers": {
    "main": {
      "type": "openai",
      "baseUrl": "http://localhost:4000/v1",
      "apiKeyEnv": "OPENAI_API_KEY",
      "discoverModels": true
    }
  }
}
```

A provider needs a model: `discoverModels` lists the endpoint's
`/models`; without it name the models (`"models": ["your-model"]`) or a
default (`"model": "your-model"`). Give sxh the key: export the named
variable in the shell you start `sxh` from (a session uses the key
variables of the shell that started it, as Claude Code does; no
restart), or store the key with `sxh auth set main` (the macOS
Keychain, the Linux secret service or `~/.sxh/credentials.json`; no
restart needed). `sxh auth status` and
`sxh doctor` show where each provider's key comes from
([API keys and the daemon](configuration.md#api-keys-and-the-daemon)). The same file takes several
providers, models listed by the endpoint or by you, aliases and key
helpers: see [Writing sxh configuration](configuration.md), the guide to
every settings file, and [its provider examples](configuration.md#providers).

If `sxh` cannot be found, check your `PATH` as described in the installation
guide. If prompts are refused because no provider is configured, check the
key or configuration and restart the daemon. The daemon log is normally
`~/.sxh/daemon.log`. To extend the agent with reusable
instructions, see [Adding skills](adding-skills.md).
For more diagnostic steps, see [Troubleshooting](troubleshooting.md).
