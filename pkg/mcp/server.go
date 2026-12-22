package mcp

import (
	"context"
	"net/http"
	"time"

	"github.com/mark3labs/mcp-go/server"

	db "github.com/kyverno/policy-reporter/pkg/database"
)

const endpointPath = "/mcp"

func New(store *db.Store) *server.StreamableHTTPServer {
	s := server.NewMCPServer(
		"Policy Reporter",
		"0.1.0",
		server.WithToolCapabilities(false),
		server.WithRecovery(),
	)
	registerTools(s, store)
	return server.NewStreamableHTTPServer(s, server.WithEndpointPath(endpointPath))
}

func NewHTTPServer(ctx context.Context, store *db.Store, addr string, config OAuthConfig) (*http.Server, error) {
	transport := New(store)
	httpServer := &http.Server{Addr: addr}
	if !config.Enabled {
		mux := http.NewServeMux()
		mux.Handle(endpointPath, transport)
		httpServer.Handler = mux
		return httpServer, nil
	}

	client := &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	handler, err := newOAuthHandler(ctx, transport, config, client)
	if err != nil {
		return nil, err
	}
	httpServer.Handler = handler
	httpServer.ReadHeaderTimeout = 5 * time.Second
	return httpServer, nil
}
