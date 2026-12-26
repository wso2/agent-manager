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

package keymanager

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/utils"
	"github.com/wso2/agent-manager/agent-manager-service/utils/ssrf"
)

func requireCallError(t *testing.T, err error) *CallError {
	t.Helper()
	var callErr *CallError
	require.ErrorAs(t, err, &callErr)
	return callErr
}

func TestUnreachableNamesTheTransportFailure(t *testing.T) {
	cases := map[string]struct {
		err  error
		want string
	}{
		"certificate for another host": {x509.HostnameError{Host: "km.example.com"}, "not issued for its host name"},
		"unknown authority":            {x509.UnknownAuthorityError{}, "not signed by a trusted certificate authority"},
		"invalid certificate":          {x509.CertificateInvalidError{Reason: x509.Expired}, "It may have expired"},
		"verification failed":          {&tls.CertificateVerificationError{Err: errors.New("bad chain")}, "could not be verified"},
		"unknown host":                 {&net.DNSError{Err: "no such host", Name: "km.invalid", IsNotFound: true}, "does not resolve"},
		"refused":                      {fmt.Errorf("dial: %w", syscall.ECONNREFUSED), "refused the connection"},
		"timeout":                      {fmt.Errorf("post: %w", context.DeadlineExceeded), "did not answer in time"},
		"cancelled":                    {fmt.Errorf("post: %w", context.Canceled), "cancelled before the key manager answered"},
		"private address":              {fmt.Errorf("dial: %w", ssrf.ErrHostNotPublic), "not one the platform may call"},
		"invalid URL":                  {fmt.Errorf("dial: %w", utils.ErrInvalidURL), "not one the platform may call"},
		"anything else":                {errors.New("connection reset by 10.0.0.7"), "The connection to the key manager failed."},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			callErr := requireCallError(t, unreachable("token endpoint https://km.internal/token", tc.err))
			assert.Equal(t, ReasonUnreachable, callErr.Reason)
			assert.Contains(t, callErr.Message, tc.want)
			// The transport error names hosts and addresses: it goes to Detail only.
			assert.NotContains(t, callErr.Message, "km.internal")
			assert.NotContains(t, callErr.Message, "10.0.0.7", "nor the transport error's own address")
			assert.Contains(t, callErr.Detail, "km.internal")
		})
	}

	t.Run("an error already classified is kept", func(t *testing.T) {
		classified := &CallError{Reason: ReasonProvisioningCredentialRejected, Message: "invalid_client"}
		assert.Same(t, classified, requireCallError(t, unreachable("token endpoint", fmt.Errorf("wrapped: %w", classified))))
	})
}

func TestBaseRefusesWhatADriverDoesNotImplement(t *testing.T) {
	b := NewBase("plain", KeyCreationRegister, Config{}, nil)
	ctx := context.Background()

	_, err := b.CreateKey(ctx, map[string]any{})
	assert.Equal(t, ReasonUnsupportedOperation, requireCallError(t, err).Reason)
	_, err = b.GetKey(ctx, "client", nil)
	assert.Equal(t, ReasonUnsupportedOperation, requireCallError(t, err).Reason)
	_, err = b.UpdateKey(ctx, "client", map[string]any{}, nil)
	assert.Equal(t, ReasonUnsupportedOperation, requireCallError(t, err).Reason)
	err = b.DeleteKey(ctx, "client", nil)
	assert.Equal(t, ReasonUnsupportedOperation, requireCallError(t, err).Reason)
	// No token endpoint: nothing to ask for a token.
	_, err = b.RequestToken(ctx, "client", "secret", TokenOptions{})
	callErr := requireCallError(t, err)
	assert.Equal(t, ReasonUnsupportedOperation, callErr.Reason)
	assert.Contains(t, callErr.Detail, "plain does not implement RequestToken")
}

