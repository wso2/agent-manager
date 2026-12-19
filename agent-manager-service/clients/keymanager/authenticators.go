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
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/wso2/agent-manager/agent-manager-service/utils"
	"github.com/wso2/agent-manager/agent-manager-service/utils/ssrf"
)

const (
	requestTimeout   = 10 * time.Second
	maxResponseBytes = 1 << 20
)

// How the platform authenticates itself TO a key manager when it registers clients there: the
// platform acting as a privileged provisioning client, distinct from any end user, since
// registering an OAuth application over DCR needs the key manager's own admin or system credential.
// One mechanism, one Requester.
//
// No credential is ever logged, here or by callers: a client secret, password or minted access
// token in a log line becomes an attack surface the moment log storage is read.

// The provisioning authentication methods.
const (
	AuthClientCredentials = "client_credentials"
	AuthBasic             = "basic"
	AuthAPIKey            = "api_key"
)

// Response is a key manager's answer, read in full.
type Response struct {
	Status int
	Body   []byte
	// Credentials are the credential values the requester attached to the request: what to redact
	// should the key manager echo one back in its answer.
	Credentials []string
}

// Requester sends one request to a key manager. It adds the platform's provisioning credential
// unless anonymous is set or the request already carries its own credential.
//
// A caller-supplied Authorization header is never overwritten: RFC 7592 authenticates read, update
// and delete of one registered client with the registration access token issued for it, not with
// the platform's credential, so a driver sets that header and the requester steps aside (and does
// not even mint a provisioning token). anonymous covers the case a header cannot: a token request
// using client_secret_post carries the developer's credential in the body and sets no header at all.
// Only the credential is withheld.
type Requester func(req *http.Request, anonymous bool) (*Response, error)

// AuthConfig is the platform's provisioning credential for one key manager.
//
//	client_credentials  ClientID, ClientSecret, optional Scopes and Resource (RFC 8707)
//	basic               Username, Password
//	api_key             APIKey, optional HeaderName (Authorization when empty) and Scheme
type AuthConfig struct {
	Method       string
	ClientID     string
	ClientSecret string
	Scopes       []string
	Resource     string
	Username     string
	Password     string
	HeaderName   string
	Scheme       string
	APIKey       string
}

// NewRequester builds the requester for a provisioning credential, sending through client
// (ssrf.NewClient when nil). tokenEndpoint is where client_credentials
// obtains its token, normally the key manager's own token endpoint.
//
// Build one per key manager and keep it: client_credentials caches its token on the requester, and
// rebuilding per call would mean a token request per DCR call.
func NewRequester(auth AuthConfig, tokenEndpoint string, client *http.Client) (Requester, error) {
	client = withoutRedirects(client)
	switch auth.Method {
	case AuthClientCredentials:
		if auth.ClientID == "" || auth.ClientSecret == "" {
			return nil, fmt.Errorf("auth method %q requires a client id and a client secret", auth.Method)
		}
		c := &clientCredentials{
			client: client, tokenEndpoint: tokenEndpoint, clientID: auth.ClientID,
			clientSecret: auth.ClientSecret, scopes: auth.Scopes, resource: auth.Resource,
		}
		return c.request, nil
	case AuthBasic:
		if auth.Username == "" || auth.Password == "" {
			return nil, fmt.Errorf("auth method %q requires a username and a password", auth.Method)
		}
		return basicAuth(client, auth.Username, auth.Password), nil
	case AuthAPIKey:
		return apiKey(client, auth.HeaderName, auth.Scheme, auth.APIKey)
	default:
		return nil, fmt.Errorf("unknown auth method %q (expected one of: %s, %s, %s)",
			auth.Method, AuthClientCredentials, AuthBasic, AuthAPIKey)
	}
}

// Anonymous is the requester for a key manager the platform holds no credential for, such as a
// provision-type one: the only call it makes is the token request, which carries the developer's
// own credential.
func Anonymous(client *http.Client) Requester {
	client = withoutRedirects(client)
	return func(req *http.Request, _ bool) (*Response, error) {
		return send(client, req)
	}
}

