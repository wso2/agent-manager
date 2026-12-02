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

// Package portalclient calls an API portal's REST API, as Platform API does:
// a listing is addressed by its handle, and every call carries the portal's
// shared key.
package portalclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
)

// restBase is where the portal mounts its REST API, below the portal root.
const restBase = "/api-portal/api/v0.9"

// errorBodyMaxBytes bounds how much of an error response is read: the portal
// answers errors with a small JSON envelope.
const errorBodyMaxBytes = 8 << 10

// maxAttempts bounds how often an idempotent call is tried when the portal
// cannot be reached or answers 5xx. Creates are tried once.
const maxAttempts = 3

// ListingKind is how the portal lists one kind of artifact.
type ListingKind struct {
	// Kind is the metadata envelope's kind.
	Kind string
	// Type is the spec's type keyword.
	Type string
	// Collection is the REST collection the listings live under.
	Collection string
}

// MCPServer is the listing kind of an MCP proxy. The portal keeps MCP servers
// in a collection of their own and refuses them on /apis.
var MCPServer = ListingKind{Kind: "MCP", Type: "MCP", Collection: "mcp-servers"}

// Target is a portal and the credential to call it with: its shared key in
// the Authorization header.
type Target struct {
	// BaseURL is the portal root, https, without /api-portal.
	BaseURL string
	// Authorization is the full Authorization header value.
	Authorization string
}

// Failure says why a call to the portal failed.
type Failure string

const (
	// FailureUnreachable: no answer: DNS, connection or timeout.
	FailureUnreachable Failure = "unreachable"
	// FailureTLS: the portal's certificate was not trusted or not valid for its host.
	FailureTLS Failure = "tls"
	// FailureUnauthorized: the portal refused the shared key.
	FailureUnauthorized Failure = "unauthorized"
	// FailureRejected: the portal refused the request itself (a 4xx other than 401/403).
	FailureRejected Failure = "rejected"
	// FailureUnexpectedStatus: the portal answered with a status not expected for the call.
	FailureUnexpectedStatus Failure = "unexpected_status"
)

// ErrRejected and ErrUnavailable classify a failed call: the portal refused the
// request itself, or it could not be reached or refused the credential.
var (
	ErrRejected    = errors.New("the API portal refused the request")
	ErrUnavailable = errors.New("the API portal is unavailable")
)

// Error is a failed call to a portal. It wraps ErrRejected for a rejection and
// ErrUnavailable otherwise.
type Error struct {
	Failure Failure
	// StatusCode is the portal's HTTP status, when it answered.
	StatusCode int
	// Code is the portal's machine-readable error code, when it sent one.
	Code string
	err  error
}

func (e *Error) Error() string {
	switch {
	case e.StatusCode != 0 && e.Code != "":
		return fmt.Sprintf("API portal call failed (%s, status %d, %s)", e.Failure, e.StatusCode, e.Code)
	case e.StatusCode != 0:
		return fmt.Sprintf("API portal call failed (%s, status %d)", e.Failure, e.StatusCode)
	case e.err != nil:
		return fmt.Sprintf("API portal call failed (%s): %v", e.Failure, e.err)
	default:
		return fmt.Sprintf("API portal call failed (%s)", e.Failure)
	}
}

func (e *Error) Unwrap() []error {
	sentinel := ErrUnavailable
	if e.Failure == FailureRejected {
		sentinel = ErrRejected
	}
	if e.err != nil {
		return []error{sentinel, e.err}
	}
	return []error{sentinel}
}

// Client calls API portals.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg aihub -out ../portal_client_mock_test.go . Client:PortalClientMock
type Client interface {
	// Exists reports whether the portal has a listing of kind with handle.
	Exists(ctx context.Context, t Target, kind ListingKind, handle string) (bool, error)
}

// Config configures the client.
type Config struct {
	// CACertPath is a PEM bundle trusted besides the system roots.
	CACertPath string
	// AllowPrivateAddresses lets portals resolve to non-public addresses.
	AllowPrivateAddresses bool
	// Timeout bounds each request.
	Timeout time.Duration
}

type client struct {
	http    *http.Client
	backoff time.Duration
}