func TestRequestTokenReportsARequestThatCannotBeSent(t *testing.T) {
	ctx := context.Background()

	t.Run("an endpoint that is not a URL", func(t *testing.T) {
		b := NewBase("plain", KeyCreationRegister, Config{TokenEndpoint: "https://km.example.com/\x7f"}, Anonymous(http.DefaultClient))
		_, err := b.RequestToken(ctx, "client", "secret", TokenOptions{})
		assert.Equal(t, ReasonUnreachable, requireCallError(t, err).Reason)
	})

	t.Run("a driver built without a requester", func(t *testing.T) {
		b := NewBase("plain", KeyCreationRegister, Config{TokenEndpoint: "https://km.example.com/token"}, nil)
		_, err := b.RequestToken(ctx, "client", "secret", TokenOptions{})
		callErr := requireCallError(t, err)
		assert.Equal(t, ReasonUnreachable, callErr.Reason)
		assert.Contains(t, callErr.Detail, "plain was built without a requester")
	})
}

func TestCallReportsARequestThatCannotBeBuilt(t *testing.T) {
	b := NewBase("plain", KeyCreationRegister, Config{RegistrationEndpoint: "https://km.example.com/register"}, Anonymous(http.DefaultClient))
	ctx := context.Background()

	_, err := b.Call(ctx, http.MethodPost, b.RegistrationEndpoint, map[string]any{"bad": make(chan int)}, []int{http.StatusCreated}, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "encoding the request body")

	_, err = b.Call(ctx, http.MethodGet, "https://km.example.com/\x7f", nil, []int{http.StatusOK}, nil)
	assert.Equal(t, ReasonUnreachable, requireCallError(t, err).Reason)
}

func TestParseTakesJSONThatIsNotAnObjectAsEmpty(t *testing.T) {
	b := NewBase("plain", KeyCreationRegister, Config{}, nil)
	for _, body := range []string{"null", "[1, 2]", `"text"`, "  "} {
		got, err := b.parse([]byte(body))
		require.NoError(t, err, body)
		assert.Empty(t, got, body)
	}
}

func TestLogsCarryNoURLCredentials(t *testing.T) {
	assert.Equal(t, "https://km.example.com/clients/c1", logURL("https://user:pass@km.example.com/clients/c1?access_token=t0k3n#frag"))
	assert.Equal(t, "https://km.example.com/token", logURL("https://km.example.com/token?"))
	assert.Equal(t, "(unparseable URL)", logURL("https://km.example.com/%zz"))

	transport := &url.Error{Op: "Post", URL: "https://km.example.com/token?client_secret=s3cr3t", Err: errors.New("connection reset")}
	got := transportError(transport)
	assert.Equal(t, "Post https://km.example.com/token: connection reset", got)
	assert.NotContains(t, got, "s3cr3t")
	assert.Equal(t, "plain failure", transportError(errors.New("plain failure")))

	// A call that gets no answer logs its target without the query a key manager put in a client URI.
	b := NewBase("plain", KeyCreationRegister, Config{RegistrationEndpoint: "https://km.example.com/register"},
		func(r *http.Request, _ bool) (*Response, error) {
			return nil, &url.Error{Op: "Get", URL: r.URL.String(), Err: errors.New("connection refused")}
		})
	_, err := b.Call(context.Background(), http.MethodGet, "https://km.example.com/register/c1?registration_token=rat-1", nil, []int{200},
		&Registration{AccessToken: "rat-1"})
	callErr := requireCallError(t, err)
	assert.NotContains(t, callErr.Detail, "rat-1")
	assert.Contains(t, callErr.Detail, "https://km.example.com/register/c1")
}