// withoutRedirects is client (ssrf.NewClient when nil) answering a redirect as it is rather than
// following it. A key manager has no reason to redirect a DCR or token call, and following one would
// replay the credential in the request, a developer's client secret included, to wherever it points.
//
// nil is the production client, and it sends only https: an endpoint stored while http endpoints
// were allowed, or a client URL the key manager returned, must not carry a credential in the clear.
func withoutRedirects(client *http.Client) *http.Client {
	if client == nil {
		client = NewClient(false, false)
	}
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &c
}

// NewClient is the client the platform calls identity servers with. Unless allowPrivate is set it
// reaches only public addresses (utils/ssrf), and unless allowHTTP is set it sends only https, so a
// stored endpoint or a client URL the identity server returned cannot carry a credential in the clear.
func NewClient(allowPrivate, allowHTTP bool) *http.Client {
	client := &http.Client{Timeout: requestTimeout, Transport: http.DefaultTransport}
	if !allowPrivate {
		client = ssrf.NewClient(requestTimeout)
	}
	if !allowHTTP {
		next := client.Transport
		if next == nil {
			next = http.DefaultTransport
		}
		client.Transport = httpsOnly{next: next}
	}
	return client
}

// errNotHTTPS is a request the production client refuses to send because it is not https.
var errNotHTTPS = fmt.Errorf("%w: the key manager must be reached over https", utils.ErrInvalidURL)

// httpsOnly refuses any request that is not https before it is sent.
type httpsOnly struct{ next http.RoundTripper }

func (t httpsOnly) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" {
		return nil, errNotHTTPS
	}
	return t.next.RoundTrip(req)
}

// send sends one request through client, bounding its time and the size of the answer it reads.
// Any status is an answer: a key manager's 4xx is meaningful (invalid_redirect_uri and friends), not
// a transport failure, and the caller inspects it.
func send(client *http.Client, req *http.Request) (*Response, error) {
	ctx, cancel := context.WithTimeout(req.Context(), requestTimeout)
	defer cancel()
	res, err := client.Do(req.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		return nil, &unreadBody{status: res.StatusCode, err: err}
	}
	if len(body) > maxResponseBytes {
		// The server answered, so this is not a connectivity problem.
		return nil, &CallError{
			Reason: ReasonUpstreamError, UpstreamStatus: res.StatusCode, Message: "The key manager's response was too large to read.",
			Detail: fmt.Sprintf("%s %s: response body exceeds %d bytes", req.Method, logURL(req.URL.String()), maxResponseBytes),
		}
	}
	return &Response{Status: res.StatusCode, Body: body}, nil
}

// unreadBody is a response whose body could not be read: the error is the read's, and the status
// line, which did arrive, is kept for callers that act on it.
type unreadBody struct {
	status int
	err    error
}

func (e *unreadBody) Error() string { return e.err.Error() }
func (e *unreadBody) Unwrap() error { return e.err }

// unauthorized reports whether the server answered 401, whether or not its body could be read.
func unauthorized(res *Response, err error) bool {
	if res != nil && res.Status == http.StatusUnauthorized {
		return true
	}
	var unread *unreadBody
	var callErr *CallError
	return (errors.As(err, &unread) && unread.status == http.StatusUnauthorized) ||
		(errors.As(err, &callErr) && callErr.UpstreamStatus == http.StatusUnauthorized)
}

// sendWith is send for a request carrying the given credential values, which the answer lists so they
// can be redacted from it.
func sendWith(client *http.Client, req *http.Request, credentials ...string) (*Response, error) {
	res, err := send(client, req)
	if res != nil {
		res.Credentials = credentials
	}
	return res, err
}

// hasHeader reports whether h holds name, matched case-insensitively whatever spelling the caller
// used: header names are case-insensitive on the wire, and a case-sensitive check would attach a
// second, conflicting credential.
func hasHeader(h http.Header, name string) bool {
	for key := range h {
		if strings.EqualFold(key, name) {
			return true
		}
	}
	return false
}

