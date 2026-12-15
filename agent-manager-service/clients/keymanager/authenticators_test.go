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

package keymanager_test

// Tests for the provisioning authenticators. Each turns a configured credential into a Requester
// that attaches it to every request; what is asserted is what ends up on the wire: which header, in
// what form, and when it is deliberately NOT attached.

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/clients/keymanager"
)

// seen is one request as the key manager received it.
type seen struct {
	Method string
	Path   string
	Header http.Header
	Body   string
}

// echoServer records every request and answers 200 with an empty JSON object.
type echoServer struct {
	srv  *httptest.Server
	mu   sync.Mutex
	seen []seen
}

func newEchoServer(t *testing.T) *echoServer {
	t.Helper()
	e := &echoServer{}
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		e.mu.Lock()
		e.seen = append(e.seen, seen{Method: r.Method, Path: r.URL.Path, Header: r.Header.Clone(), Body: string(body)})
		e.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{})
	}))
	t.Cleanup(e.srv.Close)
	return e
}

func (e *echoServer) last() seen {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.seen[len(e.seen)-1]
}

func (e *echoServer) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.seen)
}

// callThrough builds the requester and makes one call through it, with headers set on the request
// exactly as given (no canonicalisation).
func callThrough(t *testing.T, e *echoServer, auth keymanager.AuthConfig, method string, headers map[string]string, anonymous bool) seen {
	t.Helper()
	request, err := keymanager.NewRequester(auth, e.srv.URL+"/token", http.DefaultClient)
	require.NoError(t, err)
	var body io.Reader
	if method == http.MethodPost {
		body = strings.NewReader(`{"client_name":"x"}`)
	}
	req, err := http.NewRequestWithContext(ctx, method, e.srv.URL+"/register", body)
	require.NoError(t, err)
	for name, value := range headers {
		req.Header[name] = []string{value}
	}
	before := e.count()
	res, err := request(req, anonymous)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, res.Status)
	// A new request each call, so a call that sent nothing cannot pass on an earlier one's headers.
	require.Equal(t, before+1, e.count(), "the call reached the server")
	return e.last()
}

func decodeBasic(t *testing.T, header string) string {
	t.Helper()
	encoded, ok := strings.CutPrefix(header, "Basic ")
	require.True(t, ok, header)
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	require.NoError(t, err)
	return string(decoded)
}

func TestBasicAuth_SendsRFC7617Credentials(t *testing.T) {
	e := newEchoServer(t)
	got := callThrough(t, e, keymanager.AuthConfig{Method: keymanager.AuthBasic, Username: "alice", Password: "s3cret"}, http.MethodGet, nil, false)
	assert.Equal(t, "Basic "+base64.StdEncoding.EncodeToString([]byte("alice:s3cret")), got.Header.Get("Authorization"))

	// A colon in the password must not shift the split: only the first colon separates the two.
	got = callThrough(t, e, keymanager.AuthConfig{Method: keymanager.AuthBasic, Username: "u", Password: "a:b:c"}, http.MethodGet, nil, false)
	assert.Equal(t, "u:a:b:c", decodeBasic(t, got.Header.Get("Authorization")))
}

func TestAPIKey_HeaderAndScheme(t *testing.T) {
	e := newEchoServer(t)
	got := callThrough(t, e, keymanager.AuthConfig{Method: keymanager.AuthAPIKey, APIKey: "k-123"}, http.MethodGet, nil, false)
	assert.Equal(t, "k-123", got.Header.Get("Authorization"), "defaults to the Authorization header")

	got = callThrough(t, e, keymanager.AuthConfig{Method: keymanager.AuthAPIKey, APIKey: "k-123", HeaderName: "X-Api-Key"}, http.MethodGet, nil, false)
	assert.Equal(t, "k-123", got.Header.Get("X-Api-Key"))
	assert.Empty(t, got.Header.Get("Authorization"))

	// The scheme is configured apart from the key, so rotating the key does not mean retyping it.
	got = callThrough(t, e, keymanager.AuthConfig{Method: keymanager.AuthAPIKey, APIKey: "k-123", HeaderName: "X-Api-Key", Scheme: "Bearer"}, http.MethodGet, nil, false)
	assert.Equal(t, "Bearer k-123", got.Header.Get("X-Api-Key"))

	got = callThrough(t, e, keymanager.AuthConfig{Method: keymanager.AuthAPIKey, APIKey: "k", Scheme: "  Bearer  "}, http.MethodGet, nil, false)
	assert.Equal(t, "Bearer k", got.Header.Get("Authorization"), "a scheme is trimmed rather than emitting a double space")
}