func TestTheLogKeepsOnlyTheAllowlistedErrorFields(t *testing.T) {
	body := []byte(`{"error":"invalid_client","error_description":"unknown client","refresh_token":"rt-secret-1","trace":"at com.example.Foo"}`)
	got := describeUpstreamAnswer(body)
	assert.Equal(t, "invalid_client: unknown client", got)
	assert.NotContains(t, got, "rt-secret-1", "a member outside the allowlist is never logged")
	assert.NotContains(t, got, "com.example")
	assert.Equal(t, "(no error fields in the answer)", describeUpstreamAnswer([]byte("<html>Internal error rt-secret-1</html>")),
		"a body that is not a JSON object is not logged")
	assert.Equal(t, "(no error fields in the answer)", describeUpstreamAnswer([]byte(`{"debug":"rt-secret-1"}`)))
	assert.Equal(t, "(no response body)", describeUpstreamAnswer([]byte("  ")))
	long := []byte(`{"error_description":"` + strings.Repeat("é", maxMessageChars+10) + `"}`)
	assert.Equal(t, maxMessageChars, len([]rune(strings.TrimSuffix(describeUpstreamAnswer(long), "..."))), "bounded")
}

func TestASuccessfulAnswerWithoutWhatWasExpectedIsLoggedByMemberNames(t *testing.T) {
	got := describeMembers([]byte(`{"token_type":"Bearer","refresh_token":"rt-secret-1","id_token":"eyJ.x.y"}`))
	assert.Equal(t, "members [id_token, refresh_token, token_type]", got)
	assert.NotContains(t, got, "rt-secret-1", "values may be credentials, so none is logged")
	assert.Equal(t, "(empty body)", describeMembers(nil))
	assert.Equal(t, "(not a JSON object)", describeMembers([]byte("access denied")))
	assert.Equal(t, "members [error]", describeMembers([]byte(`{"error":"x","client-secret-1":1}`), "client-secret-1"),
		"a name holding a credential sent is left out")
}

func TestToDcrBodyJoinsAScopeListOfAnyValues(t *testing.T) {
	body := ToDcrBody(map[string]any{"scope": []any{"read", nil, 7}})
	assert.Equal(t, "read  7", body["scope"])
}

func TestPositiveSecondsReadsNumbersAndStrings(t *testing.T) {
	cases := map[string]struct {
		in   any
		want int
	}{
		"number":   {float64(3600), 3600},
		"string":   {" 120 ", 120},
		"zero":     {float64(0), 0},
		"negative": {float64(-5), 0},
		"garbage":  {"soon", 0},
		"absent":   {nil, 0},
		"boolean":  {true, 0},
		// Out of range: ParseFloat reads "1e1000" as infinity, which no int holds.
		"string out of range": {"1e1000", 0},
		"number out of range": {float64(1e300), 0},
		"past an int32":       {"2147483648", 0},
		"an int32's largest":  {float64(2147483647), 2147483647},
		"under a second":      {0.5, 0},
	}
	for name, tc := range cases {
		assert.Equal(t, tc.want, positiveSeconds(tc.in), name)
	}
}

func TestSendReportsABodyCutShort(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// Promise more than is sent, then drop the connection.
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("{\"partial\":"))
	}))
	defer srv.Close()

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, nil)
	require.NoError(t, err)
	_, err = send(srv.Client(), req)
	require.Error(t, err)
}

func TestClientCredentialsTokenRequestThatCannotBeSent(t *testing.T) {
	c := &clientCredentials{client: http.DefaultClient, tokenEndpoint: "https://km.example.com/\x7f", clientID: "id", clientSecret: "secret"}
	_, err := c.fetchToken(context.Background())
	assert.Equal(t, ReasonUnreachable, requireCallError(t, err).Reason)
}

// A 401 is recognised however it arrived: as a response, as a body that could not be read, or as a
// response too large to read.
func TestUnauthorizedReadsTheStatusOfEveryAnswerShape(t *testing.T) {
	assert.True(t, unauthorized(&Response{Status: http.StatusUnauthorized}, nil))
	assert.True(t, unauthorized(nil, fmt.Errorf("call: %w", &unreadBody{status: http.StatusUnauthorized, err: io.ErrUnexpectedEOF})))
	assert.True(t, unauthorized(nil, &CallError{Reason: ReasonUpstreamError, UpstreamStatus: http.StatusUnauthorized}))
	assert.False(t, unauthorized(&Response{Status: http.StatusForbidden}, nil))
	assert.False(t, unauthorized(nil, &unreadBody{status: http.StatusOK, err: io.ErrUnexpectedEOF}))
	assert.False(t, unauthorized(nil, errors.New("connection reset")))
	assert.ErrorIs(t, &unreadBody{status: 401, err: io.ErrUnexpectedEOF}, io.ErrUnexpectedEOF, "the read error is still the error")
}

