// Package netx is the one place where sxh builds outbound HTTP clients.
// Every request sxh itself sends over the network (model providers, model
// discovery, remote MCP servers and their OAuth endpoints, the sandbox
// proxy's upstream) goes through a transport made here, so proxy, TLS and
// timeout settings apply everywhere alike.
//
// The behaviour follows Claude Code's enterprise network configuration
// (https://code.claude.com/docs/en/network-config); docs/cc-parity/networking.md
// records every item with its evidence.
//
// # Proxy
//
// One proxy serves every request: the first non-empty value of
// https_proxy, HTTPS_PROXY, http_proxy, HTTP_PROXY (Claude Code's order),
// else the daemon configuration's network.proxy. A value without a scheme
// ("proxy:8080") is read as http://proxy:8080. Only http:// and https://
// proxies are accepted. A SOCKS proxy in the environment is refused
// request by request with Claude Code's text ("The proxy setting
// (HTTPS_PROXY or ALL_PROXY) is not an http or https URL, so this request
// was not sent."), and so is a host:port value when
// CLAUDE_CODE_DISABLE_PROXY_SCHEME_REPAIR is set; network.proxy of the
// daemon configuration is checked at start-up. Credentials in the URL
// (http://user:pass@proxy:8080) are sent as Basic proxy authorization.
// ALL_PROXY is not read.
//
// NO_PROXY and no_proxy are both read (joined when they differ), then
// network.no_proxy. Entries are separated by commas or white space:
//
//   - "*" bypasses the proxy for every request;
//   - "example.com" matches that host only;
//   - ".example.com" and "*.example.com" match example.com and its
//     subdomains;
//   - "host:port" matches that host on that port only (the default port
//     is 443 for https and wss, 80 otherwise);
//   - an IP address or a CIDR block ("10.0.0.0/8", "fd00::/8") matches
//     destinations written as IP addresses in it.
//
// Loopback destinations are proxied like any other host unless NO_PROXY
// names them (Claude Code's model client does the same), except WebSocket
// connections, which never go to loopback through the proxy.
//
// # TLS
//
// Server certificates are checked against the system trust store
// (SSL_CERT_FILE and SSL_CERT_DIR are honoured by Go) plus the PEM file
// named by SXH_EXTRA_CA_CERTS or NODE_EXTRA_CA_CERTS. A client
// certificate for mutual TLS comes from SXH_CLIENT_CERT / SXH_CLIENT_KEY
// / SXH_CLIENT_KEY_PASSPHRASE or Claude Code's CLAUDE_CODE_CLIENT_CERT /
// CLAUDE_CODE_CLIENT_KEY / CLAUDE_CODE_CLIENT_KEY_PASSPHRASE; the files are
// re-read when they change, so a rotated pair is used from the next
// connection. NODE_TLS_REJECT_UNAUTHORIZED=0 (or
// SXH_TLS_REJECT_UNAUTHORIZED=0) turns certificate verification off, with
// a warning in the log.
package netx