// carriesOwnCredential reports whether a request must not be given the platform's credential.
func carriesOwnCredential(req *http.Request, anonymous bool) bool {
	return anonymous || hasHeader(req.Header, "Authorization")
}

// basicAuth is HTTP Basic (RFC 7617) against the key manager's registration endpoint.
func basicAuth(client *http.Client, username, password string) Requester {
	return func(req *http.Request, anonymous bool) (*Response, error) {
		if carriesOwnCredential(req, anonymous) {
			return send(client, req)
		}
		req.SetBasicAuth(username, password)
		return sendWith(client, req, password, strings.TrimPrefix(req.Header.Get("Authorization"), "Basic "))
	}
}

// httpTokenPattern is an RFC 9110 token, the shape of a header name.
var httpTokenPattern = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")

// reservedHeaders do not carry a credential: they decide where a request goes and how its body is
// framed. Letting a configured value set Host would let a key manager be reached at one address
// while presenting as another, which is precisely what the SSRF checks exist to prevent.
var reservedHeaders = []string{"host", "content-length", "transfer-encoding", "connection"}

// requestHeaders are set on every registration request before it is sent, so a key in one of them
// would be found already present and never sent.
var requestHeaders = []string{"accept", "content-type"}

// ValidateAPIKeyHeader checks that a header can carry an API key: a single HTTP token that is not
// one of the headers that route or frame a request. An empty name is accepted: it means the
// default, Authorization. The error is safe to show to an API caller.
func ValidateAPIKeyHeader(name string) error {
	if name == "" {
		return nil
	}
	if !httpTokenPattern.MatchString(name) {
		return errors.New(`header name must be a single HTTP header name, such as "Authorization" or "X-API-Key"`)
	}
	if slices.Contains(reservedHeaders, strings.ToLower(name)) {
		return fmt.Errorf("header name cannot be %q: that header controls how the request is routed, not who is making it", name)
	}
	if slices.Contains(requestHeaders, strings.ToLower(name)) {
		return fmt.Errorf("header name cannot be %q: the platform sets that header on its registration requests", name)
	}
	return nil
}

// ValidateAPIKeyScheme checks the scheme written before an API key, such as "Bearer": empty, or one
// HTTP token, so it cannot change the header it is written into.
func ValidateAPIKeyScheme(scheme string) error {
	if scheme == "" || httpTokenPattern.MatchString(scheme) {
		return nil
	}
	return errors.New(`scheme must be a single word, such as "Bearer"`)
}

// APIKeyHeaderValue is the header value an API key is sent in, "<scheme> <key>" or the bare key,
// checked as a whole: a value Go would refuse to send fails here, when it is saved, rather than on
// every provisioning request.
func APIKeyHeaderValue(scheme, key string) (string, error) {
	if err := ValidateAPIKeyScheme(scheme); err != nil {
		return "", err
	}
	if key == "" {
		return "", errors.New("the API key is required")
	}
	value := key
	if scheme != "" {
		value = scheme + " " + key
	}
	// RFC 9110 §5.5: a field value holds no control character other than a horizontal tab.
	if strings.IndexFunc(value, func(r rune) bool { return (r < 0x20 && r != '\t') || r == 0x7f }) >= 0 {
		return "", errors.New("the API key cannot contain a line break or another control character")
	}
	return value, nil
}

