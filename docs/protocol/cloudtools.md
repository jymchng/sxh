# Protocol: PushNotification, artifact pages, DesignSync

Status: **implemented**. Claude Code 2.1.337's `PushNotification`,
`Artifact` and `DesignSync` tools on backends sxh reaches itself: sxh
sends nothing to Anthropic and has no claude.ai account link. User
guide: [configuration.md](../configuration.md) ("Push notifications",
"Artifacts", "DesignSync"). Packages: `internal/push`, `internal/pages`,
`internal/design`; modules `push`, `pages`, `design`; routes
`internal/server/routes_{push,pages,design}.go`.

Capability strings (`runtime.capabilities.features`):

| Feature | Methods / behaviour |
|---|---|
| `push_notifications` | `session.presence`; the `PushNotification` tool and "Push when actions required" |
| `artifact_pages` | `page.list`, `page.get`, `page.delete`, `page.comment.list`, `page.comment.add`; the pages at `/artifact/<id>/` on the HTTP transport |
| `design_sync_local` | `design.project.list`; the `DesignSync` tool on a local store |

## Presence: `session.presence`

A client reports whether its user is at the terminal, so
`PushNotification` and "Push when actions required" skip a push while
the user is present (Claude Code's check: terminal focus when known,
else a key press in the last 60 seconds).

Params: `session_id` (required), `focused` (bool, optional: the
terminal's focus when the terminal reports it), `interacted` (bool: the
user pressed a key or pasted now). Result: `{}`. Role: controller
transport, no attachment role. The daemon keeps the presence per client
and merges the clients still attached to the session. The TUI reports
on attach, on focus and blur, and on key presses (at most every 10 s).

## Artifact pages

The `Artifact` tool publishes to `<data_dir>/pages/<id>/` (`meta.json`,
`files/`, `comments.json`, `db/`). An id is a random UUID v4: the link is
the access key.

### HTTP: `/artifact/<id>/...`

Served by the HTTP transport (`daemon.http.enabled`) ahead of the
protocol's bearer token: a browser opening a link carries none. The
`Host` check stays (DNS rebinding); a `Host` outside loopback and
`allowedHosts` gets `403`. Unknown ids get `404`.

| Path | Methods | Meaning |
|---|---|---|
| `/artifact/<id>/` | GET | the page (`index.html`); `/artifact/<id>` redirects here |
| `/artifact/<id>/<path>` | GET | a published file |
| `/artifact/<id>/_db/<collection>` | GET | list documents (`?limit=&cursor=`) |
| `/artifact/<id>/_db/<collection>/<doc>` | GET, PUT, PATCH, DELETE | read, set, merge (`{"__delete__":true}` removes a field), remove |
| `/artifact/<id>/_comments` | GET, POST | threads; POST `{text, author?, thread_id?, path?, anchor?, send_to_claude?}` |

Every page response carries `Content-Security-Policy` with Claude
Code's CDN allow-list, `connect-src 'self'` and
`sandbox allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox`
(no `allow-same-origin`: a page cannot read the daemon's origin), plus
`X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`,
`Cache-Control: no-store` and `X-Robots-Tag: noindex`. `_db` and
`_comments` answer CORS `*` (the sandboxed page has an opaque origin).
`data/users/me/...` collections map to the single local user.

### `page.list`

Params: `session_id` (optional: links follow that session's
`artifacts` setting). Result: `{pages: [PageDTO], available}`, most
recent first; `available` is true when sxh can serve that session's
pages (the HTTP transport, or `artifacts.publishDir`/`baseUrl`); the TUI
shows the /config Artifacts row only then, as Claude Code shows it only
once the feature is available.
`PageDTO`: `id`, `url`, `title`, `description?`, `icon?`, `version`,
`created_at`, `updated_at`, `session_id?`, `files?`. Role: controller
transport.

### `page.get`

Params: `id` or `url`, `session_id?`. Result: `PageDTO` with `files`.
Errors: -32004 `no such artifact`.

### `page.delete`

Params: `id` or `url`, `publish_dir?` (also remove the static copy).
Result: `{deleted: true}`. Role: admin transport.

### `page.comment.list`

Params: `id` or `url`. Result: `{threads: [Thread]}`. A thread: `id`,
`path?`, `anchor?`, `activated`, `resolved`, `resolved_by?`, `comments`
(`id`, `author`, `text`, `at`, `sent_to_claude?`).

### `page.comment.add`

Params: `id` or `url`, `text`, `author?`, `thread_id?` (reply; else a
new thread), `path?`, `anchor?`, `send_to_claude?` (activates the thread
for Claude, as does `@claude` in the text), `reopen?` (with `thread_id`
and no text: reopen a resolved thread). Result: the thread.

## DesignSync: `design.project.list`

Params: `session_id` (required). Result: `{enabled, dir, projects}`:
whether the session's `designSync` setting turns DesignSync on, its
store folder, and the projects (`projectId`, `name`, `type`,
`ownerDisplayName`, `createdAt`, `updatedAt`). Role: observer.

The store: `<dir>/<projectId>/project.json`, `files/<path>`,
`assets.json`.
