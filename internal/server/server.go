package server

import (
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// Server is the transport-independent protocol core.
type Server struct {
	app       *application.Services
	auth      *Authorizer
	hub       *Hub
	reg       *methods.Registry
	specs     map[string]RouteSpec
	log       *slog.Logger
	cfg       *config.Config
	nextSubID atomic.Uint64
	// stallTimeout bounds how long a response or durable frame waits for
	// room in a connection's queue before the connection is closed.
	stallTimeout time.Duration
	// socks serves the session sockets (nil when they are off);
	// firstLine bounds a session socket connection's first line.
	socks     *SessionSockets
	firstLine time.Duration
	// restart runs runtime.restart (handover.go); nil refuses it.
	restart func(drain time.Duration, env map[string]string) error
	// ready holds requests during the daemon's start (readygate.go).
	ready atomic.Pointer[readyGate]
}

// SessionSockets returns the session sockets (nil when they are off).
func (s *Server) SessionSockets() *SessionSockets { return s.socks }

// SetStallTimeout overrides DefaultStallTimeout for connections created
// afterwards (tests use short values).
func (s *Server) SetStallTimeout(d time.Duration) { s.stallTimeout = d }

// New builds the protocol server over the assembled services.
func New(app *application.Services, cfg *config.Config) *Server {
	s := &Server{
		app:          app,
		auth:         NewAuthorizer(cfg.Auth),
		hub:          newHub(),
		log:          app.Logger(),
		cfg:          cfg,
		stallTimeout: DefaultStallTimeout,
	}
	s.buildRoutes()
	if d := app.Dispatcher(); d != nil {
		d.SetAttachFn(s.attachRecord)
	}
	return s
}

// transports lists the transports this daemon serves
// (runtime.capabilities): "http" and "ws" only when http.enabled is set.
func (s *Server) transports() []string {
	if s.cfg != nil && s.cfg.HTTP.Enabled {
		return []string{"unix", "http", "ws"}
	}
	return []string{"unix"}
}

// Hub exposes the connection hub.
func (s *Server) Hub() *Hub { return s.hub }

// Auth exposes the authorizer (transports resolve roles through it).
func (s *Server) Auth() *Authorizer { return s.auth }

// Registry exposes the method registry (capability discovery).
func (s *Server) Registry() *methods.Registry { return s.reg }

// Close tears down all connections.
func (s *Server) Close() { s.hub.closeAll() }
