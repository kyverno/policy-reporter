package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/mark3labs/mcp-go/server"
)

type OAuthConfig struct {
	Enabled     bool     `mapstructure:"enabled"`
	Issuer      string   `mapstructure:"issuer"`
	ResourceURL string   `mapstructure:"resourceURL"`
	Audience    string   `mapstructure:"audience"`
	Scopes      []string `mapstructure:"scopes"`
}

func newOAuthHandler(ctx context.Context, next http.Handler, cfg OAuthConfig, client *http.Client) (http.Handler, error) {
	resource, err := httpsURL(cfg.ResourceURL)
	if err != nil {
		return nil, fmt.Errorf("mcp.oauth.resourceURL: %w", err)
	}
	if resource.RawPath != "" || (resource.Path != "" && path.Clean(resource.Path) != resource.Path) {
		return nil, fmt.Errorf("mcp.oauth.resourceURL: expected a canonical endpoint path")
	}
	if _, err := httpsURL(cfg.Issuer); err != nil {
		return nil, fmt.Errorf("mcp.oauth.issuer: %w", err)
	}
	for _, scope := range cfg.Scopes {
		if scope == "" || strings.ContainsFunc(scope, func(r rune) bool {
			return r <= ' ' || r > '~' || r == '"' || r == '\\'
		}) {
			return nil, fmt.Errorf("mcp.oauth.scopes: invalid scope %q", scope)
		}
	}
	if cfg.Audience == "" {
		cfg.Audience = cfg.ResourceURL
	}

	ctx = oidc.ClientContext(ctx, client)
	provider, err := oidc.NewProvider(ctx, cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("discover MCP OAuth issuer: %w", err)
	}
	var discovery struct {
		JWKSURI string `json:"jwks_uri"`
	}
	if err := provider.Claims(&discovery); err != nil {
		return nil, fmt.Errorf("read MCP OAuth issuer metadata: %w", err)
	}
	if _, err := httpsURL(discovery.JWKSURI); err != nil {
		return nil, fmt.Errorf("MCP OAuth issuer jwks_uri: %w", err)
	}
	keys := oidc.NewRemoteKeySet(ctx, discovery.JWKSURI)

	metadataPath := server.ProtectedResourceMetadataPath(cfg.ResourceURL)
	metadataURL := *resource
	metadataURL.Path, metadataURL.RawPath = metadataPath, ""
	challenge := fmt.Sprintf("Bearer resource_metadata=%q", metadataURL.String())

	mux := http.NewServeMux()
	mux.Handle(metadataURL.EscapedPath(), server.NewProtectedResourceMetadataHandler(server.ProtectedResourceMetadataConfig{
		Resource:               cfg.ResourceURL,
		AuthorizationServers:   []string{cfg.Issuer},
		ScopesSupported:        cfg.Scopes,
		BearerMethodsSupported: []string{"header"},
	}))
	mux.HandleFunc(endpointPath, func(w http.ResponseWriter, r *http.Request) {
		values := r.Header.Values("Authorization")
		if len(values) == 0 {
			bearerError(w, challenge, http.StatusUnauthorized)
			return
		}
		scheme, token, _ := strings.Cut(values[0], " ")
		if len(values) != 1 || !strings.EqualFold(scheme, "Bearer") {
			bearerError(w, challenge, http.StatusUnauthorized)
			return
		}
		scopes, err := verifyAccessToken(r.Context(), keys, cfg, strings.TrimLeft(token, " "))
		if err != nil {
			bearerError(w, challenge+`, error="invalid_token"`, http.StatusUnauthorized)
			return
		}
		for _, scope := range cfg.Scopes {
			if !slices.Contains(scopes, scope) {
				bearerError(w, challenge+fmt.Sprintf(`, error="insufficient_scope", scope=%q`, strings.Join(cfg.Scopes, " ")), http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
	return mux, nil
}

func httpsURL(value string) (*url.URL, error) {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, fmt.Errorf("expected an HTTPS URL without credentials, query, or fragment")
	}
	return u, nil
}

func verifyAccessToken(ctx context.Context, keys oidc.KeySet, cfg OAuthConfig, token string) ([]string, error) {
	signed, err := jose.ParseSignedCompact(token, []jose.SignatureAlgorithm{
		jose.RS256, jose.RS384, jose.RS512, jose.PS256, jose.PS384, jose.PS512,
		jose.ES256, jose.ES384, jose.ES512, jose.EdDSA,
	})
	if err != nil {
		return nil, err
	}
	payload, err := keys.VerifySignature(ctx, token)
	if err != nil {
		return nil, err
	}
	var claims struct {
		jwt.Claims
		Type         string          `json:"typ"`
		Scope        string          `json:"scope"`
		Confirmation json.RawMessage `json:"cnf"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, err
	}
	// Keycloak uses a JWT header and a signed Bearer type claim for access tokens.
	tokenType, _ := signed.Signatures[0].Protected.ExtraHeaders[jose.HeaderType].(string)
	switch strings.ToLower(tokenType) {
	case "at+jwt", "application/at+jwt":
	case "jwt":
		if claims.Type != "Bearer" {
			return nil, fmt.Errorf("expected an OAuth access token")
		}
	default:
		return nil, fmt.Errorf("expected an OAuth access token")
	}
	if claims.Expiry == nil || claims.Subject == "" || len(claims.Confirmation) != 0 {
		return nil, fmt.Errorf("expected an unbound access token with an expiration and subject")
	}
	if err := claims.ValidateWithLeeway(jwt.Expected{
		Issuer:      cfg.Issuer,
		AnyAudience: jwt.Audience{cfg.Audience},
	}, 0); err != nil {
		return nil, err
	}
	return strings.Split(claims.Scope, " "), nil
}

func bearerError(w http.ResponseWriter, challenge string, status int) {
	w.Header().Set("WWW-Authenticate", challenge)
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, http.StatusText(status), status)
}