func TestAPIKey_RefusesAHeaderThatCannotCarryACredential(t *testing.T) {
	// Refused when the requester is built: a header the transport would drop or mangle means a request
	// sent unauthenticated.
	for _, bad := range []string{"   ", "Bad Header", "with:colon", "new\nline", "Host", "content-length", "Transfer-Encoding", "CONNECTION", "Accept", "content-type"} {
		_, err := keymanager.NewRequester(keymanager.AuthConfig{Method: keymanager.AuthAPIKey, APIKey: "k", HeaderName: bad}, "", nil)
		assert.Error(t, err, "header %q must be refused", bad)
		assert.Error(t, keymanager.ValidateAPIKeyHeader(bad), "header %q must be refused", bad)
	}
	for _, good := range []string{"", "Authorization", "X-API-Key", "x-api-key", "Api_Key"} {
		assert.NoError(t, keymanager.ValidateAPIKeyHeader(good), good)
	}
	err := keymanager.ValidateAPIKeyHeader("Host")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "routed")
	// Set on every registration request first, so a key in one would never be sent.
	err = keymanager.ValidateAPIKeyHeader("Accept")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "sets that header on its registration requests")
}

func TestNewRequester_ValidatesTheCredential(t *testing.T) {
	cases := map[string]keymanager.AuthConfig{
		"client_credentials without secret": {Method: keymanager.AuthClientCredentials, ClientID: "a"},
		"client_credentials without id":     {Method: keymanager.AuthClientCredentials, ClientSecret: "s"},
		"basic without password":            {Method: keymanager.AuthBasic, Username: "u"},
		"basic without username":            {Method: keymanager.AuthBasic, Password: "p"},
		"api key missing":                   {Method: keymanager.AuthAPIKey},
		"api key with a line break":         {Method: keymanager.AuthAPIKey, APIKey: "k\nx"},
		"api key with a carriage return":    {Method: keymanager.AuthAPIKey, APIKey: "k\rx"},
		"api key in a reserved header":      {Method: keymanager.AuthAPIKey, APIKey: "k", HeaderName: "Host"},
		"mtls is not offered":               {Method: "mtls"},
		"unknown method":                    {Method: "magic"},
	}
	for name, auth := range cases {
		_, err := keymanager.NewRequester(auth, "https://idp.example.com/token", nil)
		assert.Error(t, err, name)
	}
}

func TestRequesters_NeverOverwriteACallersAuthorizationHeader(t *testing.T) {
	// This is what lets a driver send a credential that is not the platform's (an RFC 7592
	// registration access token) through the same requester that otherwise attaches the platform's.
	e := newEchoServer(t)
	for name, auth := range map[string]keymanager.AuthConfig{
		"basic":              {Method: keymanager.AuthBasic, Username: "platform", Password: "platform-secret"},
		"api key":            {Method: keymanager.AuthAPIKey, APIKey: "platform-key"},
		"client credentials": {Method: keymanager.AuthClientCredentials, ClientID: "platform", ClientSecret: "platform-secret"},
	} {
		got := callThrough(t, e, auth, http.MethodGet, map[string]string{"Authorization": "Bearer caller-token"}, false)
		assert.Equal(t, []string{"Bearer caller-token"}, got.Header.Values("Authorization"), name)

		// Header names are case-insensitive on the wire; a case-sensitive check would attach a second,
		// conflicting credential.
		got = callThrough(t, e, auth, http.MethodGet, map[string]string{"authorization": "Bearer caller-token"}, false)
		assert.Equal(t, []string{"Bearer caller-token"}, got.Header.Values("Authorization"), "%s: exactly one credential, the caller's", name)
	}
	for _, s := range e.seen {
		assert.NotEqual(t, "/token", s.Path, "no provisioning token is minted for a request that carries its own credential")
	}
}

