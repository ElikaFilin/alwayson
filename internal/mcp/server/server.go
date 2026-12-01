package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"github.com/triageagent-dev/alwayson/internal/version"
)

// Server serves alwayson as an MCP server over Streamable HTTP.
type Server struct {
	addr    string
	info    version.Info
	log     zerolog.Logger
	mcp     *mcp.Server
	http    *http.Server
	handler http.Handler
}

// New builds a Streamable HTTP MCP server that exposes get_version.
// It does not listen until Start.
func New(addr string, info version.Info, log zerolog.Logger) *Server {
	impl := &mcp.Implementation{Name: "alwayson", Version: info.Version}
	srv := mcp.NewServer(impl, nil)
	s := &Server{addr: addr, info: info, log: log.With().Str("component", "mcp-server").Logger(), mcp: srv}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_version",
		Description: "Return alwayson build version, commit, build date, Go version, and optional kube context.",
	}, s.getVersion)

	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return srv
	}, &mcp.StreamableHTTPOptions{Stateless: true})
	mux := http.NewServeMux()
	mux.Handle("/mcp", handler)
	mux.Handle("/mcp/", handler)
	s.handler = mux
	s.http = &http.Server{Addr: addr, Handler: mux}
	return s
}

// Handler returns the HTTP handler (for tests).
func (s *Server) Handler() http.Handler { return s.handler }

func (s *Server) getVersion(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, version.Info, error) {
	return nil, s.info, nil
}

// Start binds addr and serves in the background until ctx is cancelled, then
// shuts down gracefully. It returns as soon as the listener is bound, so the
// controller keeps running; bind errors are returned immediately.
func (s *Server) Start(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return err
	}
	s.log.Info().Str("listen", ln.Addr().String()).Str("path", "/mcp").Msg("mcp server listening")
	go func() {
		<-ctx.Done()
		shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.http.Shutdown(shCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.log.Warn().Err(err).Msg("mcp server shutdown")
		}
	}()
	go func() {
		if err := s.http.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.log.Error().Err(err).Msg("mcp server stopped")
		}
	}()
	return nil
}

// ServeHTTP implements http.Handler (tests).
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}