func TestClientCredentialsTokenWithoutALifetimeIsUsedOnce(t *testing.T) {
	var fetched atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetched.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"provisioning-token"}`))
	}))
	defer srv.Close()

	c := &clientCredentials{client: srv.Client(), tokenEndpoint: srv.URL, clientID: "id", clientSecret: "secret"}
	for range 2 {
		token, err := c.accessToken(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "provisioning-token", token)
	}
	// The server's default lifetime is unknown, so no guess at it keeps the token.
	assert.Empty(t, c.token)
	assert.Equal(t, int32(2), fetched.Load(), "each call fetches its own token")
}

func TestATokenCachedWhileAFetchWasStartingIsNotFetchedAgain(t *testing.T) {
	var fetched atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetched.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"fetched","expires_in":3600}`))
	}))
	defer srv.Close()

	c := &clientCredentials{client: srv.Client(), tokenEndpoint: srv.URL, clientID: "id", clientSecret: "secret"}
	// What the shared fetch finds when another fetch has just finished: a cached token.
	c.token, c.expiry = "cached", time.Now().Add(time.Hour)
	token, err := c.sharedFetch(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "cached", token)
	assert.Zero(t, fetched.Load())
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestTheProductionClientSendsOnlyHTTPS(t *testing.T) {
	client := withoutRedirects(nil)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://km.example.com/register", nil)
	require.NoError(t, err)
	_, err = client.Do(req) //nolint:bodyclose // refused before any response exists
	require.ErrorIs(t, err, errNotHTTPS)
	assert.ErrorIs(t, err, utils.ErrInvalidURL, "so it is reported as an address the platform may not call")

	sent := 0
	next := roundTripFunc(func(*http.Request) (*http.Response, error) {
		sent++
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})
	req, err = http.NewRequestWithContext(context.Background(), http.MethodGet, "https://km.example.com/register", nil)
	require.NoError(t, err)
	res, err := httpsOnly{next: next}.RoundTrip(req)
	require.NoError(t, err)
	_ = res.Body.Close()
	assert.Equal(t, 1, sent, "an https request is passed on")
}