func TestAPIKey_AGenuinelyDifferentHeaderIsLeftAlongsideTheCallers(t *testing.T) {
	e := newEchoServer(t)
	got := callThrough(t, e, keymanager.AuthConfig{Method: keymanager.AuthAPIKey, APIKey: "platform-key", HeaderName: "X-API-Key"},
		http.MethodGet, map[string]string{"Authorization": "Bearer rat"}, false)
	assert.Equal(t, "Bearer rat", got.Header.Get("Authorization"))
	assert.Equal(t, "platform-key", got.Header.Get("X-Api-Key"))

	got = callThrough(t, e, keymanager.AuthConfig{Method: keymanager.AuthAPIKey, APIKey: "platform-key", HeaderName: "X-API-Key"},
		http.MethodGet, map[string]string{"x-api-key": "callers-own"}, false)
	assert.Equal(t, []string{"callers-own"}, got.Header.Values("X-Api-Key"), "a same-named header the caller set wins")
}

func TestRequesters_SendAnonymousRequestsWithNoCredential(t *testing.T) {
	// A token request carries the developer's own client_secret in the body and sets no Authorization
	// header. Without anonymous the platform's credential would be attached, and the key manager would
	// reject the request as invalid_client.
	e := newEchoServer(t)
	for name, auth := range map[string]keymanager.AuthConfig{
		"basic":              {Method: keymanager.AuthBasic, Username: "platform", Password: "p"},
		"api key":            {Method: keymanager.AuthAPIKey, APIKey: "platform-key"},
		"api key elsewhere":  {Method: keymanager.AuthAPIKey, APIKey: "platform-key", HeaderName: "X-API-Key"},
		"client credentials": {Method: keymanager.AuthClientCredentials, ClientID: "platform", ClientSecret: "platform-secret"},
	} {
		got := callThrough(t, e, auth, http.MethodPost, nil, true)
		assert.Empty(t, got.Header.Values("Authorization"), name)
		assert.Empty(t, got.Header.Values("X-Api-Key"), name)
	}
	for _, s := range e.seen {
		assert.NotEqual(t, "/token", s.Path, "no provisioning token is minted for an anonymous request")
	}
}

func TestRequesters_TheCallersRequestSurvivesTheCredentialBeingAttached(t *testing.T) {
	e := newEchoServer(t)
	got := callThrough(t, e, keymanager.AuthConfig{Method: keymanager.AuthAPIKey, APIKey: "k"}, http.MethodPost,
		map[string]string{"Content-Type": "application/json"}, false)
	assert.Equal(t, http.MethodPost, got.Method)
	assert.Equal(t, "/register", got.Path)
	assert.Equal(t, `{"client_name":"x"}`, got.Body)
	assert.Equal(t, "application/json", got.Header.Get("Content-Type"))
	assert.Equal(t, "k", got.Header.Get("Authorization"))
}

// tokenServer is a token endpoint that issues tok-<n> and counts the requests it receives, plus a
// registration endpoint that records the Authorization header.
type tokenServer struct {
	srv       *httptest.Server
	issued    atomic.Int32
	status    int
	body      string
	mu        sync.Mutex
	tokenReqs []seen
	authSeen  []string
	// When set, a token request reports its arrival on arrived and waits for hold to close.
	hold, arrived chan struct{}
	// A provisioning token the server no longer accepts.
	revoked string
}

