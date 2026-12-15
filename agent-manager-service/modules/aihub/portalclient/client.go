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

// Package portalclient pushes listings to an API portal's REST API, the same
// calls Platform API makes: a listing is addressed by its handle, created with
// POST, updated with PUT and removed with DELETE, and every call carries the
// portal's shared key.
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
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
)

// restBase is where the portal mounts its REST API, below the portal root.
const restBase = "/api-portal/api/v0.9"

// errorBodyMaxBytes bounds how much of an error response is read: the portal
// answers errors with a small JSON envelope.
const errorBodyMaxBytes = 8 << 10

// maxAttempts bounds how often an idempotent call is tried when the portal
// cannot be reached or answers 5xx, as Platform API does. Creates are tried once.
const maxAttempts = 2

// checkDeadline bounds a connection check with all its attempts, below the API
// server's default write timeout (90s).
const checkDeadline = 60 * time.Second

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

// Listing is what is pushed to the portal for one artifact.
type Listing struct {
	Handle      string
	DisplayName string
	Version     string
	Description string
	// Status is PUBLISHED or DEPRECATED; empty means PUBLISHED.
	Status string
	// AgentVisibility is VISIBLE or HIDDEN; empty means VISIBLE.
	AgentVisibility string
	Tags            []string
	// Labels are the portal views that show the listing; none means the
	// portal's default view.
	Labels []string
	Owners Owners
	// ProductionURL and SandboxURL are the URLs the listing shows; the sandbox
	// one may be empty.
	ProductionURL string
	SandboxURL    string
	// Definition is the listing's definition document, JSON. Nil sends none,
	// and the portal keeps the one it has.
	Definition []byte
	// SubscriptionPlans are the handles of the plans the listing offers; the
	// portal must have each (SyncPlans first). None offers none.
	SubscriptionPlans []string
}

// Owners are the contacts the portal shows with a listing.
type Owners struct {
	BusinessOwner       string
	BusinessOwnerEmail  string
	TechnicalOwner      string
	TechnicalOwnerEmail string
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
	// Serves reports whether the portal serves the kind's collection at all: a portal that has the
	// kind switched off (agents, by default) answers 404 to every route of it, so a 404 on one
	// listing alone can't tell "gone" from "off".
	Serves(ctx context.Context, t Target, kind ListingKind) (bool, error)
	// Create adds a listing; Update replaces the listing with the same handle.
	Create(ctx context.Context, t Target, kind ListingKind, l Listing) error
	Update(ctx context.Context, t Target, kind ListingKind, l Listing) error
	// Delete removes a listing; a listing that is already gone is not an error.
	Delete(ctx context.Context, t Target, kind ListingKind, handle string) error
	// PutContent replaces a listing's content (thumbnail, landing page) with
	// the files of a content ZIP (see BuildContentArchive). An archive with no
	// files clears it.
	PutContent(ctx context.Context, t Target, kind ListingKind, handle string, archive []byte) error
	// CreateAgent adds an A2A agent listing (kind: Agent, with its Agent
	// Card); UpdateAgent replaces the listing with the same handle. Exists,
	// Delete and PutContent take Agent as the kind.
	CreateAgent(ctx context.Context, t Target, l AgentListing) error
	UpdateAgent(ctx context.Context, t Target, l AgentListing) error
	// CheckConnection asks the portal whether this control plane's key is valid there
	// (GET /control-plane/connection): nil on its 204. Either kind of key works: a
	// Portal Access Key or the portal's instance key.
	CheckConnection(ctx context.Context, t Target) error
	// FindPlans returns the portal's copies of the subscription plans with the
	// handles, by handle; a plan the portal lacks is absent.
	FindPlans(ctx context.Context, t Target, handles []string) (map[string]Plan, error)
	// CreatePlans creates free plans, all or nothing; UpdatePlans updates their
	// names and limits, all or nothing.
	CreatePlans(ctx context.Context, t Target, plans []Plan) error
	UpdatePlans(ctx context.Context, t Target, plans []Plan) error
	// DeletePlan removes a plan; one that is already gone is not an error.
	DeletePlan(ctx context.Context, t Target, handle string) error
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
	http *http.Client
	// content uploads a listing's content, which may take twice a call's time
	// (Platform API: 5s a call, 10s for content).
	content *http.Client
	backoff time.Duration
}