func TestASharedProvisioningTokenFetchOutlivesTheCallerThatStartedIt(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseHandler := func() { releaseOnce.Do(func() { close(release) }) }
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"provisioning-token","expires_in":3600}`))
	}))
	defer srv.Close()
	// Runs before srv.Close, which waits for the handler: a failed assertion must not hang the suite.
	defer releaseHandler()
	c := &clientCredentials{client: srv.Client(), tokenEndpoint: srv.URL, clientID: "id", clientSecret: "secret"}

	first, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := c.accessToken(first)
		done <- err
	}()
	require.Eventually(t, func() bool { return hits.Load() == 1 }, 5*time.Second, 10*time.Millisecond)
	cancel()
	var err error
	select {
	case err = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the caller that gave up is still waiting for the shared fetch")
	}
	assert.Equal(t, ReasonUnreachable, requireCallError(t, err).Reason, "the caller that gave up is told so")

	releaseHandler()
	token, err := c.accessToken(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "provisioning-token", token)
	assert.Equal(t, int32(1), hits.Load(), "the fetch the first caller started still completed, and was shared")
}

func TestClientBasicAuthFormEncodesEachPart(t *testing.T) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://km.example.com/token", nil)
	require.NoError(t, err)
	setClientBasicAuth(req, "client:with colon", "s+e/c=ret")
	user, password, ok := req.BasicAuth()
	require.True(t, ok)
	assert.Equal(t, "client%3Awith+colon", user, "RFC 6749 §2.3.1")
	assert.Equal(t, "s%2Be%2Fc%3Dret", password)
}

func TestCallSendsThePlatformCredentialOnlyToTheRegistrationEndpointsServer(t *testing.T) {
	var sent []string
	record := func(req *http.Request, _ bool) (*Response, error) {
		sent = append(sent, req.URL.String())
		return &Response{Status: http.StatusOK}, nil
	}
	b := NewBase("plain", KeyCreationRegister, Config{RegistrationEndpoint: "https://km.example.com/register"}, record)
	ctx := context.Background()

	_, err := b.Call(ctx, http.MethodGet, "https://elsewhere.example.com/clients/c1", nil, []int{http.StatusOK}, &Registration{})
	callErr := requireCallError(t, err)
	assert.Equal(t, ReasonUpstreamError, callErr.Reason)
	assert.Contains(t, callErr.Message, "different server")
	assert.Empty(t, sent, "nothing is sent")

	_, err = b.Call(ctx, http.MethodGet, "https://elsewhere.example.com/clients/c1", nil, []int{http.StatusOK}, &Registration{AccessToken: "rat"})
	require.NoError(t, err, "the client's own registration access token may go there")
	_, err = b.Call(ctx, http.MethodGet, "https://KM.example.com/clients/c1", nil, []int{http.StatusOK}, nil)
	require.NoError(t, err, "another path on the same server is fine")
	assert.Equal(t, []string{"https://elsewhere.example.com/clients/c1", "https://KM.example.com/clients/c1"}, sent)

	assert.False(t, SameOrigin("https://km.example.com/x", "://bad"))
	assert.False(t, SameOrigin("http://km.example.com/x", "https://km.example.com/register"), "the scheme counts")
	assert.True(t, SameOrigin("https://km.example.com:443/clients/c1", "https://km.example.com/register"), "an explicit default port is the same origin")
	assert.True(t, SameOrigin("http://KM.example.com/c", "http://km.example.com:80/register"))
	assert.False(t, SameOrigin("https://km.example.com:8443/c", "https://km.example.com/register"), "another port is not")
	assert.True(t, SameOrigin("https://km.example.com:0443/c", "https://km.example.com/register"), "a port is a number, as a browser reads it")
	assert.True(t, SameOrigin("https://[2606:4700:4700::1111]/c", "https://[2606:4700:4700:0:0:0:0:1111]/register"), "an IP literal in any spelling")
	assert.False(t, SameOrigin("https://other.example.com/c", "https://km.example.com/register"))
}

func TestCallRedactsTheProvisioningCredentialFromWhatTheServerSays(t *testing.T) {
	echo := func(*http.Request, bool) (*Response, error) {
		return &Response{Status: http.StatusBadRequest, Body: []byte(`{"error":"invalid_request","error_description":"credential platform-secret is not allowed"}`)}, nil
	}
	b := NewBase("plain", KeyCreationRegister, Config{RegistrationEndpoint: "https://km.example.com/register", Secrets: []string{"platform-secret"}}, echo)
	_, err := b.Call(context.Background(), http.MethodPost, b.RegistrationEndpoint, map[string]any{}, []int{http.StatusCreated}, nil)
	callErr := requireCallError(t, err)
	assert.NotContains(t, callErr.Message, "platform-secret")
	assert.NotContains(t, callErr.Detail, "platform-secret")
	assert.Contains(t, callErr.Message, "[REDACTED]")
}

func TestTheLogLeavesOutAnAnswerHoldingASecretTooShortToRedact(t *testing.T) {
	assert.Equal(t, "(no error fields in the answer)", describeUpstreamAnswer([]byte(`{"error":"bad secret abc"}`), "abc"))
	assert.Equal(t, "bad secret", describeUpstreamAnswer([]byte(`{"error":"bad secret"}`), "abc", ""), "a short secret that is not there costs nothing")
	assert.Equal(t, "HTTP 401 Unauthorized", answerMessage(http.StatusUnauthorized, []byte(`{"error":"abc refused"}`), "abc"))
}

func TestACallWithARegistrationTokenCarriesNoPlatformCredential(t *testing.T) {
	var anonymousSeen []bool
	record := func(_ *http.Request, anonymous bool) (*Response, error) {
		anonymousSeen = append(anonymousSeen, anonymous)
		return &Response{Status: http.StatusOK}, nil
	}
	b := NewBase("plain", KeyCreationRegister, Config{RegistrationEndpoint: "https://km.example.com/register"}, record)
	_, err := b.Call(context.Background(), http.MethodGet, "https://km.example.com/register/c1", nil, []int{http.StatusOK}, &Registration{AccessToken: "rat"})
	require.NoError(t, err)
	_, err = b.Call(context.Background(), http.MethodGet, "https://km.example.com/register/c1", nil, []int{http.StatusOK}, nil)
	require.NoError(t, err)
	assert.Equal(t, []bool{true, false}, anonymousSeen, "the registration token alone authenticates its call")

	// An API key in its own header would otherwise be sent beside the registration token.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Get("X-API-Key"))
		assert.Equal(t, "Bearer rat", r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	request, err := NewRequester(AuthConfig{Method: AuthAPIKey, HeaderName: "X-API-Key", APIKey: "platform-key"}, "", srv.Client())
	require.NoError(t, err)
	b = NewBase("plain", KeyCreationRegister, Config{RegistrationEndpoint: srv.URL + "/register"}, request)
	_, err = b.Call(context.Background(), http.MethodGet, srv.URL+"/register/c1", nil, []int{http.StatusOK}, &Registration{AccessToken: "rat"})
	require.NoError(t, err)
}

func TestCallRedactsTheCredentialTheRequesterAttached(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_request","error_description":"bad header ` + r.Header.Get("X-API-Key") + `"}`))
	}))
	defer srv.Close()
	request, err := NewRequester(AuthConfig{Method: AuthAPIKey, HeaderName: "X-API-Key", APIKey: "minted-or-stored-key"}, "", srv.Client())
	require.NoError(t, err)
	b := NewBase("plain", KeyCreationRegister, Config{RegistrationEndpoint: srv.URL + "/register"}, request)
	_, err = b.Call(context.Background(), http.MethodPost, b.RegistrationEndpoint, map[string]any{}, []int{http.StatusCreated}, nil)
	callErr := requireCallError(t, err)
	assert.NotContains(t, callErr.Message, "minted-or-stored-key")
	assert.NotContains(t, callErr.Detail, "minted-or-stored-key")
}