func newTokenServer(t *testing.T) *tokenServer {
	t.Helper()
	s := &tokenServer{status: http.StatusOK}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" && s.hold != nil {
			s.arrived <- struct{}{}
			<-s.hold
		}
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.URL.Path != "/token" {
			s.authSeen = append(s.authSeen, r.Header.Get("Authorization"))
			if s.revoked != "" && r.Header.Get("Authorization") == "Bearer "+s.revoked {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid_token"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{})
			return
		}
		s.tokenReqs = append(s.tokenReqs, seen{Method: r.Method, Header: r.Header.Clone(), Body: string(body)})
		if s.status != http.StatusOK || s.body != "" {
			w.WriteHeader(s.status)
			_, _ = io.WriteString(w, s.body)
			return
		}
		n := s.issued.Add(1)
		writeJSON(w, http.StatusOK, map[string]any{"access_token": "tok-" + string(rune('0'+n)), "expires_in": 3600})
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *tokenServer) requester(t *testing.T, auth keymanager.AuthConfig) keymanager.Requester {
	t.Helper()
	auth.Method = keymanager.AuthClientCredentials
	request, err := keymanager.NewRequester(auth, s.srv.URL+"/token", http.DefaultClient)
	require.NoError(t, err)
	return request
}

func (s *tokenServer) register(t *testing.T, request keymanager.Requester) (*keymanager.Response, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.srv.URL+"/register", strings.NewReader("{}"))
	require.NoError(t, err)
	return request(req, false)
}

func TestClientCredentials_MintsCachesAndPresentsAProvisioningToken(t *testing.T) {
	s := newTokenServer(t)
	request := s.requester(t, keymanager.AuthConfig{
		ClientID: "platform", ClientSecret: "platform-secret",
		Scopes: []string{"internal_dcr_create", "internal_dcr_view"}, Resource: "https://idp.example.com/dcr",
	})
	for range 3 {
		_, err := s.register(t, request)
		require.NoError(t, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	require.Len(t, s.tokenReqs, 1, "the token is cached across calls")
	tokenReq := s.tokenReqs[0]
	assert.Equal(t, "platform:platform-secret", decodeBasic(t, tokenReq.Header.Get("Authorization")), "client_secret_basic")
	assert.Equal(t, "application/x-www-form-urlencoded", tokenReq.Header.Get("Content-Type"))
	form, err := url.ParseQuery(tokenReq.Body)
	require.NoError(t, err)
	assert.Equal(t, url.Values{
		"grant_type": {"client_credentials"},
		"scope":      {"internal_dcr_create internal_dcr_view"},
		"resource":   {"https://idp.example.com/dcr"}, // RFC 8707
	}, form, "exactly these parameters, and no client_secret: it goes in the header")
	assert.Equal(t, []string{"Bearer tok-1", "Bearer tok-1", "Bearer tok-1"}, s.authSeen)
}

// A cached token the key manager revoked is dropped: the call it failed is not replayed, but the next
// one gets a new token.
func TestClientCredentials_ARevokedTokenIsNotUsedAgain(t *testing.T) {
	s := newTokenServer(t)
	request := s.requester(t, keymanager.AuthConfig{ClientID: "platform", ClientSecret: "platform-secret"})
	res, err := s.register(t, request)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, res.Status)

	s.mu.Lock()
	s.revoked = "tok-1"
	s.mu.Unlock()
	res, err = s.register(t, request)
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, res.Status, "the refused call is answered, not retried")

	res, err = s.register(t, request)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, res.Status)
	assert.Equal(t, int32(2), s.issued.Load())
	s.mu.Lock()
	defer s.mu.Unlock()
	assert.Equal(t, []string{"Bearer tok-1", "Bearer tok-1", "Bearer tok-2"}, s.authSeen)
}

