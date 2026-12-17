// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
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

package clients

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
)

// ErrNoAuthorizationServer is returned when the instance names no OAuth
// authorization server: its protected-resource metadata lists none, or answers
// 503 with the API's IDENTITY_PROVIDER_REQUIRED code. An instance that signs
// users in from a file does this, since it issues its own tokens and there is
// nowhere to send a browser. Any other 503 is a discovery failure.
var ErrNoAuthorizationServer = errors.New("the instance advertises no OAuth authorization server")

type ProtectedResourceMetadata struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers"`
	ScopesSupported      []string `json:"scopes_supported"`
}

type AuthorizationServerMetadata struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
}

type Discovery struct {
	Resource              string
	AuthorizationServer   string
	AuthorizationEndpoint string
	TokenEndpoint         string
	ScopesSupported       []string
}

func Discover(ctx context.Context, baseURL string) (*Discovery, error) {
	httpc := &http.Client{Timeout: 10 * time.Second}

	prURL, err := joinWellKnown(baseURL, "oauth-protected-resource")
	if err != nil {
		return nil, fmt.Errorf("build protected-resource URL: %w", err)
	}
	var pr ProtectedResourceMetadata
	if err := getJSON(ctx, httpc, prURL, &pr); err != nil {
		var se *statusError
		if errors.As(err, &se) && se.code == http.StatusServiceUnavailable && se.errCode == errCodeIdentityProviderRequired {
			return nil, fmt.Errorf("fetch protected-resource metadata: %w: %w", ErrNoAuthorizationServer, err)
		}
		return nil, fmt.Errorf("fetch protected-resource metadata: %w", err)
	}
	if len(pr.AuthorizationServers) == 0 {
		return nil, fmt.Errorf("protected-resource metadata at %s lists no authorization_servers: %w", prURL, ErrNoAuthorizationServer)
	}
	authServer := pr.AuthorizationServers[0]

	as, err := fetchAuthorizationServerMetadata(ctx, httpc, authServer)
	if err != nil {
		return nil, err
	}

	return &Discovery{
		Resource:              pr.Resource,
		AuthorizationServer:   authServer,
		AuthorizationEndpoint: as.AuthorizationEndpoint,
		TokenEndpoint:         as.TokenEndpoint,
		ScopesSupported:       pr.ScopesSupported,
	}, nil
}

// fetchAuthorizationServerMetadata finds the issuer's metadata the way an
// OAuth client must for providers other than ThunderID: RFC 8414 §3.1 inserts
// the well-known segment between the host and the issuer's path, so an issuer
// with a path (a Keycloak realm, an Entra tenant) is found, and OpenID Connect
// Discovery appends /.well-known/openid-configuration to the issuer, which
// many providers publish instead. A document is used only if its issuer is the
// one asked for (RFC 8414 §3.3); otherwise, or if it is missing or incomplete,
// the next location is tried.
func fetchAuthorizationServerMetadata(ctx context.Context, httpc *http.Client, issuer string) (*AuthorizationServerMetadata, error) {
	rfc8414URL, err := insertWellKnown(issuer, "oauth-authorization-server")
	if err != nil {
		return nil, fmt.Errorf("build authorization-server URL: %w", err)
	}
	oidcURL, err := joinWellKnown(issuer, "openid-configuration")
	if err != nil {
		return nil, fmt.Errorf("build OpenID configuration URL: %w", err)
	}

	var errs []error
	for _, u := range []string{rfc8414URL, oidcURL} {
		as, err := fetchIssuerMetadata(ctx, httpc, u, issuer)
		if err == nil {
			return as, nil
		}
		errs = append(errs, err)
	}
	return nil, fmt.Errorf("fetch authorization-server metadata for %s: %w", issuer, errors.Join(errs...))
}

// fetchIssuerMetadata reads one metadata document and rejects it unless it
// belongs to issuer and names the endpoints login needs.
func fetchIssuerMetadata(ctx context.Context, httpc *http.Client, u, issuer string) (*AuthorizationServerMetadata, error) {
	var as AuthorizationServerMetadata
	if err := getJSON(ctx, httpc, u, &as); err != nil {
		return nil, err
	}
	if as.Issuer != issuer {
		return nil, fmt.Errorf("metadata at %s is for issuer %q, want %q", u, as.Issuer, issuer)
	}
	if as.AuthorizationEndpoint == "" {
		return nil, fmt.Errorf("metadata at %s has no authorization_endpoint", u)
	}
	if as.TokenEndpoint == "" {
		return nil, fmt.Errorf("metadata at %s has no token_endpoint", u)
	}
	return &as, nil
}

// insertWellKnown builds an RFC 8414 §3.1 metadata URL: the well-known
// segment goes right after the host and the issuer's path follows it.
func insertWellKnown(issuer, name string) (string, error) {
	u, err := url.Parse(issuer)
	if err != nil {
		return "", err
	}
	return withEscapedPath(u, "/.well-known/"+name+strings.TrimRight(u.EscapedPath(), "/"))
}

// joinWellKnown appends the well-known segment to base's path, the layout of
// OpenID Connect Discovery and of AMP's own protected-resource metadata.
func joinWellKnown(base, name string) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	return withEscapedPath(u, strings.TrimRight(u.EscapedPath(), "/")+"/.well-known/"+name)
}

// withEscapedPath sets u's path from its escaped form, so an encoded segment
// of the issuer's path such as %2F reaches the server still encoded.
func withEscapedPath(u *url.URL, escaped string) (string, error) {
	path, err := url.PathUnescape(escaped)
	if err != nil {
		return "", err
	}
	u.Path, u.RawPath = path, escaped
	return u.String(), nil
}

func getJSON(ctx context.Context, httpc *http.Client, u string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")

	resp, err := httpc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		se := &statusError{url: u, code: resp.StatusCode}
		var body struct {
			Code string `json:"code"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body) == nil {
			se.errCode = body.Code
		}
		return se
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode %s: %w", u, err)
	}
	return nil
}

// errCodeIdentityProviderRequired is the API's error code for a deployment
// that signs users in from a file and so has no identity provider.
const errCodeIdentityProviderRequired = "IDENTITY_PROVIDER_REQUIRED"

// statusError is a metadata request answered with a status other than 200.
// errCode is the code of the API's JSON error body, when there is one.
type statusError struct {
	url     string
	code    int
	errCode string
}

func (e *statusError) Error() string { return fmt.Sprintf("GET %s: status %d", e.url, e.code) }