// New builds a Client. Requests go out over https only and never follow
// redirects, so the shared key is only ever sent to the registered portal.
// Unless private addresses are allowed, every connection is pinned to a
// public address checked at dial time.
func New(cfg Config) (Client, error) {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.CACertPath != "" {
		pem, err := os.ReadFile(cfg.CACertPath)
		if err != nil {
			return nil, fmt.Errorf("failed to read the API portal CA bundle: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("the API portal CA bundle holds no PEM certificate")
		}
		tlsConfig.RootCAs = pool
	}
	var httpClient *http.Client
	if cfg.AllowPrivateAddresses {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = nil
		httpClient = &http.Client{Timeout: cfg.Timeout, Transport: transport}
	} else {
		httpClient = ssrf.NewClient(cfg.Timeout)
	}
	transport, ok := httpClient.Transport.(*http.Transport)
	if !ok {
		return nil, errors.New("unexpected HTTP transport for the API portal client")
	}
	transport.TLSClientConfig = tlsConfig
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client{http: httpClient, backoff: 500 * time.Millisecond}, nil
}

func collectionURL(t Target, kind ListingKind) string {
	return strings.TrimRight(t.BaseURL, "/") + restBase + "/" + kind.Collection
}

func listingURL(t Target, kind ListingKind, handle string) string {
	return collectionURL(t, kind) + "/" + url.PathEscape(handle)
}

func (c *client) Exists(ctx context.Context, t Target, kind ListingKind, handle string) (bool, error) {
	resp, err := c.do(ctx, t, http.MethodGet, listingURL(t, kind, handle), nil, "", true)
	if err != nil {
		return false, err
	}
	defer drain(resp)
	switch resp.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	default:
		return false, statusError(resp)
	}
}

// do sends a request, retrying idempotent ones on a network error or a 5xx.
// body is replayable, so a retry resends it whole.
func (c *client) do(
	ctx context.Context, t Target, method, target string, body []byte, contentType string, retry bool,
) (*http.Response, error) {
	parsed, err := url.Parse(target)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return nil, &Error{Failure: FailureUnreachable, err: errors.New("the portal URL must be an absolute https URL")}
	}
	attempts := 1
	if retry {
		attempts = maxAttempts
	}
	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		if attempt > 1 {
			select {
			case <-ctx.Done():
				return nil, &Error{Failure: FailureUnreachable, err: ctx.Err()}
			case <-time.After(c.backoff * time.Duration(attempt-1)):
			}
		}
		var reader io.Reader
		if body != nil {
			reader = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, target, reader)
		if err != nil {
			return nil, fmt.Errorf("failed to build API portal request: %w", err)
		}
		if t.Authorization != "" {
			req.Header.Set("Authorization", t.Authorization)
		}
		req.Header.Set("Accept", "application/json")
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = transportError(err)
			if isTLSFailure(err) || errors.Is(err, ssrf.ErrInvalidURL) || ctx.Err() != nil {
				return nil, lastErr
			}
			continue
		}
		if resp.StatusCode >= 500 && attempt < attempts {
			drain(resp)
			lastErr = &Error{Failure: FailureUnexpectedStatus, StatusCode: resp.StatusCode}
			continue
		}
		return resp, nil
	}
	return nil, lastErr
}

// drain reads what is left of a bounded part of the body and closes it, so the
// connection can be reused without reading an unbounded body.
func drain(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, errorBodyMaxBytes))
	_ = resp.Body.Close()
}

// statusError classifies a response that is not a success for its call.
func statusError(resp *http.Response) error {
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return &Error{Failure: FailureUnauthorized, StatusCode: resp.StatusCode}
	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		return &Error{Failure: FailureRejected, StatusCode: resp.StatusCode, Code: errorCode(resp)}
	default:
		return &Error{Failure: FailureUnexpectedStatus, StatusCode: resp.StatusCode}
	}
}

// errorCode reads the portal's machine-readable error code. Its free text is
// never read: it is not meant for callers of this service.
func errorCode(resp *http.Response) string {
	var envelope struct {
		Message string `json:"message"`
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, errorBodyMaxBytes))
	if err != nil || json.Unmarshal(raw, &envelope) != nil {
		return ""
	}
	code := strings.TrimSpace(envelope.Message)
	// Only a code-shaped value is kept (ERR_SUB_EXIST and the like).
	for _, r := range code {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' {
			return ""
		}
	}
	if len(code) > 64 {
		return ""
	}
	return code
}

func transportError(err error) error {
	if isTLSFailure(err) {
		return &Error{Failure: FailureTLS, err: err}
	}
	return &Error{Failure: FailureUnreachable, err: err}
}

func isTLSFailure(err error) bool {
	var unknownAuthority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	var verification *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	var alert tls.AlertError
	return errors.As(err, &unknownAuthority) || errors.As(err, &hostname) || errors.As(err, &invalid) ||
		errors.As(err, &verification) || errors.As(err, &record) || errors.As(err, &alert)
}
