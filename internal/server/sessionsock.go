package server

// Session sockets (feature session_sockets): one Unix socket per open
// session, served by the daemon beside its control socket, so the
// traffic of one session never waits behind another's on a shared
// connection. Contract: docs/protocol/transport.md "Session sockets";
// the Claude Code comparison: docs/cc-parity/session-sockets.md.
//
// Life of a session socket:
//   - opened by session.attach (any connection) on a session that is
//     not archived; the result carries socket_path and socket_token;
//   - closed when the session is archived or deleted, when nobody has
//     been connected to it for the idle timeout, and at daemon stop;
//   - kept across a daemon restart: a planned restart hands the
//     listening socket to the next daemon (handover.go), and a daemon
//     starting after a crash binds the socket of every session that is
//     still open again, at the same path with the same token (from its
//     key file), so clients reconnect where they were;
//   - stale sockets, key files and registry files of sessions that are
//     no longer open are reaped when the daemon starts.
//
// A session socket speaks the control socket's protocol, but the first
// line must be runtime.auth with the session's token (or a configured
// auth token), and every request must name the session it serves.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/permissions"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/version"
)

// FeatureSessionSockets is advertised in runtime.capabilities when the
// daemon serves session sockets.
const FeatureSessionSockets = "session_sockets"

// Session socket defaults.
const (
	// DefaultSessionSocketIdle closes a session socket nobody has been
	// connected to for this long.
	DefaultSessionSocketIdle = 60 * time.Second
	// DefaultFirstLineDeadline closes a session socket connection that
	// sent no complete line in time (Claude Code: 30 s).
	DefaultFirstLineDeadline = 30 * time.Second
	// sessionSocketCheck is how often open sockets are checked (idle,
	// archived, deleted) and their registry files refreshed.
	sessionSocketCheck = 2 * time.Second
)

// SessionSocketOptions configure EnableSessionSockets.
type SessionSocketOptions struct {
	// RuntimeDir is the daemon's runtime directory (sockets go in its
	// s/ folder); Resolve is the input of the temp fallback.
	RuntimeDir string
	Resolve    runtimedir.Options
	// RegistryDir holds the session registry files and key files
	// (<data_dir>/sessions); "" disables them.
	RegistryDir string
	// Idle overrides DefaultSessionSocketIdle; FirstLine overrides
	// DefaultFirstLineDeadline; Check overrides the check interval.
	Idle, FirstLine, Check time.Duration
	// Inherited are the session sockets an earlier daemon handed over
	// at a planned restart (handover.go): they keep serving at their
	// path with their token.
	Inherited []InheritedSocket
}

// InheritedSocket is a session socket received from an earlier daemon.
type InheritedSocket struct {
	SessionID, Path, Token string
	StartedAt              time.Time
	Listener               net.Listener
}

// SessionSockets serves the session sockets of a daemon.
type SessionSockets struct {
	srv  *Server
	opts SessionSocketOptions
	dir  string // the verified socket folder

	mu      sync.Mutex
	socks   map[string]*sessionSock // by session id
	stopped bool
	frozen  bool // handing over to a successor daemon: no socket opens or closes
	stop    chan struct{}
	done    chan struct{}
	shuts   sync.WaitGroup // sockets being shut by Close
}

type sessionSock struct {
	id, short  string
	path, key  string // socket path; key file ("" without registry)
	token      string
	t          *UnixTransport
	conns      int
	idleSince  time.Time
	startedAt  time.Time
	lastStatus string
}

// SessionSocketInfo is what a client needs to use a session socket.
type SessionSocketInfo struct {
	Path  string
	Token string
}

// EnableSessionSockets turns session sockets on: it settles their folder
// (reaping what an earlier run left) and starts the checker. Without a
// usable folder it returns the error and the daemon serves the control
// socket only.
func (s *Server) EnableSessionSockets(o SessionSocketOptions) (*SessionSockets, error) {
	if o.Idle <= 0 {
		o.Idle = DefaultSessionSocketIdle
	}
	if o.FirstLine <= 0 {
		o.FirstLine = DefaultFirstLineDeadline
	}
	if o.Check <= 0 {
		o.Check = sessionSocketCheck
	}
	res, err := runtimedir.ResolveSessionDir(o.RuntimeDir, o.Resolve)
	for _, r := range res.Refused {
		s.log.Warn("session socket directory refused: "+r.Message(), "dir", r.Dir, "kind", r.Kind)
	}
	if err != nil {
		CloseInherited(o.Inherited)
		return nil, err
	}
	ss := &SessionSockets{srv: s, opts: o, dir: res.Dir, socks: map[string]*sessionSock{}, stop: make(chan struct{}), done: make(chan struct{})}
	// The server knows its session sockets before the first of them
	// serves: a socket taken over from the previous daemon has clients
	// waiting, and their requests read both fields at once.
	s.socks = ss
	s.firstLine = o.FirstLine
	ss.adopt(o.Inherited)
	ss.rebind()
	ss.reap()
	go ss.loop()
	return ss, nil
}