func TestRequestersListTheCredentialsTheyAttach(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			_, _ = w.Write([]byte(`{"access_token":"provisioning-token","expires_in":3600}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	newReq := func(header string) *http.Request {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+"/register", nil)
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		return req
	}
	for name, tc := range map[string]struct {
		auth AuthConfig
		want []string
	}{
		"basic":              {AuthConfig{Method: AuthBasic, Username: "admin", Password: "admin-password"}, []string{"admin-password", base64.StdEncoding.EncodeToString([]byte("admin:admin-password"))}},
		"api key":            {AuthConfig{Method: AuthAPIKey, APIKey: "the-key"}, []string{"the-key"}},
		"client credentials": {AuthConfig{Method: AuthClientCredentials, ClientID: "id", ClientSecret: "secret"}, []string{"provisioning-token"}},
	} {
		t.Run(name, func(t *testing.T) {
			request, err := NewRequester(tc.auth, srv.URL+"/token", srv.Client())
			require.NoError(t, err)
			res, err := request(newReq(""), false)
			require.NoError(t, err)
			assert.Equal(t, tc.want, res.Credentials)
			res, err = request(newReq("Bearer own"), false)
			require.NoError(t, err)
			assert.Empty(t, res.Credentials, "nothing attached, nothing listed")
		})
	}
}

func TestTheTokenPathsRedactTheEncodedBasicCredential(t *testing.T) {
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid_client","error_description":"bad ` + r.Header.Get("Authorization") + `"}`))
	}))
	defer echo.Close()
	encoded := clientBasicCredential("client-1", "developer-secret")

	b := NewBase("plain", KeyCreationRegister, Config{TokenEndpoint: echo.URL}, Anonymous(echo.Client()))
	_, err := b.RequestToken(context.Background(), "client-1", "developer-secret", TokenOptions{AuthMethod: "client_secret_basic"})
	callErr := requireCallError(t, err)
	assert.NotContains(t, callErr.Message, encoded)
	assert.NotContains(t, callErr.Detail, encoded)

	c := &clientCredentials{client: echo.Client(), tokenEndpoint: echo.URL, clientID: "client-1", clientSecret: "developer-secret"}
	_, err = c.fetchToken(context.Background())
	callErr = requireCallError(t, err)
	assert.NotContains(t, callErr.Message, encoded)
	assert.NotContains(t, callErr.Detail, encoded)
}

