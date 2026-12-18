package mcp

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/stretchr/testify/require"
)

func TestOAuthProtectsMCP(t *testing.T) {
	t.Parallel()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	foreignKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	issuer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			base := "https://" + r.Host
			_ = json.NewEncoder(w).Encode(map[string]string{"issuer": base, "jwks_uri": base + "/keys"})
		case "/keys":
			_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "test", Algorithm: string(jose.RS256), Use: "sig"}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer issuer.Close()
	const resource = "https://reports.example.test/mcp"
	const metadata = "https://reports.example.test/.well-known/oauth-protected-resource/mcp"
	config := OAuthConfig{Enabled: true, Issuer: issuer.URL, ResourceURL: resource, Scopes: []string{"reports:read"}}
	handler, err := newOAuthHandler(context.Background(), New(nil), config, issuer.Client())
	require.NoError(t, err)

	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete, http.MethodHead} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(method, resource, nil))
		require.Equal(t, http.StatusUnauthorized, response.Code)
		require.Equal(t, `Bearer resource_metadata="`+metadata+`"`, response.Header().Get("WWW-Authenticate"))
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, metadata, nil))
	require.Equal(t, http.StatusOK, response.Code)
	var discovery map[string]any
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &discovery))
	require.Equal(t, resource, discovery["resource"])
	require.Equal(t, []any{issuer.URL}, discovery["authorization_servers"])
	require.Equal(t, []any{"reports:read"}, discovery["scopes_supported"])

	for _, tc := range []struct {
		name   string
		typ    jose.ContentType
		claims map[string]any
		key    *rsa.PrivateKey
		status int
	}{
		{name: "access token", typ: "at+jwt", key: key, status: http.StatusOK},
		{name: "Keycloak", typ: "JWT", claims: map[string]any{"typ": "Bearer"}, key: key, status: http.StatusOK},
		{name: "wrong issuer", typ: "at+jwt", claims: map[string]any{"iss": "https://other.example.test"}, key: key, status: http.StatusUnauthorized},
		{name: "wrong audience", typ: "at+jwt", claims: map[string]any{"aud": "other-app"}, key: key, status: http.StatusUnauthorized},
		{name: "expired", typ: "at+jwt", claims: map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}, key: key, status: http.StatusUnauthorized},
		{name: "wrong signature", typ: "at+jwt", key: foreignKey, status: http.StatusUnauthorized},
		{name: "ID token", typ: "JWT", key: key, status: http.StatusUnauthorized},
		{name: "insufficient scope", typ: "at+jwt", claims: map[string]any{"scope": "reports:read-other"}, key: key, status: http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: tc.key, KeyID: "test"}}, (&jose.SignerOptions{}).WithType(tc.typ))
			require.NoError(t, err)
			token, err := jwt.Signed(signer).Claims(map[string]any{
				"iss": issuer.URL, "aud": []string{resource}, "sub": "client", "exp": time.Now().Add(time.Hour).Unix(), "scope": "reports:read",
			}).Claims(tc.claims).Serialize()
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPost, resource, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, req)
			require.Equal(t, tc.status, response.Code, response.Body.String())
			switch tc.status {
			case http.StatusOK:
				require.Contains(t, response.Body.String(), "Policy Reporter")
			case http.StatusUnauthorized:
				require.Contains(t, response.Header().Get("WWW-Authenticate"), `error="invalid_token"`)
			case http.StatusForbidden:
				require.Contains(t, response.Header().Get("WWW-Authenticate"), `error="insufficient_scope", scope="reports:read"`)
			}
		})
	}
}

func TestOAuthRejectsInvalidConfiguration(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		url string
		err string
	}{
		{url: "http://reports.example.test/mcp", err: "expected an HTTPS URL"},
		{url: "https://reports.example.test/mcp/../mcp", err: "expected a canonical endpoint path"},
		{url: "https://reports.example.test/team%2Fmcp", err: "expected a canonical endpoint path"},
	} {
		transport, err := NewHTTPServer(context.Background(), nil, ":9090", OAuthConfig{Enabled: true, ResourceURL: tc.url, Issuer: "https://id.example.test"})
		require.ErrorContains(t, err, "mcp.oauth.resourceURL: "+tc.err)
		require.Nil(t, transport)
	}
}

func TestMCPWithoutOAuth(t *testing.T) {
	t.Parallel()
	transport, err := NewHTTPServer(context.Background(), nil, ":9090", OAuthConfig{})
	require.NoError(t, err)
	response := httptest.NewRecorder()
	transport.Handler.ServeHTTP(response, httptest.NewRequest(http.MethodHead, "/mcp", nil))
	require.Equal(t, http.StatusOK, response.Code)
}