// Dir is the folder of the session sockets.
func (ss *SessionSockets) Dir() string { return ss.dir }

func (s *Server) firstLineDeadline() time.Duration {
	if s.firstLine > 0 {
		return s.firstLine
	}
	return DefaultFirstLineDeadline
}

// Open returns the session's socket, starting it when it is not open.
func (ss *SessionSockets) Open(ctx context.Context, sessionID string) (SessionSocketInfo, error) {
	sess, err := ss.srv.app.SessionGet(ctx, sessionID)
	if err != nil {
		return SessionSocketInfo{}, err
	}
	if sess.Status == session.Archived {
		return SessionSocketInfo{}, errors.New("session is archived")
	}
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if so := ss.socks[sessionID]; so != nil && !ss.stopped {
		return SessionSocketInfo{Path: so.path, Token: so.token}, nil
	}
	if ss.stopped || ss.frozen {
		return SessionSocketInfo{}, errors.New("session sockets are stopped")
	}
	so, err := ss.start(sess)
	if err != nil {
		ss.srv.log.Warn("session socket not opened", "session_id", sessionID, "err", err)
		return SessionSocketInfo{}, err
	}
	ss.socks[sessionID] = so
	return SessionSocketInfo{Path: so.path, Token: so.token}, nil
}

// Path returns the socket path of an open session ("" when closed).
func (ss *SessionSockets) Path(sessionID string) string {
	if ss == nil {
		return ""
	}
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if so := ss.socks[sessionID]; so != nil {
		return so.path
	}
	return ""
}

// Close closes the sockets of the given sessions (archived, deleted).
// It returns at once: a request served on one of these sockets (an
// archive sent there) must be able to answer while its socket stops.
func (ss *SessionSockets) Close(ids ...string) {
	if ss == nil {
		return
	}
	ss.mu.Lock()
	var list []*sessionSock
	for _, id := range ids {
		if so := ss.socks[id]; so != nil {
			delete(ss.socks, id)
			list = append(list, so)
		}
	}
	ss.mu.Unlock()
	for _, so := range list {
		ss.shuts.Add(1)
		go func(so *sessionSock) {
			defer ss.shuts.Done()
			ss.shut(so)
		}(so)
	}
}

// Stop closes every session socket and removes its files and the folder
// when empty (daemon stop).
func (ss *SessionSockets) Stop() {
	ss.mu.Lock()
	if ss.stopped {
		ss.mu.Unlock()
		return
	}
	ss.stopped = true
	list := make([]*sessionSock, 0, len(ss.socks))
	for _, so := range ss.socks {
		list = append(list, so)
	}
	ss.socks = map[string]*sessionSock{}
	ss.mu.Unlock()
	close(ss.stop)
	<-ss.done
	for _, so := range list {
		ss.shut(so)
	}
	ss.shuts.Wait()
	_ = os.Remove(ss.dir) // only when empty
}

// start binds the session's socket. Called with ss.mu held.
func (ss *SessionSockets) start(sess *session.Session) (*sessionSock, error) {
	short := runtimedir.SessionShort(sess.ID)
	path, err := ss.freePath(short, sess.ID)
	if err != nil {
		return nil, err
	}
	return ss.bind(sess, path, randHex(16), time.Now(), nil)
}

