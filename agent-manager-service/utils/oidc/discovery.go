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

// Package oidc fetches OpenID Connect discovery documents.
package oidc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/utils"
	"github.com/wso2/agent-manager/agent-manager-service/utils/ssrf"
)

const (
	discoveryTimeout = 10 * time.Second
	wellKnownPath    = "/.well-known/openid-configuration"
	maxDiscoveryBody = 1 << 20 // 1 MiB
)

// Document holds the discovery document members the platform reads.
type Document struct {
	Issuer                string `json:"issuer"`
	JWKSURI               string `json:"jwks_uri"`
	TokenEndpoint         string `json:"token_endpoint"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	RegistrationEndpoint  string `json:"registration_endpoint"`
}

// Option changes how Discover fetches the document.
type Option func(*options)

type options struct{ requireHTTPS bool }

// RequireHTTPS refuses an http discovery URL, and a redirect to one: the document names the
// endpoints a credential is then sent to, so it must not be open to replacement on the way.
func RequireHTTPS() Option { return func(o *options) { o.requireHTTPS = true } }

// errNotHTTPS is a discovery URL, or a redirect, that is not https when RequireHTTPS is set.
var errNotHTTPS = fmt.Errorf("%w: the URL must be https", utils.ErrInvalidURL)

// errRedirectElsewhere is a redirect away from the discovery URL's origin: the issuer is checked
// against the URL asked for, so a document served from another origin is not that issuer's.
var errRedirectElsewhere = fmt.Errorf("%w: the discovery URL redirects to another origin", utils.ErrInvalidURL)

// Discover fetches and decodes the OpenID Connect discovery document for rawURL, which may be
// an issuer base URL or a full .well-known/openid-configuration URL. The fetch is SSRF-protected
// (the host must resolve to a public IP) unless allowPrivate is set. A document whose issuer is not
// the one rawURL names is refused. Client-fixable failures (a bad or unreachable URL, a malformed
// document, or another issuer's) wrap utils.ErrInvalidURL so a controller can map them to HTTP 400.
func Discover(ctx context.Context, rawURL string, allowPrivate bool, opts ...Option) (*Document, error) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	discoveryURL, err := buildDiscoveryURL(rawURL)
	if err != nil {
		return nil, err
	}
	if o.requireHTTPS && !strings.HasPrefix(strings.ToLower(discoveryURL), "https://") {
		return nil, errNotHTTPS
	}
	// One deadline covers resolving the host as well as the request, so a slow resolver cannot hold
	// a caller with no deadline of its own past discoveryTimeout.
	ctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()
	client := &http.Client{Timeout: discoveryTimeout}
	if !allowPrivate {
		if err := ssrf.ValidateURL(ctx, discoveryURL); err != nil {
			// The resolver's own words can name internal DNS, so they are not passed on.
			return nil, fmt.Errorf("%w: the URL's host is not a public address", utils.ErrInvalidURL)
		}
		client = ssrf.NewClient(discoveryTimeout)
	}
	if o.requireHTTPS {
		client.CheckRedirect = httpsRedirectsOnly(client.CheckRedirect)
	}
	client.CheckRedirect = sameOriginRedirectsOnly(client.CheckRedirect)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, discoveryURL, nil)
	if err != nil {
		// Not wrapped: a parse error quotes the URL in full, query and user information included, and
		// the caller logs this error.
		return nil, fmt.Errorf("%w: the URL could not be parsed", utils.ErrInvalidURL)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		// A refused redirect is the caller's to fix, and says nothing about the network.
		var urlErr *url.Error
		if errors.As(err, &urlErr) && (errors.Is(urlErr.Err, errNotHTTPS) || errors.Is(urlErr.Err, errRedirectElsewhere)) {
			return nil, urlErr.Err
		}
		// Do not surface the raw error: it may leak internal probe results.
		return nil, fmt.Errorf("%w: could not reach the discovery endpoint", utils.ErrInvalidURL)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: discovery endpoint returned status %d", utils.ErrInvalidURL, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDiscoveryBody+1))
	if err != nil {
		return nil, fmt.Errorf("%w: could not read the discovery document", utils.ErrInvalidURL)
	}
	if len(body) > maxDiscoveryBody {
		return nil, fmt.Errorf("%w: discovery document is larger than %d bytes", utils.ErrInvalidURL, maxDiscoveryBody)
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(body, &members); err != nil {
		return nil, fmt.Errorf("%w: discovery document is not valid JSON", utils.ErrInvalidURL)
	}
	if members == nil {
		// JSON null unmarshals without error, and is no document either.
		return nil, fmt.Errorf("%w: discovery document is not a JSON object", utils.ErrInvalidURL)
	}
	// Each member is read on its own: one a caller does not use, malformed, must not fail the
	// document for the members it does use. A member that is not a string reads as absent.
	member := func(name string) string {
		var v string
		_ = json.Unmarshal(members[name], &v)
		return v
	}
	// OpenID Connect Discovery §4.3: the issuer must be the one the document was asked for. A
	// document naming another is not that issuer's, whatever endpoints it lists, and those endpoints
	// are where credentials are then sent.
	if issuer := member("issuer"); !sameIssuer(issuer, discoveryURL) {
		return nil, errIssuerMismatch
	}
	return &Document{
		Issuer:                member("issuer"),
		JWKSURI:               member("jwks_uri"),
		TokenEndpoint:         member("token_endpoint"),
		AuthorizationEndpoint: member("authorization_endpoint"),
		RegistrationEndpoint:  member("registration_endpoint"),
	}, nil
}

// errIssuerMismatch is a discovery document whose issuer is not the one its URL was built from.
var errIssuerMismatch = fmt.Errorf("%w: the document names a different issuer", utils.ErrInvalidURL)

// sameIssuer reports whether issuer is the issuer discoveryURL was built from: the URL without its
// well-known suffix, query or fragment. A trailing slash on either is not a difference, since
// buildDiscoveryURL drops one before appending the suffix.
func sameIssuer(issuer, discoveryURL string) bool {
	if issuer == "" {
		return false
	}
	u, err := url.Parse(discoveryURL)
	if err != nil {
		return false
	}
	path := strings.TrimSuffix(strings.TrimRight(u.EscapedPath(), "/"), wellKnownPath)
	expected := u.Scheme + "://" + u.Host + path
	return strings.TrimRight(issuer, "/") == strings.TrimRight(expected, "/")
}

// maxRedirects is net/http's own limit, which a CheckRedirect of our own replaces.
const maxRedirects = 10

// httpsRedirectsOnly refuses a redirect to anything but https, then applies next, or else the
// default limit on redirects.
func httpsRedirectsOnly(next func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return errNotHTTPS
		}
		if next != nil {
			return next(req, via)
		}
		if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		return nil
	}
}

// sameOriginRedirectsOnly refuses a redirect to another scheme, host or port than the first request's,
// then applies next, or else the default limit on redirects.
func sameOriginRedirectsOnly(next func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if first := via[0].URL; !strings.EqualFold(req.URL.Scheme, first.Scheme) || !strings.EqualFold(req.URL.Host, first.Host) {
			return errRedirectElsewhere
		}
		if next != nil {
			return next(req, via)
		}
		if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		return nil
	}
}

// buildDiscoveryURL normalizes rawURL to an OIDC discovery URL: it returns the URL unchanged if it
// already targets the well-known path, otherwise it appends the standard suffix to the issuer.
func buildDiscoveryURL(rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", fmt.Errorf("%w: url is required", utils.ErrInvalidURL)
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", fmt.Errorf("%w: url must be an absolute http(s) URL", utils.ErrInvalidURL)
	}
	// net/http would send user information as basic authentication, to whatever the URL names.
	if parsed.User != nil {
		return "", fmt.Errorf("%w: url must not include user information", utils.ErrInvalidURL)
	}
	// On the escaped path, so an encoded slash is not taken for the separator before the suffix.
	if strings.HasSuffix(strings.TrimRight(parsed.EscapedPath(), "/"), wellKnownPath) {
		return trimmed, nil
	}
	// Appended to the path as written, so an escaped segment such as %2F stays one segment.
	escaped := strings.TrimRight(parsed.EscapedPath(), "/") + wellKnownPath
	path, err := url.PathUnescape(escaped)
	if err != nil {
		return "", fmt.Errorf("%w: url must be an absolute http(s) URL", utils.ErrInvalidURL)
	}
	parsed.Path, parsed.RawPath = path, escaped
	return parsed.String(), nil
}