// apiKey sends a fixed key in a named header: "Authorization: <scheme> <key>", or a bare
// "X-API-Key: <key>". Nothing is minted, cached or refreshed, because the credential is the header;
// that also makes it the one credential that never expires on its own.
//
// The scheme is kept apart from the key so the stored credential stays the secret alone, and a key
// can be rotated without retyping the scheme. A header of the same name the caller set wins
// (matched case-insensitively, so an RFC 7592 registration access token replaces a key configured in
// Authorization); a genuinely different header, X-API-Key alongside Authorization, is left alone.
func apiKey(client *http.Client, headerName, scheme, key string) (Requester, error) {
	if headerName == "" {
		headerName = "Authorization"
	}
	if err := ValidateAPIKeyHeader(headerName); err != nil {
		return nil, err
	}
	value, err := APIKeyHeaderValue(strings.TrimSpace(scheme), key)
	if err != nil {
		return nil, err
	}
	return func(req *http.Request, anonymous bool) (*Response, error) {
		if anonymous || hasHeader(req.Header, headerName) {
			return send(client, req)
		}
		req.Header.Set(headerName, value)
		return sendWith(client, req, key)
	}, nil
}

// clientCredentials obtains an access token at the key manager's token endpoint with the
// client_credentials grant, presenting its own credential with client_secret_basic, and caches the
// token until shortly before it expires. One client serves both the token fetch and the DCR calls,
// so keep-alive and the SSRF checks are shared.
type clientCredentials struct {
	client        *http.Client
	tokenEndpoint string
	clientID      string
	clientSecret  string
	scopes        []string
	resource      string

	// fetches makes concurrent misses share one token request rather than stampeding the key
	// manager; mu guards only the cached token, never a request.
	fetches singleflight.Group
	mu      sync.Mutex
	token   string
	expiry  time.Time
}