// bind serves a session socket at path with token: on ln when given (a
// socket handed over by an earlier daemon), else on a new socket bound
// there. Called with ss.mu held.
func (ss *SessionSockets) bind(sess *session.Session, path, token string, startedAt time.Time, ln net.Listener) (*sessionSock, error) {
	so := &sessionSock{id: sess.ID, short: runtimedir.SessionShort(sess.ID), path: path, token: token, startedAt: startedAt, idleSince: time.Now()}
	t := NewUnixTransport(ss.srv, path)
	t.scope, t.token = sess.ID, so.token
	t.onConn = func(delta int) { ss.conn(so, delta) }
	var err error
	if ln != nil {
		err = t.StartListener(ln)
	} else {
		err = t.Start()
	}
	if err != nil {
		return nil, err
	}
	so.t = t
	if ss.opts.RegistryDir != "" {
		if err := ss.writeKey(so); err != nil {
			ss.srv.log.Warn("session key file not written", "session_id", sess.ID, "err", err)
		}
		ss.writeRegistry(so, sess)
	}
	ss.srv.log.Info("session socket listening", "session_id", sess.ID, "socket", path)
	return so, nil
}

// freePath picks the socket path of a session: <dir>/<short>.sock, or a
// moved-aside <short>-<8 hex>.sock when that name is held by a live
// socket (another session with the same short name) or by a file that
// is not a socket. Dead moved-aside siblings are reaped. Called with
// ss.mu held.
func (ss *SessionSockets) freePath(short, id string) (string, error) {
	ss.reapSiblings(short)
	main := filepath.Join(ss.dir, short+".sock")
	if ss.usable(main) {
		return main, nil
	}
	for i := 0; i < 8; i++ {
		p := filepath.Join(ss.dir, short+"-"+randHex(4)+".sock")
		if ss.usable(p) {
			return p, nil
		}
	}
	return "", fmt.Errorf("no free socket name for session %s in %s", id, ss.dir)
}

// usable reports whether a socket can be bound at p: nothing is there,
// or a socket nobody answers on within 250 ms (removed here).
func (ss *SessionSockets) usable(p string) bool {
	for _, so := range ss.socks {
		if so.path == p {
			return false
		}
	}
	fi, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil || fi.Mode()&os.ModeSocket == 0 || liveWithin(p, 250*time.Millisecond) {
		return false
	}
	return os.Remove(p) == nil
}

// reapSiblings removes dead moved-aside sockets of a short name.
func (ss *SessionSockets) reapSiblings(short string) {
	matches, _ := filepath.Glob(filepath.Join(ss.dir, short+"-*.sock"))
	for _, p := range matches {
		owned := false
		for _, so := range ss.socks {
			owned = owned || so.path == p
		}
		if !owned {
			removeIfDeadSocket(p)
		}
	}
}

// reap removes what an earlier run left: dead sockets in the folder, and
// key and registry files of this daemon's folder whose socket is gone.
func (ss *SessionSockets) reap() {
	ss.mu.Lock()
	owned := map[string]bool{}
	for _, so := range ss.socks {
		owned[so.path] = true
	}
	ss.mu.Unlock()
	entries, _ := os.ReadDir(ss.dir)
	for _, e := range entries {
		if p := filepath.Join(ss.dir, e.Name()); strings.HasSuffix(e.Name(), ".sock") && !owned[p] {
			removeIfDeadSocket(p)
		}
	}
	if ss.opts.RegistryDir == "" {
		return
	}
	entries, _ = os.ReadDir(ss.opts.RegistryDir)
	for _, e := range entries {
		name := e.Name()
		p := filepath.Join(ss.opts.RegistryDir, name)
		switch {
		case strings.HasSuffix(name, ".json"):
			var r struct {
				SocketPath string `json:"socket_path"`
			}
			raw, err := os.ReadFile(p)
			if err == nil && json.Unmarshal(raw, &r) == nil && r.SocketPath != "" && !owned[r.SocketPath] && !liveWithin(r.SocketPath, 250*time.Millisecond) {
				_ = os.Remove(p)
			}
		case strings.HasSuffix(name, ".key"):
			var r struct {
				SocketPath string `json:"socket_path"`
			}
			raw, err := os.ReadFile(p)
			if err == nil && json.Unmarshal(raw, &r) == nil && !owned[r.SocketPath] && !liveWithin(r.SocketPath, 250*time.Millisecond) {
				_ = os.Remove(p)
			}
		}
	}
}

func removeIfDeadSocket(p string) {
	fi, err := os.Lstat(p)
	if err != nil || fi.Mode()&os.ModeSocket == 0 || liveWithin(p, 250*time.Millisecond) {
		return
	}
	_ = os.Remove(p)
}

