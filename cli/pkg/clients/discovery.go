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

	asURL, err := joinWellKnown(authServer, "oauth-authorization-server")
	if err != nil {
		return nil, fmt.Errorf("build authorization-server URL: %w", err)
	}
	var as AuthorizationServerMetadata
	if err := getJSON(ctx, httpc, asURL, &as); err != nil {
		return nil, fmt.Errorf("fetch authorization-server metadata: %w", err)
	}
	if as.AuthorizationEndpoint == "" {
		return nil, fmt.Errorf("authorization-server metadata at %s has no authorization_endpoint", asURL)
	}
	if as.TokenEndpoint == "" {
		return nil, fmt.Errorf("authorization-server metadata at %s has no token_endpoint", asURL)
	}

	return &Discovery{
		Resource:              pr.Resource,
		AuthorizationServer:   authServer,
		AuthorizationEndpoint: as.AuthorizationEndpoint,
		TokenEndpoint:         as.TokenEndpoint,
		ScopesSupported:       pr.ScopesSupported,
	}, nil
}

func joinWellKnown(base, name string) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/.well-known/" + name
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
