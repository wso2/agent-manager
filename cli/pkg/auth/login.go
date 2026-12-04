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

package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"

	"github.com/wso2/agent-manager/cli/pkg/browser"
	"github.com/wso2/agent-manager/cli/pkg/clients"
	"github.com/wso2/agent-manager/cli/pkg/config"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

const (
	defaultClientID    = "amctl"
	oauthTokenPath     = "/oauth2/token"
	oauthAuthorizePath = "/oauth2/authorize"

	// fileLoginPath is the API's own sign-in endpoint for file-based login
	// (auth.mode: file). It sits at the instance root, beside /.well-known.
	fileLoginPath = "/auth/login"
	// fileLoginTimeout bounds the whole /auth/login exchange.
	fileLoginTimeout = 30 * time.Second
	// maxLoginResponseBytes caps what is read from /auth/login, success or error.
	maxLoginResponseBytes = 64 << 10

	// GrantPassword marks an instance signed in with a username and password
	// against the API's file-based login. It issues no refresh token.
	GrantPassword = "password"
)

// ErrInvalidCredentials is returned when the API refuses the username or password.
var ErrInvalidCredentials = errors.New("invalid username or password")

// ErrFileLoginDisabled is returned when the instance does not sign users in from
// a file, so it answers /auth/login with 404; it uses an identity provider instead.
var ErrFileLoginDisabled = errors.New("this instance does not have file-based login enabled; it signs in through an identity provider, so run 'amctl login' without --username")

type LoginOptions struct {
	URL          string
	ClientID     string
	ClientSecret string
	AuthServer   string
	Resource     string
	// Username and Password sign in against the API's file-based login instead of
	// an OAuth authorization server. Username selects that flow.
	Username    string
	Password    string
	IO          *iostreams.IOStreams
	OpenBrowser func(string) error
}

func ClientCredentialsResourceParams(resource string) url.Values {
	if resource == "" {
		return nil
	}
	return url.Values{"resource": {resource}}
}

func Login(ctx context.Context, opts LoginOptions) (*config.Instance, error) {
	if opts.Username != "" {
		return loginPassword(ctx, opts)
	}
	if opts.ClientSecret != "" {
		return loginClientCredentials(ctx, opts)
	}
	return loginPKCE(ctx, opts)
}

func loginClientCredentials(ctx context.Context, opts LoginOptions) (*config.Instance, error) {
	var tokenEndpoint string
	var scopes []string
	if opts.AuthServer == "" {
		disc, err := clients.Discover(ctx, opts.URL)
		if err != nil {
			return nil, err
		}
		tokenEndpoint = disc.TokenEndpoint
		scopes = disc.ScopesSupported
	} else {
		tokenEndpoint = strings.TrimRight(opts.AuthServer, "/") + oauthTokenPath
	}

	cc := clientcredentials.Config{
		ClientID:       opts.ClientID,
		ClientSecret:   opts.ClientSecret,
		TokenURL:       tokenEndpoint,
		Scopes:         scopes,
		EndpointParams: ClientCredentialsResourceParams(opts.Resource),
	}
	tok, err := cc.Token(ctx)
	if err != nil {
		return nil, fmt.Errorf("client_credentials token exchange: %w", err)
	}

	return &config.Instance{
		URL:      opts.URL,
		TokenURL: tokenEndpoint,
		Auth: config.AuthConfig{
			GrantType:    "client_credentials",
			ClientID:     opts.ClientID,
			ClientSecret: opts.ClientSecret,
			AccessToken:  tok.AccessToken,
			RefreshToken: tok.RefreshToken,
			ExpiresAt:    tok.Expiry,
			Scopes:       scopes,
			Resource:     opts.Resource,
		},
	}, nil
}

func loginPKCE(ctx context.Context, opts LoginOptions) (*config.Instance, error) {
	clientID := opts.ClientID
	if clientID == "" {
		clientID = defaultClientID
	}

	var authEndpoint, tokenEndpoint string
	var scopes []string
	if opts.AuthServer == "" {
		disc, err := clients.Discover(ctx, opts.URL)
		if err != nil {
			return nil, err
		}
		authEndpoint = disc.AuthorizationEndpoint
		tokenEndpoint = disc.TokenEndpoint
		scopes = disc.ScopesSupported
	} else {
		base := strings.TrimRight(opts.AuthServer, "/")
		authEndpoint = base + oauthAuthorizePath
		tokenEndpoint = base + oauthTokenPath
	}

	oauthCfg := &oauth2.Config{
		ClientID: clientID,
		Endpoint: oauth2.Endpoint{
			AuthURL:   authEndpoint,
			TokenURL:  tokenEndpoint,
			AuthStyle: oauth2.AuthStyleInParams,
		},
		Scopes: scopes,
	}

	openBrowser := opts.OpenBrowser
	if openBrowser == nil {
		openBrowser = browser.Open
	}

	var authParams []oauth2.AuthCodeOption
	if opts.Resource != "" {
		authParams = append(authParams, oauth2.SetAuthURLParam("resource", opts.Resource))
	}

	tok, err := authCodePKCE(ctx, oauthCfg, opts.IO, openBrowser, authParams...)
	if err != nil {
		return nil, fmt.Errorf("authorization code exchange: %w", err)
	}

	return &config.Instance{
		URL:              opts.URL,
		TokenURL:         tokenEndpoint,
		AuthorizationURL: authEndpoint,
		Auth: config.AuthConfig{
			GrantType:    "authorization_code",
			ClientID:     clientID,
			AccessToken:  tok.AccessToken,
			RefreshToken: tok.RefreshToken,
			ExpiresAt:    tok.Expiry,
			Scopes:       scopes,
			Resource:     opts.Resource,
		},
	}, nil
}

// fileLoginResponse is the body /auth/login answers with on success.
type fileLoginResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
}

// loginPassword signs in against the API's file-based login. There is no OAuth
// authorization server in that mode, so discovery is skipped: discovery would
// name the identity provider, whose tokens this API does not accept.
func loginPassword(ctx context.Context, opts LoginOptions) (*config.Instance, error) {
	loginURL := strings.TrimRight(opts.URL, "/") + fileLoginPath
	body, err := json.Marshal(map[string]string{"username": opts.Username, "password": opts.Password})
	if err != nil {
		return nil, fmt.Errorf("encode login request: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, fileLoginTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, loginURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build login request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("login request to %s: %w", loginURL, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxLoginResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("read login response: %w", err)
	}

	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrInvalidCredentials
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrFileLoginDisabled
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("login failed: HTTP %d%s", resp.StatusCode, serverMessage(raw))
	}

	var tok fileLoginResponse
	if err := json.Unmarshal(raw, &tok); err != nil {
		return nil, fmt.Errorf("decode login response: %w", err)
	}
	if tok.AccessToken == "" {
		return nil, errors.New("login response has no access_token")
	}
	var expiresAt time.Time
	if tok.ExpiresIn > 0 {
		expiresAt = time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	}

	return &config.Instance{
		URL:      opts.URL,
		TokenURL: loginURL,
		Auth: config.AuthConfig{
			GrantType:   GrantPassword,
			Username:    opts.Username,
			AccessToken: tok.AccessToken,
			ExpiresAt:   expiresAt,
		},
	}, nil
}

// serverMessage pulls the message out of an API error body, for appending to an
// HTTP status. It returns "" when the body is not the API's error shape.
func serverMessage(raw []byte) string {
	var e struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &e) != nil || e.Message == "" {
		return ""
	}
	return ": " + e.Message
}
