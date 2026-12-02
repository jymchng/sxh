package server

import (
	"log/slog"
	"sync/atomic"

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
	log       *slog.Logger
	cfg       *config.Config
	nextSubID atomic.Uint64
}

// New builds the protocol server over the assembled services.
func New(app *application.Services, cfg *config.Config) *Server {
	s := &Server{
		app:  app,
		auth: NewAuthorizer(cfg.Auth),
		hub:  newHub(),
		log:  app.Logger(),
		cfg:  cfg,
	}
	s.buildRoutes()
	return s
}

// Hub exposes the connection hub.
func (s *Server) Hub() *Hub { return s.hub }

// Auth exposes the authorizer (transports resolve roles through it).
func (s *Server) Auth() *Authorizer { return s.auth }

// Registry exposes the method registry (capability discovery).
func (s *Server) Registry() *methods.Registry { return s.reg }

// Close tears down all connections.
func (s *Server) Close() { s.hub.closeAll() }
