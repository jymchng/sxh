# Invalid values in managed settings, beyond `sandbox`

Claude Code 2.1.346, Linux, measured 2026-12-13 with
`claude --managed-settings '<json>' doctor` (the parent managed tier;
`/etc/claude-code` cannot be written here). Template home copy, no model
call. The lines kept are those of "Invalid settings" that start with
`- parent managed settings › `.

The code is in the 2.1.337 bundle (`policyTolerantSettingsSchema`,
functions `Dp`, `bo`, `k_l`, `cn`, `Li`, `zi`, tables `Tp` and `ZFi`):
a managed source is never skipped for a schema error. Every value is
read alone, in the way that cannot loosen the policy.

## Files

- `all-keys-input.json`: every key of sxh's schema table that comes from
  Claude Code, set to `[[1]]` (invalid for every type but a list).
- `all-keys-doctor.txt`: the 239 lines `claude doctor` printed for it.

## Rules read from the output

| Kind | Reading | Message |
| --- | --- | --- |
| a top-level lock | its restrictive value | `"<key>" was present but invalid; treating it as <value> (its restrictive value) until it is fixed.` |
| a lock inside a block | its restrictive value | `"<member>" was present but invalid (expected boolean); treating it as <value>, its restrictive value, until it is fixed.` |
| a block that is not an object | every lock of it restrictive | `"<block>" was present but not an object; treating its locks as their restrictive values (<names>) until it is fixed.` |
| another member of a block | ignored | `"<member>" was present but invalid (<why>) and was ignored; it cannot take effect until it is fixed.` |
| one entry of a block's list | dropped alone | `<block>.<member>[<i>]: Invalid entry was ignored (expected string); it cannot take effect until it is fixed.` |
| `permissions.defaultMode` | `"default"` | `"defaultMode" was present but invalid (expected "acceptEdits" or "auto" or "bypassPermissions" or "default" or "dontAsk" or "plan"); treating it as "default" until it is fixed.` |
| an allowlist | the empty allowlist | `"<key>" was present but invalid; enforcing an empty allowlist (<what>) until it is fixed.`; with entries: `<key>[<i>]: Invalid entry was ignored: <zod message>`, then `Every entry of "<key>" was invalid; enforcing an empty allowlist (<what>) until it is fixed.` |
| any other field | ignored | `Failed schema validation. This field was ignored.` |

Top-level locks and their restrictive values: `syncClaudeAiSkills`,
`syncClaudeAiPlugins`, `enableAllProjectMcpServers`, `enableArtifact`,
`enableWorkflows`, `skipWebFetchPreflight`, `responseComparisonEnabled`,
`channelsEnabled`, `skipDangerousModePermissionPrompt`,
`skipWorkflowUsageWarning`, `autoContinueAtUsageLimit`,
`fileCheckpointingEnabled`, `remoteControlAtStartup`,
`autoUploadSessions`, `skipAutoPermissionPrompt`, `useAutoModeDuringPlan`
false; `enforceAvailableModels`, `disableClaudeAiConnectors`,
`disableBundledSkills`, `disableDirectMcpSkills`, `disableAgentView`,
`disableRemoteControl`, `disableWorkflows`, `disableArtifact`,
`disableSkillShellExecution`, `disableWindowsBashCommandSplit`,
`allowManagedHooksOnly`, `allowManagedPermissionRulesOnly`,
`allowManagedMcpServersOnly`, `disableLocalMcpServers`,
`disableCommandPluginSources`, `disableSideloadFlags`,
`fastModePerSessionOptIn`, `isolatePeerMachines` true;
`availableModelsMatch` "exact"; `feedbackDrafts` "off";
`disableAutoMode`, `disableDeepLinkRegistration` "disable";
`strictPluginOnlyCustomization` true (`… treating it as true (skills,
agents, hooks and MCP servers load from managed settings and plugins
only) until it is fixed.`).

Blocks and their locks: `permissions` (`disableBypassPermissionsMode`
"disable", `blockReadsOutsideWorkingDirectories` true,
`blockWritesOutsideWorkingDirectories` true, `disableAutoMode`
"disable", `denyInsteadOfPrompting` true, `webFetchAllowRulesSkipAsk`
false), `autoMode` (`classifyAllShell` true), `worktree` (`bgIsolation`
"worktree"), `remoteTools` (`allowUnattendedServing`,
`allowWithoutSandbox` false), `attribution` (`sessionUrl` false),
`sandbox` (see ../managed-sandbox-invalid).

Allowlists (`<what>`): `availableModels` (only the default model is
available), `allowedMcpServers` (no MCP servers admitted),
`allowedHttpHookUrls` (no HTTP hooks may run), `httpHookAllowedEnvVars`
(no environment variables may be interpolated into HTTP hook headers),
`strictKnownMarketplaces` (no marketplaces admitted), `allowedProviders`
(no API provider may be used, so Claude Code will not start on this
machine), `allowedChannelPlugins` (no channel plugins admitted).