// liveWithin reports whether something accepts connections at p within
// timeout (Claude Code probes a taken messaging socket for 250 ms).
func liveWithin(p string, timeout time.Duration) bool {
	if p == "" {
		return false
	}
	c, err := net.DialTimeout("unix", p, timeout)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// conn counts the connections of a socket.
func (ss *SessionSockets) conn(so *sessionSock, delta int) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	so.conns += delta
	if so.conns <= 0 {
		so.conns = 0
		so.idleSince = time.Now()
	}
}

// shut stops one socket and removes its files.
func (ss *SessionSockets) shut(so *sessionSock) {
	if so.t != nil {
		_ = so.t.Stop(context.Background())
	}
	// A socket reopened at the same path (the session attached again
	// while this one stopped) owns the key and registry files now.
	ss.mu.Lock()
	reopened := false
	for _, cur := range ss.socks {
		reopened = reopened || cur.path == so.path
	}
	ss.mu.Unlock()
	if reopened {
		ss.srv.log.Info("session socket closed", "session_id", so.id, "socket", so.path)
		return
	}
	if so.key != "" {
		_ = os.Remove(so.key)
	}
	if ss.opts.RegistryDir != "" {
		_ = os.Remove(ss.registryPath(so))
	}
	ss.srv.log.Info("session socket closed", "session_id", so.id, "socket", so.path)
}

// loop closes idle sockets and those of archived or deleted sessions,
// and refreshes the registry files.
func (ss *SessionSockets) loop() {
	defer close(ss.done)
	tick := time.NewTicker(ss.opts.Check)
	defer tick.Stop()
	for {
		select {
		case <-ss.stop:
			return
		case <-tick.C:
			ss.check()
		}
	}
}

func (ss *SessionSockets) check() {
	ss.mu.Lock()
	if ss.frozen {
		ss.mu.Unlock()
		return
	}
	list := make([]*sessionSock, 0, len(ss.socks))
	for _, so := range ss.socks {
		list = append(list, so)
	}
	ss.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var closing []string
	for _, so := range list {
		sess, err := ss.srv.app.SessionGet(ctx, so.id)
		ss.mu.Lock()
		idle := so.conns == 0 && time.Since(so.idleSince) >= ss.opts.Idle
		ss.mu.Unlock()
		if err != nil || sess.Status == session.Archived || idle {
			closing = append(closing, so.id)
			continue
		}
		if ss.opts.RegistryDir != "" {
			ss.writeRegistry(so, sess)
		}
	}
	ss.Close(closing...)
}

// ---- registry and key files ----
//
// Claude Code keeps ~/.claude/sessions/<pid>.json (pid, sessionId, cwd,
// startedAt, version, kind, messagingSocketPath, name, status,
// updatedAt, ...) and <pid>.<sha256 of the socket path>.key (0600)
// holding the peer token. sxh keeps <data_dir>/sessions/<short>.json and
// <short>.<sha256 of the socket path>.key the same way.

func (ss *SessionSockets) registryPath(so *sessionSock) string {
	return filepath.Join(ss.opts.RegistryDir, filepath.Base(strings.TrimSuffix(so.path, ".sock"))+".json")
}

func (ss *SessionSockets) writeKey(so *sessionSock) error {
	if err := os.MkdirAll(ss.opts.RegistryDir, 0o700); err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(so.path))
	p := filepath.Join(ss.opts.RegistryDir, filepath.Base(strings.TrimSuffix(so.path, ".sock"))+"."+hex.EncodeToString(sum[:])+".key")
	raw, _ := json.Marshal(map[string]any{"token": so.token, "session_id": so.id, "socket_path": so.path, "pid": os.Getpid()})
	if err := writePrivate(p, raw); err != nil {
		return err
	}
	so.key = p
	return nil
}

// registryStatus maps a session onto Claude Code's registry status:
// busy (a turn runs), waiting (an approval is pending; waiting_for
// says what), idle.
func (ss *SessionSockets) registryStatus(ctx context.Context, sess *session.Session) (status, waitingFor string) {
	if pend, err := ss.srv.app.ApprovalsList(ctx, sess.ID, "PENDING"); err == nil && len(pend) > 0 {
		if pend[0].Tool == permissions.SandboxNetworkTool {
			return "waiting", "sandbox"
		}
		return "waiting", "approval"
	}
	// An MCP server's input request: Claude Code's "input needed".
	if e, ok := ss.srv.app.Module("interactions").(interface {
		PendingElicitation(context.Context, string) (string, bool)
	}); ok {
		if _, waiting := e.PendingElicitation(ctx, sess.ID); waiting {
			return "waiting", "input needed"
		}
	}
	if sess.Status == session.Active {
		return "busy", ""
	}
	return "idle", ""
}

