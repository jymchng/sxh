# sandbox.network.deny, ask and allow on Linux (OWN-112)

Claude Code 2.1.354, `claude -p` offline with the parity stub; hosts end
in `.test`, so `502 Bad Gateway` means the proxy let the request through
and `403` with `host is on the deny list` or `user denied` means it did
not. `enabled` and `allowAllUnixSockets` are set (this machine does not
allow the seccomp step).

- `nw1.txt`: each form of an entry, all hosts but i, f and z also in
  `allowedDomains`. A whole domain under `deny` is refused; an entry with
  `path` or `access` closes nothing; `ask` changes nothing, for a whole
  domain either; `allow` opens nothing (the user is asked as for any
  host).
- `nw-n1.txt`: `deny` is a string, not a list: it counts.
- `nw-n2.txt`: an entry without a domain: every host is refused.
- `nw-n3.txt`, `nw-n5.txt`: an unknown key, or `access: "read"`: the
  domain is refused as a whole.
- `nw-n4.txt`: `http://a.test/` counts for a.test.
- `nw-pj.txt`: the project's settings file: `deny` counts, `ask` and
  `allow` do not.

Not measured: macOS, where by the schema's words rules on some requests,
`ask`, `allow` and `yesCovers` work.