func TestClientCredentials_ConcurrentMissesMakeOneTokenRequest(t *testing.T) {
	s := newTokenServer(t)
	// The first token request is held, so the other callers miss the cache while it is in flight.
	s.hold, s.arrived = make(chan struct{}), make(chan struct{}, 8)
	joined := make(chan struct{}, 8)
	t.Cleanup(keymanager.SetJoinedFetchHook(func() { joined <- struct{}{} }))
	request := s.requester(t, keymanager.AuthConfig{ClientID: "platform", ClientSecret: "platform-secret"})
	// The workers' requests can be cancelled, so a failed barrier never leaves one waiting.
	workCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequestWithContext(workCtx, http.MethodGet, s.srv.URL+"/register", nil)
			_, err := request(req, false)
			assert.NoError(t, err)
		}()
	}
	// Every caller has joined the one fetch before its response is released. A caller that never
	// joins fails the test, and the held response is released all the same, so nothing hangs.
	deadline := time.After(10 * time.Second)
	for i := 0; i < 8; i++ {
		select {
		case <-joined:
		case <-deadline:
			close(s.hold)
			cancel()
			wg.Wait()
			t.Fatalf("only %d of 8 callers joined the token fetch", i)
		}
	}
	close(s.hold)
	wg.Wait()
	assert.Equal(t, int32(1), s.issued.Load(), "every caller waited for the one request in flight")
	assert.Len(t, s.arrived, 1, "no second token request was made")
}

func TestClientCredentials_ClassifiesARefusedProvisioningCredential(t *testing.T) {
	cases := []struct {
		status int
		body   string
		reason string
	}{
		{http.StatusUnauthorized, `{"error":"invalid_client","echo":"platform-secret"}`, keymanager.ReasonProvisioningCredentialRejected},
		{http.StatusBadRequest, `{"error":"invalid_target"}`, keymanager.ReasonProvisioningCredentialRejected},
		{http.StatusForbidden, ``, keymanager.ReasonProvisioningCredentialRejected},
		{http.StatusInternalServerError, `oops`, keymanager.ReasonUpstreamError},
		{http.StatusOK, `{"token_type":"Bearer"}`, keymanager.ReasonUpstreamError},
	}
	for _, c := range cases {
		s := newTokenServer(t)
		s.status, s.body = c.status, c.body
		request := s.requester(t, keymanager.AuthConfig{ClientID: "platform", ClientSecret: "platform-secret"})
		_, err := s.register(t, request)
		callErr := callError(t, err)
		assert.Equal(t, c.reason, callErr.Reason, "HTTP %d", c.status)
		assert.NotContains(t, callErr.Detail, "platform-secret", "an echoed secret is redacted")
		s.mu.Lock()
		assert.Empty(t, s.authSeen, "the registration call is never sent without a token")
		s.mu.Unlock()
	}

	// The driver passes such a classified failure on as it is, rather than as "unreachable".
	s := newTokenServer(t)
	s.status, s.body = http.StatusUnauthorized, `{"error":"invalid_client"}`
	km, ok := keymanager.New("custom", keymanager.Config{RegistrationEndpoint: s.srv.URL + "/register"},
		s.requester(t, keymanager.AuthConfig{ClientID: "platform", ClientSecret: "platform-secret"}))
	require.True(t, ok)
	_, err := km.CreateKey(ctx, map[string]any{"client_name": "x"})
	assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, callError(t, err).Reason)

	// An unreachable token endpoint is a connectivity problem.
	s.srv.Close()
	_, err = km.CreateKey(ctx, map[string]any{"client_name": "x"})
	assert.Equal(t, keymanager.ReasonUnreachable, callError(t, err).Reason)
}

func TestAnonymous_SendsWithNoCredentialAndBoundsTheAnswer(t *testing.T) {
	big := strings.Repeat("x", 1<<20+1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/big" {
			_, _ = io.WriteString(w, big)
			return
		}
		assert.Empty(t, r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusTeapot)
	}))
	defer srv.Close()
	request := keymanager.Anonymous(http.DefaultClient)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/x", nil)
	require.NoError(t, err)
	res, err := request(req, false)
	require.NoError(t, err)
	assert.Equal(t, http.StatusTeapot, res.Status, "any status is an answer, not a transport failure")

	req, err = http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/big", nil)
	require.NoError(t, err)
	_, err = request(req, false)
	var callErr *keymanager.CallError
	require.ErrorAs(t, err, &callErr, "an answer over the size ceiling is refused")
	assert.Equal(t, keymanager.ReasonUpstreamError, callErr.Reason, "the server answered, so it is not unreachable")
	assert.Contains(t, callErr.Detail, "exceeds")
}