// registryWaitingFor gives the registry's two keys for what a waiting
// session waits for: sxh's waiting_for and Claude Code's waitingFor
// (2.1.337, its table dxn: "permission prompt", "sandbox request",
// "input needed", ...).
func registryWaitingFor(waiting string) (sxhValue, ccValue string) {
	switch waiting {
	case "sandbox":
		// The sandbox proxy asks about a host.
		return "approval", "sandbox request"
	case "input needed":
		// An MCP server's input request.
		return waiting, "input needed"
	}
	return waiting, "permission prompt"
}

func (ss *SessionSockets) writeRegistry(so *sessionSock, sess *session.Session) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	status, waiting := ss.registryStatus(ctx, sess)
	key := status + "|" + waiting + "|" + sess.Name + "|" + sess.WorkspacePath
	if key == so.lastStatus {
		return
	}
	so.lastStatus = key
	rec := map[string]any{
		"pid": os.Getpid(), "session_id": sess.ID, "cwd": sess.WorkspacePath,
		"started_at": so.startedAt.UnixMilli(), "version": version.String(),
		"kind": string(sess.Kind), "socket_path": so.path, "name": sess.Name,
		"status": status, "updated_at": time.Now().UnixMilli(),
	}
	if waiting != "" {
		rec["waiting_for"], rec["waitingFor"] = registryWaitingFor(waiting)
	}
	// The same facts under the keys of Claude Code's sessions/<pid>.json
	// (status and kind already have its values), for a reader that
	// knows that file. Claude Code has one process per session and names
	// the file by its pid; every sxh session runs in the daemon's
	// process, so the file is named by the session.
	nameSource := "derived"
	if sess.Metadata[session.MetaNameSource] == "user" {
		nameSource = "user"
	}
	for k, v := range map[string]any{
		"sessionId": sess.ID, "startedAt": so.startedAt.UnixMilli(), "updatedAt": rec["updated_at"],
		"statusUpdatedAt": rec["updated_at"], "messagingSocketPath": so.path, "entrypoint": "daemon",
		"nameSource": nameSource,
	} {
		rec[k] = v
	}
	raw, _ := json.Marshal(rec)
	if err := os.MkdirAll(ss.opts.RegistryDir, 0o700); err == nil {
		_ = writePrivate(ss.registryPath(so), raw)
	}
}