// New builds a Client. Requests go out over https only and never follow
// redirects, so the shared key is only ever sent to the registered portal.
// Every connection is pinned to an address checked at dial time: a public one,
// or with private addresses allowed, any but link-local (cloud metadata),
// unspecified, multicast and broadcast.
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
		transport.DialContext = newPrivateDialer(cfg.Timeout).DialContext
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
	content := *httpClient
	content.Timeout = 2 * cfg.Timeout
	return &client{http: httpClient, content: &content, backoff: time.Second}, nil
}

func (c *client) CheckConnection(ctx context.Context, t Target) error {
	// A caller waits on the check (the console runs it on every view): its attempts
	// together stay well inside the server's write timeout.
	ctx, cancel := context.WithTimeout(ctx, checkDeadline)
	defer cancel()
	resp, err := c.do(ctx, t, http.MethodGet, strings.TrimRight(t.BaseURL, "/")+restBase+"/control-plane/connection",
		nil, "", true)
	if err != nil {
		return err
	}
	defer drain(resp)
	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusNotFound:
		// No such operation here: the URL does not lead to a portal's REST API.
		return &Error{Failure: FailureUnexpectedStatus, StatusCode: resp.StatusCode}
	default:
		return statusError(resp)
	}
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

func (c *client) Serves(ctx context.Context, t Target, kind ListingKind) (bool, error) {
	resp, err := c.do(ctx, t, http.MethodGet, collectionURL(t, kind)+"?limit=1", nil, "", true)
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

func (c *client) Create(ctx context.Context, t Target, kind ListingKind, l Listing) error {
	return c.push(ctx, t, http.MethodPost, collectionURL(t, kind), kind, l, false)
}

func (c *client) Update(ctx context.Context, t Target, kind ListingKind, l Listing) error {
	return c.push(ctx, t, http.MethodPut, listingURL(t, kind, l.Handle), kind, l, true)
}

func (c *client) push(ctx context.Context, t Target, method, target string, kind ListingKind, l Listing, retry bool) error {
	body, contentType, err := buildMultipart(kind, l)
	if err != nil {
		return err
	}
	resp, err := c.do(ctx, t, method, target, body, contentType, retry)
	if err != nil {
		return err
	}
	defer drain(resp)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return statusError(resp)
}

func (c *client) Delete(ctx context.Context, t Target, kind ListingKind, handle string) error {
	resp, err := c.do(ctx, t, http.MethodDelete, listingURL(t, kind, handle), nil, "", true)
	if err != nil {
		return err
	}
	defer drain(resp)
	if resp.StatusCode == http.StatusNotFound || (resp.StatusCode >= 200 && resp.StatusCode < 300) {
		return nil
	}
	return statusError(resp)
}

func (c *client) PutContent(ctx context.Context, t Target, kind ListingKind, handle string, archive []byte) error {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("content", contentFileName)
	if err != nil {
		return fmt.Errorf("failed to build content request: %w", err)
	}
	if _, err := part.Write(archive); err != nil {
		return fmt.Errorf("failed to build content request: %w", err)
	}
	if err := mw.Close(); err != nil {
		return fmt.Errorf("failed to build content request: %w", err)
	}
	resp, err := c.send(ctx, c.content, t, http.MethodPut, listingURL(t, kind, handle)+"/assets", buf.Bytes(), mw.FormDataContentType(), true)
	if err != nil {
		return err
	}
	defer drain(resp)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return statusError(resp)
}

// do sends a request, retrying idempotent ones on a network error or a 5xx.
// body is replayable, so a retry resends it whole.
func (c *client) do(
	ctx context.Context, t Target, method, target string, body []byte, contentType string, retry bool,
) (*http.Response, error) {
	return c.send(ctx, c.http, t, method, target, body, contentType, retry)
}

func (c *client) send(
	ctx context.Context, hc *http.Client, t Target, method, target string, body []byte, contentType string, retry bool,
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
		resp, err := hc.Do(req)
		if err != nil {
			lastErr = transportError(err)
			// A refused address or a TLS failure fails the same way on a retry.
			if isTLSFailure(err) || errors.Is(err, ssrf.ErrInvalidURL) || errors.Is(err, ErrAddressRefused) ||
				ctx.Err() != nil {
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

// metadataEnvelope is the "metadata" part of a push, YAML, in the shape
// Platform API sends. The portal ignores apiVersion and kind.
type metadataEnvelope struct {
	APIVersion string       `yaml:"apiVersion"`
	Kind       string       `yaml:"kind"`
	Metadata   metadataName `yaml:"metadata"`
	Spec       metadataSpec `yaml:"spec"`
}

type metadataName struct {
	Name string `yaml:"name"`
}

type metadataSpec struct {
	Type            string   `yaml:"type"`
	DisplayName     string   `yaml:"displayName"`
	Version         string   `yaml:"version"`
	Description     string   `yaml:"description,omitempty"`
	Status          string   `yaml:"status"`
	AgentVisibility string   `yaml:"agentVisibility"`
	Tags            []string `yaml:"tags"`
	// omitempty: the portal puts a listing in its default view only when the
	// key is absent; an empty list would leave it in no view.
	Labels              []string             `yaml:"labels,omitempty"`
	ReferenceID         string               `yaml:"referenceId"`
	Endpoints           metadataEndpoints    `yaml:"endpoints"`
	BusinessInformation metadataBusinessInfo `yaml:"businessInformation"`
	// SubscriptionPlans is a plain list of plan handles, as Platform API sends it.
	SubscriptionPlans []string `yaml:"subscriptionPlans"`
}

// metadataEndpoints sends both keys: the portal requires the object.
type metadataEndpoints struct {
	ProductionURL string `yaml:"productionUrl"`
	SandboxURL    string `yaml:"sandboxUrl"`
}

type metadataBusinessInfo struct {
	BusinessOwner       string `yaml:"businessOwner,omitempty"`
	BusinessOwnerEmail  string `yaml:"businessOwnerEmail,omitempty"`
	TechnicalOwner      string `yaml:"technicalOwner,omitempty"`
	TechnicalOwnerEmail string `yaml:"technicalOwnerEmail,omitempty"`
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

func buildMultipart(kind ListingKind, l Listing) ([]byte, string, error) {
	envelope := metadataEnvelope{
		APIVersion: "api-portal.api-platform.wso2.com/v1",
		Kind:       kind.Kind,
		Metadata:   metadataName{Name: l.Handle},
		Spec: metadataSpec{
			Type:            kind.Type,
			DisplayName:     l.DisplayName,
			Version:         l.Version,
			Description:     l.Description,
			Status:          orDefault(l.Status, "PUBLISHED"),
			AgentVisibility: orDefault(l.AgentVisibility, "VISIBLE"),
			Tags:            nonNil(l.Tags),
			Labels:          l.Labels,
			ReferenceID:     l.Handle,
			Endpoints:       metadataEndpoints{ProductionURL: l.ProductionURL, SandboxURL: l.SandboxURL},
			BusinessInformation: metadataBusinessInfo{
				BusinessOwner:       l.Owners.BusinessOwner,
				BusinessOwnerEmail:  l.Owners.BusinessOwnerEmail,
				TechnicalOwner:      l.Owners.TechnicalOwner,
				TechnicalOwnerEmail: l.Owners.TechnicalOwnerEmail,
			},
			SubscriptionPlans: nonNil(l.SubscriptionPlans),
		},
	}
	metadata, err := yaml.Marshal(envelope)
	if err != nil {
		return nil, "", fmt.Errorf("failed to encode listing metadata: %w", err)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("metadata", "metadata.yaml")
	if err != nil {
		return nil, "", fmt.Errorf("failed to build listing request: %w", err)
	}
	if _, err := part.Write(metadata); err != nil {
		return nil, "", fmt.Errorf("failed to build listing request: %w", err)
	}
	if l.Definition != nil {
		part, err := mw.CreateFormFile("definition", "definition.json")
		if err != nil {
			return nil, "", fmt.Errorf("failed to build listing request: %w", err)
		}
		if _, err := part.Write(l.Definition); err != nil {
			return nil, "", fmt.Errorf("failed to build listing request: %w", err)
		}
	}
	if err := mw.Close(); err != nil {
		return nil, "", fmt.Errorf("failed to build listing request: %w", err)
	}
	return buf.Bytes(), mw.FormDataContentType(), nil
}
