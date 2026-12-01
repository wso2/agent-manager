// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package middleware

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/wso2/agent-manager/agent-manager-observer/config"
	"github.com/wso2/agent-manager/agent-manager-observer/middleware/logger"
)

var validPublisherAudPattern = regexp.MustCompile(`^amp-publisher-[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

// hasPublisherAudience reports whether any of the token's audiences is an
// amp-publisher-* audience.
func hasPublisherAudience(audiences jwt.ClaimStrings) bool {
	for _, aud := range audiences {
		if validPublisherAudPattern.MatchString(strings.TrimSpace(aud)) {
			return true
		}
	}
	return false
}

// JWKS represents a JSON Web Key Set
type JWKS struct {
	Keys []JSONWebKey `json:"keys"`
}

// JSONWebKey represents a single key in a JWKS
type JSONWebKey struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	N   string `json:"n"`
	E   string `json:"e"`
}

type ErrorBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

// TokenClaims are the JWT claims agent-manager-observer reads. Scope is the
// space-delimited OAuth scope string. OuId/OuHandle are present on user tokens
// minted via the platform IDP and absent on client-credentials (m2m) tokens.
type TokenClaims struct {
	Sub      string `json:"sub"`
	Scope    string `json:"scope"`
	OuId     string `json:"ouId"`
	OuHandle string `json:"ouHandle"`
	jwt.RegisteredClaims
}

type tokenClaimsCtxKey struct{}

// GetTokenClaims returns the validated token claims stored by JWTAuth, or nil
// when the request did not pass through JWTAuth.
func GetTokenClaims(ctx context.Context) *TokenClaims {
	claims, ok := ctx.Value(tokenClaimsCtxKey{}).(*TokenClaims)
	if !ok {
		return nil
	}
	return claims
}

// ContextWithTokenClaims returns ctx carrying claims as if JWTAuth had
// validated a token, for callers outside the HTTP middleware chain.
func ContextWithTokenClaims(ctx context.Context, claims *TokenClaims) context.Context {
	return context.WithValue(ctx, tokenClaimsCtxKey{}, claims)
}

type bearerTokenCtxKey struct{}

// BearerTokenFromContext returns the raw bearer token validated by JWTAuth, or "".
func BearerTokenFromContext(ctx context.Context) string {
	token, _ := ctx.Value(bearerTokenCtxKey{}).(string)
	return token
}

// ContextWithBearerToken returns ctx carrying token as if JWTAuth had validated it.
func ContextWithBearerToken(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, bearerTokenCtxKey{}, token)
}

var (
	jwksCache      *JWKS
	jwksCacheMutex sync.RWMutex
	jwksCacheTime  time.Time
	jwksCacheTTL   = 1 * time.Hour
	jwksHTTPClient = &http.Client{Timeout: 10 * time.Second}

	// jwksFetchMutex serialises JWKS downloads so concurrent misses share one
	// and the round trip never holds jwksCacheMutex. It guards jwksLastFetch.
	jwksFetchMutex sync.Mutex
	jwksLastFetch  time.Time
	// jwksMinRefreshInterval limits how often a token with an unknown kid
	// forces a download.
	jwksMinRefreshInterval = 30 * time.Second
	validKidPattern        = regexp.MustCompile(`^[a-zA-Z0-9._:=+/~-]{1,256}$`)
)

// bearerRealm identifies this service in the WWW-Authenticate challenge, per
// RFC 6750 section 3.
const bearerRealm = "agent-manager-observer"

func writeAuthError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	body := ErrorBody{Error: http.StatusText(status), Message: message}
	_ = json.NewEncoder(w).Encode(body)
}

// buildBearerChallenge builds a WWW-Authenticate header value per RFC 6750 /
// RFC 9728. errorCode is included only when non-empty (e.g. "invalid_token");
// resourceMetadataURL is included only when the service's public URL is
// configured.
func buildBearerChallenge(resourceMetadataURL, errorCode string) string {
	parts := []string{`realm="` + bearerRealm + `"`}
	if errorCode != "" {
		parts = append(parts, `error="`+errorCode+`"`)
	}
	if resourceMetadataURL != "" {
		parts = append(parts, `resource_metadata="`+resourceMetadataURL+`"`)
	}
	return "Bearer " + strings.Join(parts, ", ")
}

// JWTAuth returns a middleware that validates Bearer JWTs on every request.
// Routes wrapped by this middleware require a valid token in the Authorization header.
func JWTAuth(cfg config.AuthConfig) func(http.Handler) http.Handler {
	return jwtAuth(cfg, false)
}

// JWTAuthForMCP points authentication challenges at the path-specific RFC
// 9728 metadata document for the Observer MCP resource.
func JWTAuthForMCP(cfg config.AuthConfig) func(http.Handler) http.Handler {
	return jwtAuth(cfg, true)
}

func jwtAuth(cfg config.AuthConfig, mcpResource bool) func(http.Handler) http.Handler {
	resourceMetadataURL := ""
	if cfg.ServerPublicURL != "" {
		resourceMetadataURL = strings.TrimRight(cfg.ServerPublicURL, "/") + "/.well-known/oauth-protected-resource"
		if mcpResource {
			resourceMetadataURL += "/mcp"
		}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			if authHeader == "" {
				w.Header().Set("WWW-Authenticate", buildBearerChallenge(resourceMetadataURL, ""))
				writeAuthError(w, http.StatusUnauthorized, "missing Authorization header")
				return
			}

			tokenString := strings.TrimPrefix(authHeader, "Bearer ")
			if tokenString == authHeader {
				w.Header().Set("WWW-Authenticate", buildBearerChallenge(resourceMetadataURL, ""))
				writeAuthError(w, http.StatusUnauthorized, "Authorization header must use Bearer scheme")
				return
			}

			claims, err := validateJWT(r.Context(), tokenString, cfg)
			if err != nil {
				logger.GetLogger(r.Context()).Error("JWT validation failed", "error", err)
				w.Header().Set("WWW-Authenticate", buildBearerChallenge(resourceMetadataURL, "invalid_token"))
				writeAuthError(w, http.StatusUnauthorized, "invalid or expired token")
				return
			}

			ctx := ContextWithBearerToken(r.Context(), tokenString)
			next.ServeHTTP(w, r.WithContext(ContextWithTokenClaims(ctx, claims)))
		})
	}
}

func validateJWT(ctx context.Context, tokenString string, cfg config.AuthConfig) (*TokenClaims, error) {
	if cfg.JWKSUrl != "" {
		return validateWithJWKS(ctx, tokenString, cfg)
	}
	if cfg.IsLocalDevEnv {
		return validateLocalDev(tokenString)
	}
	return nil, fmt.Errorf("KEY_MANAGER_JWKS_URL must be configured for JWT validation")
}

func validateWithJWKS(ctx context.Context, tokenString string, cfg config.AuthConfig) (*TokenClaims, error) {
	token, err := jwt.ParseWithClaims(tokenString, &TokenClaims{}, func(token *jwt.Token) (any, error) {
		if _, ok := token.Method.(*jwt.SigningMethodRSA); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		kid, ok := token.Header["kid"].(string)
		if !ok {
			return nil, fmt.Errorf("kid not found in token header")
		}
		jwks, err := fetchJWKS(ctx, cfg.JWKSUrl, false)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch JWKS: %w", err)
		}
		if pub, ok := findJWK(jwks, kid); ok {
			return jwkToRSAPublicKey(pub)
		}
		if !validKidPattern.MatchString(kid) {
			return nil, fmt.Errorf("kid has an invalid format")
		}
		jwks, err = fetchJWKS(ctx, cfg.JWKSUrl, true)
		if err != nil {
			return nil, fmt.Errorf("failed to refresh JWKS: %w", err)
		}
		if pub, ok := findJWK(jwks, kid); ok {
			return jwkToRSAPublicKey(pub)
		}
		return nil, fmt.Errorf("no key found for kid: %s", kid)
	},
		// Require exp so a validly-signed token minted without an expiry is not
		// accepted permanently; validate iat when present for consistency.
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
	)
	if err != nil {
		return nil, fmt.Errorf("middleware.validateWithJWKS: failed to parse token: %w", err)
	}
	if !token.Valid {
		return nil, fmt.Errorf("middleware.validateWithJWKS: token is not valid")
	}

	c, ok := token.Claims.(*TokenClaims)
	if !ok {
		return nil, fmt.Errorf("middleware.validateWithJWKS: failed to extract claims")
	}

	if err := validateIssuer(c.Issuer, cfg.Issuer); err != nil {
		return nil, fmt.Errorf("middleware.validateWithJWKS: %w", err)
	}
	if err := validateAudience(c.Audience, cfg.Audience); err != nil {
		return nil, fmt.Errorf("middleware.validateWithJWKS: %w", err)
	}
	return c, nil
}

// validateLocalDev parses the token without signature verification (dev-only).
func validateLocalDev(tokenString string) (*TokenClaims, error) {
	p := jwt.NewParser()
	claims := &TokenClaims{}
	if _, _, err := p.ParseUnverified(tokenString, claims); err != nil {
		return nil, fmt.Errorf("failed to parse token: %w", err)
	}
	if claims.ExpiresAt != nil && time.Now().After(claims.ExpiresAt.Time) {
		return nil, fmt.Errorf("token has expired")
	}
	return claims, nil
}

func validateIssuer(issuer string, allowed []string) error {
	for _, a := range allowed {
		if strings.TrimSpace(a) == strings.TrimSpace(issuer) {
			return nil
		}
	}
	return fmt.Errorf("invalid issuer: %s", issuer)
}

func validateAudience(audiences jwt.ClaimStrings, allowed []string) error {
	if len(allowed) == 0 {
		return fmt.Errorf("no allowed audiences configured")
	}

	allowedSet := make(map[string]struct{}, len(allowed))
	for _, a := range allowed {
		allowedSet[strings.TrimSpace(a)] = struct{}{}
	}

	for _, aud := range audiences {
		if _, ok := allowedSet[strings.TrimSpace(aud)]; ok {
			return nil
		}
	}
	if hasPublisherAudience(audiences) {
		return nil
	}
	return fmt.Errorf("invalid audience: got %v", audiences)
}

func findJWK(jwks *JWKS, kid string) (*JSONWebKey, bool) {
	for i := range jwks.Keys {
		if jwks.Keys[i].Kid == kid {
			return &jwks.Keys[i], true
		}
	}
	return nil, false
}

// fetchJWKS returns the cached JWKS, downloading it when missing or expired.
// force downloads it regardless, unless a download ran within
// jwksMinRefreshInterval.
func fetchJWKS(ctx context.Context, jwksURL string, force bool) (*JWKS, error) {
	if cached, fresh := cachedJWKS(); fresh && !force {
		return cached, nil
	}

	jwksFetchMutex.Lock()
	defer jwksFetchMutex.Unlock()

	// Another caller may have downloaded it while this one waited.
	cached, fresh := cachedJWKS()
	if fresh && (!force || time.Since(jwksLastFetch) < jwksMinRefreshInterval) {
		return cached, nil
	}
	// A caller that already went away starts no download of its own. Otherwise, with no fresh key set,
	// each such caller queued behind the lock would run another download of up to jwksHTTPClient's timeout.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	jwksLastFetch = time.Now()

	// The download serves every caller waiting for it, so the caller that
	// started it going away must not cancel it. jwksHTTPClient's timeout still
	// bounds it.
	jwks, err := downloadJWKS(context.WithoutCancel(ctx), jwksURL)
	if err != nil {
		return nil, err
	}

	jwksCacheMutex.Lock()
	jwksCache = jwks
	jwksCacheTime = time.Now()
	jwksCacheMutex.Unlock()
	return jwks, nil
}

func cachedJWKS() (*JWKS, bool) {
	jwksCacheMutex.RLock()
	defer jwksCacheMutex.RUnlock()
	return jwksCache, jwksCache != nil && time.Since(jwksCacheTime) < jwksCacheTTL
}

func downloadJWKS(ctx context.Context, jwksURL string) (*JWKS, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to build JWKS request: %w", err)
	}
	resp, err := jwksHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch JWKS: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("JWKS endpoint returned status: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read JWKS response: %w", err)
	}

	var jwks JWKS
	if err := json.Unmarshal(body, &jwks); err != nil {
		return nil, fmt.Errorf("failed to parse JWKS: %w", err)
	}
	return &jwks, nil
}

func jwkToRSAPublicKey(key *JSONWebKey) (*rsa.PublicKey, error) {
	nBytes, err := base64.RawURLEncoding.DecodeString(key.N)
	if err != nil {
		return nil, fmt.Errorf("failed to decode modulus: %w", err)
	}
	eBytes, err := base64.RawURLEncoding.DecodeString(key.E)
	if err != nil {
		return nil, fmt.Errorf("failed to decode exponent: %w", err)
	}

	n := new(big.Int).SetBytes(nBytes)
	eInt := new(big.Int).SetBytes(eBytes)

	return &rsa.PublicKey{N: n, E: int(eInt.Int64())}, nil
}