func (c *clientCredentials) request(req *http.Request, anonymous bool) (*Response, error) {
	if carriesOwnCredential(req, anonymous) {
		// No provisioning token is minted either: there is nothing here for it to authenticate.
		return send(c.client, req)
	}
	token, err := c.accessToken(req.Context())
	if err != nil {
		var callErr *CallError
		if errors.As(err, &callErr) {
			fetchErr := *callErr
			fetchErr.CredentialFetch = true
			return nil, &fetchErr
		}
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := sendWith(c.client, req, token)
	// A token the key manager has revoked is not used again: the next call fetches another. The
	// request itself is not replayed, since it may have been a write.
	if unauthorized(res, err) {
		c.forget(token)
	}
	return res, err
}

// forget drops the cached token if it is still token, so a newer one another call fetched stays.
func (c *clientCredentials) forget(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token == token {
		c.token, c.expiry = "", time.Time{}
	}
}

// joinedFetch, set only by tests, is called once a caller that missed the cache has joined the token
// fetch in flight, or started it.
var joinedFetch func()

// accessToken returns the cached token, or fetches one. Concurrent misses share a single fetch, which
// runs on its own bounded context: the caller that happened to start it may give up, and the others
// still want the token. Each caller waits only as long as its own context allows.
func (c *clientCredentials) accessToken(ctx context.Context) (string, error) {
	if token, ok := c.cached(); ok {
		return token, nil
	}
	fetch := c.fetches.DoChan("token", func() (any, error) { return c.sharedFetch(ctx) })
	if joinedFetch != nil {
		joinedFetch()
	}
	select {
	case <-ctx.Done():
		return "", unreachable("token endpoint "+logURL(c.tokenEndpoint), ctx.Err())
	case result := <-fetch:
		if result.Err != nil {
			return "", result.Err
		}
		return result.Val.(string), nil //nolint:forcetypeassert // sharedFetch returns only strings
	}
}

// sharedFetch is the fetch concurrent misses share. The cache is checked again first: a fetch that
// ended after the caller found it empty has cached a token since.
func (c *clientCredentials) sharedFetch(ctx context.Context) (string, error) {
	if token, ok := c.cached(); ok {
		return token, nil
	}
	shared, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
	defer cancel()
	return c.fetchToken(shared)
}

// cached is the cached token, while it is still valid.
func (c *clientCredentials) cached() (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.token, c.token != "" && time.Now().Before(c.expiry)
}

// fetchToken requests a provisioning token with the client_credentials grant and caches it until
// shortly before it expires. A token whose lifetime the response does not state is used for this
// call only: a guessed lifetime could outlast the server's default and keep sending an expired token.
func (c *clientCredentials) fetchToken(ctx context.Context) (string, error) {
	form := url.Values{"grant_type": {"client_credentials"}}
	if len(c.scopes) > 0 {
		form.Set("scope", strings.Join(c.scopes, " "))
	}
	// RFC 8707 resource indicator: some key managers issue no token their registration endpoint
	// accepts without it.
	if c.resource != "" {
		form.Set("resource", c.resource)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", unreachable("token endpoint "+logURL(c.tokenEndpoint), err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	setClientBasicAuth(req, c.clientID, c.clientSecret)

	sent := time.Now()
	res, err := send(c.client, req)
	if err != nil {
		// Transport-level: the token endpoint itself is unreachable.
		return "", unreachable("token endpoint "+logURL(c.tokenEndpoint), err)
	}
	if res.Status != http.StatusOK {
		// Classified rather than returned as a bare error: a driver reports any unclassified failure
		// from a requester as unreachable, which would send whoever reads the log looking for a
		// connectivity problem. The key manager's own error fields are logged (allowlisted, with the
		// client secret redacted if it was echoed back): they are where the cause is. "invalid_target / no resource
		// parameter supplied" points at the RFC 8707 resource, "invalid_scope" at the scopes,
		// "invalid_client" at the credential: three different fixes a status alone cannot tell apart.
		reason := ReasonUpstreamError
		if res.Status == http.StatusBadRequest || res.Status == http.StatusUnauthorized || res.Status == http.StatusForbidden {
			reason = ReasonProvisioningCredentialRejected
		}
		sent := sentSecretForms(c.clientID, c.clientSecret)
		return "", &CallError{Reason: reason, UpstreamStatus: res.Status, Message: upstreamMessage(res.Body, sent...), Detail: fmt.Sprintf(
			"token endpoint %s returned HTTP %d for client_id %q: %s", logURL(c.tokenEndpoint), res.Status, c.clientID,
			describeUpstreamAnswer(res.Body, sent...),
		)}
	}
	data := decodeObject(res.Body)
	token := stringOf(data["access_token"])
	if token == "" {
		return "", &CallError{Reason: ReasonUpstreamError, UpstreamStatus: res.Status, Message: noAccessTokenMessage, Detail: fmt.Sprintf(
			"token endpoint %s returned HTTP 200 with no access_token: %s", logURL(c.tokenEndpoint),
			describeMembers(res.Body, sentSecretForms(c.clientID, c.clientSecret)...),
		)}
	}
	ttl := positiveSeconds(data["expires_in"])
	if ttl == 0 {
		return token, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.token = token
	// Counted from when the request was sent, since the lifetime started no later than that, and
	// refreshed 30 seconds early, so a call in flight cannot be the one that finds the token just
	// expired.
	c.expiry = sent.Add(time.Duration(max(ttl-30, 1)) * time.Second)
	return token, nil
}

// setClientBasicAuth sends an OAuth client's credentials with client_secret_basic. RFC 6749 §2.3.1
// form-encodes each part before the Basic encoding, so a client id with a colon in it is not read as
// the separator; golang.org/x/oauth2 does the same.
func setClientBasicAuth(req *http.Request, clientID, clientSecret string) {
	req.Header.Set("Authorization", "Basic "+clientBasicCredential(clientID, clientSecret))
}

// sentSecretForms are the forms a client secret takes on its way to a token endpoint, any of which a
// server may echo back: as typed, form-encoded in a client_secret_post body, and inside the
// client_secret_basic header.
func sentSecretForms(clientID, clientSecret string) []string {
	return []string{clientSecret, url.QueryEscape(clientSecret), clientBasicCredential(clientID, clientSecret)}
}

// clientBasicCredential is the encoded value setClientBasicAuth sends, which must be redacted along
// with the secret should a server echo the header back.
func clientBasicCredential(clientID, clientSecret string) string {
	return base64.StdEncoding.EncodeToString([]byte(url.QueryEscape(clientID) + ":" + url.QueryEscape(clientSecret)))
}