// writePrivate writes a 0600 file atomically.
func writePrivate(p string, raw []byte) error {
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	_ = os.Chmod(tmp, 0o600)
	return os.Rename(tmp, p)
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---- authentication and scope ----

// authenticate checks the first line of a session socket connection: a
// runtime.auth request carrying the session's token (role: the
// anonymous role of the control socket) or a configured auth token (its
// role). ok false closes the connection without an answer.
func (t *UnixTransport) authenticate(ci *ConnInfo, line []byte) (*jsonrpc.Response, bool) {
	if len(strings.TrimSpace(string(line))) == 0 {
		return nil, false
	}
	var raw json.RawMessage
	if json.Unmarshal(line, &raw) != nil {
		return nil, false
	}
	req, rerr := jsonrpc.ParseRequest(raw)
	if rerr != nil || req.Method != methods.RuntimeAuth || req.IsNotification() {
		return nil, false
	}
	var p struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(req.Params, &p) != nil || p.Token == "" {
		return nil, false
	}
	role := t.srv.auth.AnonymousRole()
	switch {
	case subtleEqual(p.Token, t.token):
	case t.srv.auth.Enabled():
		r, ok := t.srv.auth.RoleFor(p.Token)
		if !ok {
			return nil, false
		}
		role = r
		ci.setPrincipalToken(p.Token)
	default:
		return nil, false
	}
	ci.SetRole(role)
	return jsonrpc.NewResult(req.ID, map[string]any{"role": string(ci.Role()), "session_id": t.scope}), true
}

func subtleEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

// scopeFree methods need no session reference on a session socket.
var scopeFree = map[string]bool{
	methods.RuntimeHealth: true, methods.RuntimeCapabilities: true, methods.RuntimeAuth: true,
	methods.EventsUnsubscribe: true, // subscription ids are per connection
}

// controlOnly methods read or change other sessions: never on a session
// socket.
var controlOnly = map[string]bool{
	methods.SessionCreate: true, methods.SessionList: true, methods.SessionDelete: true,
	methods.SessionOverview: true, methods.SessionTree: true, methods.SessionPeers: true,
	methods.SessionSendMessage: true, methods.EventsSubscribeAll: true, methods.EventsUnsubscribeAll: true,
	methods.RuntimeShutdown: true, methods.RuntimeRestart: true, methods.RuntimeKeys: true, methods.RuntimeHeapdump: true,
}

// scopeErr is the error of a request a session socket does not serve.
func scopeErr(scope, why string) *jsonrpc.Error {
	return jsonrpc.Unauthorized("this socket serves session " + scope + " only: " + why + " (use the control socket)")
}

// checkScope admits a request on a session socket only when it is about
// the socket's session: every session, turn, execution, approval and item
// it names belongs to that session, and it names at least one.
func (s *Server) checkScope(ctx context.Context, scope string, spec RouteSpec, method string, params json.RawMessage) *jsonrpc.Error {
	if scopeFree[method] {
		return nil
	}
	if controlOnly[method] {
		return scopeErr(scope, method+" reads or changes other sessions")
	}
	var m map[string]json.RawMessage
	if len(params) > 0 && json.Unmarshal(params, &m) != nil {
		return jsonrpc.InvalidParams("params must be an object")
	}
	named := false
	check := func(sid string) *jsonrpc.Error {
		named = true
		if sid != scope {
			return scopeErr(scope, "the request is about another session")
		}
		return nil
	}
	str := func(k string) string {
		var v string
		_ = json.Unmarshal(m[k], &v)
		return v
	}
	for k := range m {
		if k == "session_id" || strings.HasSuffix(k, "_session_id") {
			if v := str(k); v != "" {
				if err := check(v); err != nil {
					return err
				}
			}
		}
	}
	for _, k := range []string{"turn_id", "execution_id"} {
		if v := str(k); v != "" {
			tr, err := s.app.TurnLookup(ctx, v)
			if err != nil {
				return appErr(err)
			}
			if err := check(tr.SessionID); err != nil {
				return err
			}
		}
	}
	if v := str("approval_id"); v != "" {
		a, err := s.app.ApprovalGet(ctx, v)
		if err != nil {
			return appErr(err)
		}
		if err := check(a.SessionID); err != nil {
			return err
		}
	}
	if v := str("item_id"); v != "" {
		it, err := s.app.ConversationGet(ctx, v)
		if err != nil {
			return appErr(err)
		}
		if err := check(it.SessionID); err != nil {
			return err
		}
	}
	if spec.Session != nil {
		sid, rerr := spec.Session(ctx, s, params)
		if rerr != nil {
			return rerr
		}
		if sid != "" {
			if err := check(sid); err != nil {
				return err
			}
		}
	}
	if !named {
		return scopeErr(scope, method+" names no session")
	}
	return nil
}

// attachSocket adds the session socket to a session.attach result.
func (s *Server) attachSocket(ctx context.Context, sessionID string, out map[string]any) {
	if s.socks == nil {
		return
	}
	info, err := s.socks.Open(ctx, sessionID)
	if err != nil {
		return
	}
	out["socket_path"] = info.Path
	out["socket_token"] = info.Token
}

// features is Features plus session_sockets, daemon_restart and
// shell_adopt when they are on.
func (s *Server) features() []string {
	f := Features()
	if s.socks != nil {
		f = append(f, FeatureSessionSockets)
	}
	if s.restart != nil {
		f = append(f, FeatureDaemonRestart)
		if application.CurrentDaemonBuild().AutoRestart {
			f = append(f, FeatureDaemonAutoRestart)
		}
	}
	if s.app != nil && s.app.ShellAdoption() {
		f = append(f, FeatureShellAdopt)
	}
	return f
}

// FeatureTurnResume is advertised in runtime.capabilities: a turn whose
// execution a planned restart or a crash cut off is resumed by the next
// daemon (turn.suspended, turn.resumed; ARCH-18,
// docs/protocol/turns.md "Turns across daemon restarts").
const FeatureTurnResume = "turn_resume"

// FeatureShellAdopt is advertised when background shells run under the
// process shim: they survive a daemon restart or crash and the next
// daemon adopts them (ARCH-19, docs/protocol/processes.md).
const FeatureShellAdopt = "shell_adopt"

func init() { RegisterFeatures(FeatureTurnResume) }