func TestTheLogRedactsAJSONEscapedSecret(t *testing.T) {
	secret := `pa"ss\word`
	body, err := json.Marshal(map[string]string{"error": "bad secret " + secret})
	require.NoError(t, err)
	got := describeUpstreamAnswer(body, secret)
	assert.NotContains(t, got, secret)
	assert.NotContains(t, got, jsonEscaped(secret))
	assert.Equal(t, "bad secret [REDACTED]", got)
}

func TestAFailedProvisioningTokenFetchIsMarkedAsSuch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	request, err := NewRequester(AuthConfig{Method: AuthClientCredentials, ClientID: "id", ClientSecret: "secret"}, srv.URL+"/token", srv.Client())
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+"/register", nil)
	require.NoError(t, err)
	_, err = request(req, false)
	callErr := requireCallError(t, err)
	assert.True(t, callErr.CredentialFetch, "the 404 is the token endpoint's, not the call's")
	assert.Equal(t, http.StatusNotFound, callErr.UpstreamStatus)
}

func TestTheLogRedactsASecretInAnyJSONSpelling(t *testing.T) {
	// The secret abc"def spelled with a \u escape for its quote, which a match on the raw body misses.
	spelled := []byte(`{"error":"bad x abc\u0022def","detail":["abc\u0022def"]}`)
	require.True(t, json.Valid(spelled), "the fixture is a JSON document")
	require.NotContains(t, string(spelled), `abc"def`, "and does not spell the secret as written")
	assert.Equal(t, "bad x [REDACTED]", describeUpstreamAnswer(spelled, `abc"def`), "redacted once decoded; detail is not logged")

	shortValue := []byte(`{"error":"a\u0062c"}`)
	require.True(t, json.Valid(shortValue))
	assert.Equal(t, "(no error fields in the answer)", describeUpstreamAnswer(shortValue, "abc"),
		"a short secret in any spelling leaves the field out")
}

func TestTheTokenRequestRedactsTheFormEncodedSecret(t *testing.T) {
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_client","error_description":"bad body ` + string(body) + `"}`))
	}))
	defer echo.Close()
	b := NewBase("plain", KeyCreationRegister, Config{TokenEndpoint: echo.URL}, Anonymous(echo.Client()))
	_, err := b.RequestToken(context.Background(), "client-1", "example+secret", TokenOptions{AuthMethod: "client_secret_post"})
	callErr := requireCallError(t, err)
	for _, form := range []string{"example+secret", "example%2Bsecret"} {
		assert.NotContains(t, callErr.Message, form)
		assert.NotContains(t, callErr.Detail, form)
	}
}