Other readings: `deniedModels` (`… was present but is not a list of
model names, so it was ignored and blocks no models until it is
fixed.`), `deniedMcpServers` and `blockedMarketplaces` (`… was present
but invalid and was dropped; its entries cannot be enforced until it is
fixed.`), `forceLoginOrgUUID` (`… no organization is permitted to log in
until it is fixed.`), `gatewayInternalNetworks` (`… gateway sign-in
governed by this source is refused until it is fixed.`),
`enabledPlugins` (`… (not a map of plugin ids) and was ignored; no
plugin is force-enabled or blocked by it until it is fixed.`; one entry:
`enabledPlugins.<id>: Invalid entry was ignored: the value must be true,
false, or a list of version constraints. This plugin is neither
force-enabled nor blocked until it is fixed.`), `availableModels`
entries (`"availableModels" contained a non-string entry (5); the entry
was ignored.`), `allowedMcpServers[]` entries (`Invalid entry was
ignored: failed validation`).

No line at all for an invalid `theme`, `editorMode`, `effortLevel`,
`maxEffortLevel`, `forceLoginMethod`, `teammateMode`, `xaaIdp`,
`managedMcpServers` (a number) or `crossSessionInbound`.

## Withheld grants

When a restricting member of a block cannot be read, the granting
members of the same block are withheld (bundle 2.1.337 `Tp`):

| Block | Restrictions | Grants | A dropped entry withholds |
| --- | --- | --- | --- |
| `permissions` | `deny`, `ask` | `allow`, `additionalDirectories`, `defaultMode` | no |
| `autoMode` | `soft_deny`, `hard_deny`, `deny` | `allow`, `environment` | yes |
| `sandbox.network` | `deniedDomains` | `allowedDomains` | yes |
| `sandbox.filesystem` | `denyWrite`, `denyRead` | `allowWrite`, `allowRead` | yes |

Measured:

    {"permissions":{"deny":["Bash(rm:*)",5],"ask":7,"allow":["Bash(ls)"],"additionalDirectories":["/x",3],"defaultMode":"acceptEdits"},
     "autoMode":{"soft_deny":["a",5],"allow":["b"],"environment":["c"]}}

    permissions.deny: Non-string value in deny array was removed
    permissions.ask: "ask" was present but invalid (expected array) and was ignored; it cannot take effect until it is fixed.
    permissions.additionalDirectories[1]: Invalid entry was ignored (expected string); it cannot take effect until it is fixed.
    permissions.allow: "allow" was withheld because "ask" in the same block could not be read; it takes effect again once that is fixed.
    permissions.additionalDirectories: "additionalDirectories" was withheld because "ask" in the same block could not be read; it takes effect again once that is fixed.
    permissions.defaultMode: "defaultMode" was withheld because "ask" in the same block could not be read; treating it as "default" until that is fixed.
    autoMode.soft_deny[1]: Invalid entry was ignored (expected string); it cannot take effect until it is fixed.
    autoMode.allow: "allow" was withheld because an entry of "soft_deny" in the same block could not be read; it takes effect again once that is fixed.
    autoMode.environment: "environment" was withheld because an entry of "soft_deny" in the same block could not be read; it takes effect again once that is fixed.

`"defaultMode":"plan"` beside an unreadable `deny` gets no line: the
modes that grant nothing (`default`, `dontAsk`, `plan`) stay.

A permission list whose entries are all non-strings (`"deny":[[1],{"a":1}]`)
cannot be read: `"deny" was present but invalid (0: expected string) and
was ignored; …`, and `allow` is withheld. With one string among them
(`"ask":["Bash(x)",[2]]`) only `Non-string value in ask array was
removed` is printed.

    {"sandbox":{"network":{"deniedDomains":5,"allowedDomains":["a.example"]},
     "filesystem":{"denyRead":["/x",5],"denyWrite":7,"allowWrite":["/w"],"allowRead":["/r"]}}}

    sandbox.network.allowedDomains: "allowedDomains" was withheld because "deniedDomains" in the same block could not be read; it takes effect again once that is fixed.
    sandbox.filesystem.allowWrite: "allowWrite" was withheld because "denyWrite" and an entry of "denyRead" in the same block could not be read; it takes effect again once that is fixed.
    sandbox.filesystem.allowRead: (the same)

## sxh

`internal/settings/managed_tolerant.go` (`tolerateManaged`, called for
the managed files and the parent tier by `parseAs`),
`internal/config/sandboxrepair.go` (`sandboxGrants`); tests
`TestManagedInvalidValuesAreReadOneByOne`,
`TestRepairManagedSandboxWithholdsGrants`. sxh prints "sxh" for "Claude
Code" in the `allowedProviders` sentence (OWN-019), and gives the
generic "Failed schema validation. This field was ignored." line for the
keys Claude Code prints nothing for.