func TestASecretMadeOfDigitsIsRedactedToo(t *testing.T) {
	const secret = "12345678"
	assert.NotContains(t, upstreamMessage([]byte(`{"error_description":"12345678"}`), secret), secret, "an extracted message is redacted as text")
	assert.NotContains(t, describeUpstreamAnswer([]byte(`12345678`), secret), secret, "a bare number body")
	assert.NotContains(t, describeUpstreamAnswer([]byte(`{"code":"12345678","message":"x 12345678"}`), secret), secret)
	assert.Equal(t, "42", describeUpstreamAnswer([]byte(`{"code":"42"}`), secret), "other values are kept")
	assert.Equal(t, "(no error fields in the answer)", describeUpstreamAnswer([]byte(`{"code":"123"}`), "123"),
		"a short secret leaves the field out")
}

func TestASecretWithSurroundingSpacesIsRedactedBeforeTheMessageIsTrimmed(t *testing.T) {
	const secret = "  s3cret-value-with-spaces  "
	for _, body := range []string{
		`{"error":"invalid_client","error_description":"  s3cret-value-with-spaces  "}`,
		"  s3cret-value-with-spaces  ",
	} {
		message := upstreamMessage([]byte(body), secret)
		assert.NotContains(t, message, strings.TrimSpace(secret), body)
	}
	assert.Equal(t, "invalid_client: [REDACTED]",
		upstreamMessage([]byte(`{"error":"invalid_client","error_description":"  s3cret-value-with-spaces  "}`), secret),
		"the provider's own diagnostic is kept")
	// JSON without the members a message is read from holds nothing chosen to be shown.
	assert.Empty(t, upstreamMessage([]byte(`[{"internal":"stack trace"}]`)), "an array is not used as text")
	assert.Empty(t, upstreamMessage([]byte(`{}`)))
	assert.Empty(t, upstreamMessage([]byte("service unavailable")), "plain text is the server's own text, and is not used")
	assert.Empty(t, upstreamMessage([]byte(`{"error":"invalid_client","error_description":"abc"}`), "abc"),
		"a value holding a secret too short to redact leaves the message out")
}

func TestTheClientURLAppendsTheClientIDToThePath(t *testing.T) {
	cases := map[string]struct{ endpoint, id, want string }{
		"plain":                             {"https://id.example/register", "client", "https://id.example/register/client"},
		"a query stays the query":           {"https://id.example/register?api-version=1", "client", "https://id.example/register/client?api-version=1"},
		"a trailing slash is not kept":      {"https://id.example/register/", "client", "https://id.example/register/client"},
		"a slash stays in one segment":      {"https://id.example/register", "a/b", "https://id.example/register/a%2Fb"},
		"dots are not cleaned away":         {"https://id.example/register", "..", "https://id.example/register/.."},
		"an escaped slash at the end stays": {"https://id.example/dcr%2F", "client", "https://id.example/dcr%2F/client"},
		"an escaped path keeps its escapes": {
			"https://id.example/t/a%2Fb/register", "c d", "https://id.example/t/a%2Fb/register/c%20d",
		},
	}
	for name, tc := range cases {
		b := &Base{Config: Config{RegistrationEndpoint: tc.endpoint}}
		assert.Equal(t, tc.want, b.ClientURL(tc.id), name)
	}
}

func TestTheClientAllowsPrivateAddressesAndHTTPSeparately(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer srv.Close()
	get := func(c *http.Client) error {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, nil)
		require.NoError(t, err)
		res, err := c.Do(req)
		if err == nil {
			_ = res.Body.Close()
		}
		return err
	}
	// srv is plain http on loopback.
	assert.NoError(t, get(NewClient(true, true)), "both allowed")
	assert.ErrorIs(t, get(NewClient(true, false)), errNotHTTPS, "a private address over http still needs http allowed")
	assert.ErrorIs(t, get(NewClient(false, true)), utils.ErrInvalidURL, "http allowed does not open a loopback address")
	assert.ErrorIs(t, get(NewClient(false, false)), utils.ErrInvalidURL)
}
