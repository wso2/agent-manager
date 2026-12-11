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

// Package keymanager holds the key manager drivers: one per identity provider type. A driver
// declares the OAuth2 application properties its provider offers and registers applications there
// over Dynamic Client Registration (RFC 7591, with RFC 7592 read, update and delete), for whichever
// grants the key chooses. Tokens are requested with the client credentials grant (RFC 6749 §4.4).
// Requests go through pkg/ssrf and never follow a redirect.
//
// `properties` throughout is the open bag from the REST API: RFC 7591 client metadata plus
// key-manager-specific keys. Those keys stay snake_case because they are RFC 7591 wire names handed
// to the key manager verbatim.
//
// A driver implements only the operations it can actually perform. Base implements none of them:
// each unimplemented method fails with an "unsupported_operation" CallError, which a REST layer
// answers as 409. Capability is therefore whatever the driver actually overrode; there is nothing to
// declare, and so nothing that can claim an operation it cannot do.
//
// The drivers live in the drivers subpackage and register themselves with Register.
package keymanager

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
)

// What creating a key here actually does, as the caller experiences it:
//
//	register  the platform creates the application and returns credentials the developer has never seen
//	provide   the application already exists; the developer supplies its client id and no secret is issued
//
// Declared rather than inferred: a UI could branch on the "provision" type, but that hardcodes one
// driver's name into every client, and a second provision-shaped driver would be misclassified.
const (
	KeyCreationRegister = "register"
	KeyCreationProvide  = "provide"
)

// The coarse, non-identifying classifications a CallError carries in Reason.
const (
	// ReasonUnsupportedOperation: the driver does not implement the operation (409).
	ReasonUnsupportedOperation = "unsupported_operation"
	// ReasonRejected: the key manager refused the request as invalid (400/422), or the request lacked
	// a property the driver needs.
	ReasonRejected = "rejected"
	// ReasonProvisioningCredentialRejected: the platform's own credential was refused (401/403), or it
	// could not obtain a provisioning token.
	ReasonProvisioningCredentialRejected = "provisioning_credential_rejected"
	// ReasonClientNotFound: the client does not exist at the key manager.
	ReasonClientNotFound = "client_not_found"
	// ReasonClientUnconfirmed: the key manager refused a call on one client, and whether the client
	// still exists could not be confirmed: its answer may come before it authenticates the request, or
	// the server may not manage clients after registering them (409).
	ReasonClientUnconfirmed = "client_unconfirmed"
	// ReasonConflict: the key manager answered 409.
	ReasonConflict = "conflict"
	// ReasonRateLimited: the key manager answered 429.
	ReasonRateLimited = "rate_limited"
	// ReasonUpstreamError: any other failure on the key manager's side, including a malformed answer.
	ReasonUpstreamError = "upstream_error"
	// ReasonUnreachable: transport-level failure (DNS, refused connection, TLS, a destination refused
	// by the SSRF checks, a timeout).
	ReasonUnreachable = "unreachable"
	// ReasonClientAuthMethodUnsupported: a token was requested for a client whose authentication
	// method the platform cannot present on the developer's behalf (private_key_jwt and the like).
	ReasonClientAuthMethodUnsupported = "client_auth_method_unsupported"
	// ReasonPublicClientNoCredentials: a token was requested for a public client
	// (token_endpoint_auth_method none), which has no secret and so cannot use the client credentials
	// grant.
	ReasonPublicClientNoCredentials = "public_client_no_credentials"
	// ReasonTokenRequestRejected: the token endpoint refused the developer's own credential or scope
	// (400/401) — their request, their fix.
	ReasonTokenRequestRejected = "token_request_rejected"
)

// CallError is returned when a key manager rejected or failed a call.
//
// Reason is a coarse, non-identifying classification a caller maps to a status code. The upstream
// URL, status line and response body live in Detail, which is for the internal log only: it names
// internal hosts and can echo back whatever the key manager chose to include. UpstreamStatus is 0
// when no HTTP answer was received.
//
// Message is the cause in a form fit to show the caller: the key manager's own explanation from its
// error response (its error code and description, never the whole body, with the credentials sent
// redacted), or, when no answer came, why the call could not be made. Empty when there is nothing
// to add to Reason.
type CallError struct {
	Reason         string
	Detail         string
	Message        string
	UpstreamStatus int
	// CredentialFetch is set when the failure came from obtaining the platform's provisioning token,
	// before the call itself was sent: its status is the token endpoint's, not the call's.
	CredentialFetch bool
}

func (e *CallError) Error() string { return e.Reason }

// unreachable reports a call that got no answer. Its Message is a fixed description of what went
// wrong: the transport error itself names URLs, resolved addresses and resolvers, so it goes only to
// Detail, which is logged and never returned. A failure already classified (a rejected provisioning
// credential, an oversized answer) is returned as it is rather than relabelled.
func unreachable(what string, err error) error {
	if callErr := (*CallError)(nil); errors.As(err, &callErr) {
		return err
	}
	message := "The connection to the identity provider failed."
	var (
		hostname    x509.HostnameError
		unknownCA   x509.UnknownAuthorityError
		invalidCert x509.CertificateInvalidError
		verifyErr   *tls.CertificateVerificationError
		dnsErr      *net.DNSError
	)
	switch {
	case errors.As(err, &hostname):
		message = "The identity provider's TLS certificate is not issued for its host name."
	case errors.As(err, &unknownCA):
		message = "The identity provider's TLS certificate is not signed by a trusted certificate authority."
	case errors.As(err, &invalidCert):
		message = "The identity provider's TLS certificate is not valid. It may have expired."
	case errors.As(err, &verifyErr):
		message = "The identity provider's TLS certificate could not be verified."
	case errors.As(err, &dnsErr) && dnsErr.IsNotFound:
		message = "The identity provider's host name does not resolve. Check the endpoint's address."
	case errors.Is(err, syscall.ECONNREFUSED):
		message = "The identity provider refused the connection. Check the endpoint's address and port."
	case errors.Is(err, context.DeadlineExceeded):
		message = "The identity provider did not answer in time."
	case errors.Is(err, context.Canceled):
		message = "The request was cancelled before the identity provider answered."
	case errors.Is(err, ssrf.ErrHostNotPublic), errors.Is(err, ssrf.ErrInvalidURL):
		message = "The identity provider's address is not one the platform may call. Check the endpoint is a public https URL."
	}
	return &CallError{Reason: ReasonUnreachable, Message: message, Detail: fmt.Sprintf("%s: %v", what, err)}
}

// Config is one key manager's endpoints, and the platform's own credential for it.
type Config struct {
	TokenEndpoint        string
	RegistrationEndpoint string
	// Secrets are the values of the provisioning credential the requester sends. Nothing here sends
	// them; they are redacted from whatever a key manager's error says, should it echo one back.
	Secrets []string
}

// Option is one choice of a select or multiselect property.
type Option struct {
	Value string
	Label string
}

// RequiredWhen makes a property required only when another property holds one of the given values.
// A property sets this instead of Required, so a renderer asks for it only when it is genuinely
// needed; the two are mutually exclusive.
type RequiredWhen struct {
	Property string
	AnyOf    []string
}

// The property types a driver declares.
const (
	PropertyTypeString      = "string"
	PropertyTypeStringList  = "string_list"
	PropertyTypeURI         = "uri"
	PropertyTypeNumber      = "number"
	PropertyTypeBoolean     = "boolean"
	PropertyTypeSelect      = "select"
	PropertyTypeMultiselect = "multiselect"
)

// GrantTypeClientCredentials is the grant tokens are requested with.
const GrantTypeClientCredentials = "client_credentials"

// PropertyGrantTypes is the property a key chooses its grants with; an identity provider can narrow
// its options (see NarrowGrantTypes).
const PropertyGrantTypes = "grant_types"

// Property describes one OAuth2 application property a driver offers when creating a key.
type Property struct {
	Name         string
	Label        string
	Type         string
	Description  string
	Required     bool
	Options      []Option
	RequiredWhen *RequiredWhen
	// Default is what a form starts with: a string, or a list of strings for a multiselect. Nil when
	// the key manager's own default applies.
	Default any
}

// NarrowGrantTypes limits the options of properties' grant_types to allowed, the grants an identity
// provider lets its keys use. An empty allowed list, or one that matches none of the options, leaves
// the driver's full set: an empty choice would make the identity provider unusable with no way to tell
// why. A default outside the narrowed set is dropped.
func NarrowGrantTypes(properties []Property, allowed []string) []Property {
	if len(allowed) == 0 {
		return properties
	}
	out := make([]Property, len(properties))
	copy(out, properties)
	for i, p := range out {
		if p.Name != PropertyGrantTypes {
			continue
		}
		var options []Option
		for _, o := range p.Options {
			if slices.Contains(allowed, o.Value) {
				options = append(options, o)
			}
		}
		if len(options) == 0 {
			continue
		}
		p.Options = options
		if defaults, ok := p.Default.([]string); ok {
			var kept []string
			for _, d := range defaults {
				if slices.Contains(allowed, d) {
					kept = append(kept, d)
				}
			}
			p.Default = nil
			if len(kept) > 0 {
				p.Default = kept
			}
		}
		out[i] = p
	}
	return out
}

// Registration holds the RFC 7592 credentials for later reads, updates and deletes of one client:
// the client configuration endpoint and the registration access token that authenticates it.
// AccessToken is a bearer credential: never log or return it.
//
// Drivers report the registration from every key manager response, not only the first: Keycloak
// rotates the token on every update and refuses the previous one from that moment, so a caller must
// store what each GetKey/UpdateKey returns. Empty fields mean the response carried none.
type Registration struct {
	ClientURI   string
	AccessToken string
}

// Key is an OAuth2 application registered on, or recorded for, a key manager.
type Key struct {
	ConsumerKey    string
	ConsumerSecret string
	// ConsumerSecretExpiresAt is when the consumer secret expires, in seconds since the epoch, from
	// RFC 7591's client_secret_expires_at; 0 when it never expires or the key manager does not say.
	ConsumerSecretExpiresAt int64
	Properties              map[string]any
	Registration            Registration
}

// Token is an access token minted with a key's own credentials.
type Token struct {
	AccessToken string
	TokenType   string
	ExpiresIn   int
	Scope       string
}

// TokenOptions shape a token request.
//
// Resources are RFC 8707 resource indicators: the APIs the token is for. The authorization server
// binds them into the token's audience, and MCP requires one of its clients (spec 2025-06-18,
// "Resource Parameter Implementation"). They are sent repeated rather than joined: RFC 8707 §2
// defines resource as a parameter that may appear more than once.
//
// ValidityPeriod is a hint the authorization server is free to ignore; the response carries the
// lifetime that applies. AuthMethod is the client's own token_endpoint_auth_method,
// client_secret_basic when empty, which is what a server assumes when a registration does not say.
type TokenOptions struct {
	Scopes         []string
	Resources      []string
	ValidityPeriod int
	AuthMethod     string
}

// KeyManager is implemented by every driver.
type KeyManager interface {
	Type() string
	KeyCreation() string
	// Properties are what the driver's key form offers.
	Properties() []Property
	CreateKey(ctx context.Context, properties map[string]any) (*Key, error)
	GetKey(ctx context.Context, consumerKey string, registration *Registration) (*Key, error)
	UpdateKey(ctx context.Context, consumerKey string, properties map[string]any, registration *Registration) (*Key, error)
	DeleteKey(ctx context.Context, consumerKey string, registration *Registration) error
	RequestToken(ctx context.Context, consumerKey, consumerSecret string, opts TokenOptions) (*Token, error)
}

// Base is embedded by every driver: the shared HTTP plumbing and the refusals for operations a
// driver does not override.
type Base struct {
	Config
	// Classify reads the status of a failed call; a driver replaces it where its key manager uses a
	// status code to mean something other than ClassifyStatus's reading.
	Classify    func(status int, perClient bool) string
	typ         string
	keyCreation string
	request     Requester
}

// NewBase starts a driver of the given type and key creation mode for one key manager. request may
// be nil for a driver built only to read its metadata.
func NewBase(typ, keyCreation string, cfg Config, request Requester) Base {
	return Base{Config: cfg, Classify: ClassifyStatus, typ: typ, keyCreation: keyCreation, request: request}
}

// Type is the driver type, the value a key manager's configuration names it by.
func (b *Base) Type() string { return b.typ }

// KeyCreation is KeyCreationRegister or KeyCreationProvide.
func (b *Base) KeyCreation() string { return b.keyCreation }

func (b *Base) unsupported(operation string) error {
	return &CallError{Reason: ReasonUnsupportedOperation, Detail: fmt.Sprintf("%s does not implement %s", b.typ, operation)}
}

// CreateKey is refused unless the driver implements it.
func (b *Base) CreateKey(context.Context, map[string]any) (*Key, error) {
	return nil, b.unsupported("CreateKey")
}

// GetKey is refused unless the driver implements it.
func (b *Base) GetKey(context.Context, string, *Registration) (*Key, error) {
	return nil, b.unsupported("GetKey")
}

// UpdateKey is refused unless the driver implements it.
func (b *Base) UpdateKey(context.Context, string, map[string]any, *Registration) (*Key, error) {
	return nil, b.unsupported("UpdateKey")
}

// DeleteKey is refused unless the driver implements it.
func (b *Base) DeleteKey(context.Context, string, *Registration) error {
	return b.unsupported("DeleteKey")
}

// RequestToken exchanges a key's own credentials for an access token with the client_credentials
// grant at the key manager's token endpoint (RFC 6749 §4.4). Implemented once here rather than per
// driver: it is plain RFC 6749 against a URL every key manager declares. A driver may override it.
//
// The credential is the DEVELOPER's (their consumer key and the secret they supplied, used for this
// one request and never stored), not the platform's provisioning credential: the request is sent
// anonymous, so the requester attaches nothing of its own.
func (b *Base) RequestToken(ctx context.Context, consumerKey, consumerSecret string, opts TokenOptions) (*Token, error) {
	if b.TokenEndpoint == "" {
		return nil, b.unsupported("RequestToken")
	}

	// Where the client's credential goes is the client's own choice, declared when it was registered.
	// Sending it the wrong way is refused with a plain 401, indistinguishable from a wrong secret, so
	// guessing is worse than knowing. A method the platform cannot present (private_key_jwt and the
	// like need a private key it does not hold) is refused before anything is dialled.
	method := opts.AuthMethod
	if method == "" {
		method = "client_secret_basic"
	}
	switch method {
	case "client_secret_basic", "client_secret_post":
	case "none":
		return nil, &CallError{Reason: ReasonPublicClientNoCredentials, Detail: fmt.Sprintf(
			"client %q is registered with token_endpoint_auth_method none, so it has no secret", consumerKey,
		)}
	default:
		return nil, &CallError{Reason: ReasonClientAuthMethodUnsupported, Detail: fmt.Sprintf(
			"client %q authenticates with %q, which the platform cannot present on the developer's behalf", consumerKey, method,
		)}
	}

	form := url.Values{"grant_type": {GrantTypeClientCredentials}}
	if len(opts.Scopes) > 0 {
		form.Set("scope", strings.Join(opts.Scopes, " "))
	}
	// Add, not Set: see TokenOptions.Resources.
	for _, resource := range opts.Resources {
		form.Add("resource", resource)
	}
	if opts.ValidityPeriod > 0 {
		form.Set("expiry_time", strconv.Itoa(opts.ValidityPeriod))
	}
	if method == "client_secret_post" {
		form.Set("client_id", consumerKey)
		form.Set("client_secret", consumerSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, unreachable(fmt.Sprintf("token endpoint %s", b.TokenEndpoint), err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if method == "client_secret_basic" {
		// Preferred where the client allows it: the secret stays out of the body, and so out of any
		// access log on the way.
		setClientBasicAuth(req, consumerKey, consumerSecret)
	}

	// Anonymous whichever way the credential travels: a client_secret_post request sets no
	// Authorization header, and without this the requester would add the platform's provisioning
	// token to it, which the key manager would reject as invalid_client.
	res, err := b.send(req, true)
	if err != nil {
		return nil, unreachable(fmt.Sprintf("token endpoint %s", b.TokenEndpoint), err)
	}
	if res.Status != http.StatusOK {
		// 400/401 here is the developer's own credential or scope being refused: their request, their
		// fix. Anything else is ours. The secret is redacted from the logged body: some servers echo
		// a submitted parameter back in an error.
		reason := ReasonUpstreamError
		switch res.Status {
		case http.StatusBadRequest, http.StatusUnauthorized:
			reason = ReasonTokenRequestRejected
		case http.StatusTooManyRequests:
			reason = ReasonRateLimited
		}
		sent := sentSecretForms(consumerKey, consumerSecret)
		return nil, &CallError{Reason: reason, UpstreamStatus: res.Status, Message: answerMessage(res.Status, res.Body, sent...), Detail: fmt.Sprintf(
			"token endpoint %s returned HTTP %d for client_id %q%s", b.TokenEndpoint, res.Status, consumerKey,
			bodySuffix(describeUpstreamBody(res.Body, sent...)),
		)}
	}
	data := decodeObject(res.Body)
	accessToken := stringOf(data["access_token"])
	if accessToken == "" {
		return nil, &CallError{Reason: ReasonUpstreamError, UpstreamStatus: res.Status, Message: noAccessTokenMessage, Detail: fmt.Sprintf(
			"token endpoint %s returned HTTP 200 with no access_token: %s", b.TokenEndpoint,
			orDefault(describeUpstreamBody(res.Body, sentSecretForms(consumerKey, consumerSecret)...), "(empty body)"),
		)}
	}
	return &Token{
		AccessToken: accessToken,
		TokenType:   orDefault(stringOf(data["token_type"]), "Bearer"),
		ExpiresIn:   positiveSeconds(data["expires_in"]),
		Scope:       stringOf(data["scope"]),
	}, nil
}

// Call sends one authenticated call to the key manager and classifies the outcome.
//
// Shared by every DCR-speaking driver, because the interesting differences between key managers
// are in the URLs and the body shape, not in what an HTTP 409 means. A driver replaces Classify if
// its key manager uses a status code to mean something other than ClassifyStatus's reading.
//
// registration carries the RFC 7592 registration access token when the key manager issued one; it
// then authenticates the call for that one client, in place of the platform's provisioning
// credential. A key manager that issues no such token never supplies one, and the provisioning
// credential is used throughout.
//
// A successful answer with no body is returned as an empty map.
func (b *Base) Call(ctx context.Context, method, target string, body map[string]any, okStatuses []int, registration *Registration) (map[string]any, error) {
	var payload io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("%s %s %s: encoding the request body: %w", b.typ, method, target, err)
		}
		payload = bytes.NewReader(buf)
	}
	accessToken := ""
	if registration != nil {
		accessToken = registration.AccessToken
	}
	req, err := http.NewRequestWithContext(ctx, method, target, payload)
	if err != nil {
		return nil, unreachable(fmt.Sprintf("%s %s %s", b.typ, method, target), err)
	}
	if accessToken == "" && !SameOrigin(target, b.RegistrationEndpoint) {
		// RFC 7592 lets a registration_client_uri sit on another host, but what authorizes a call there
		// is the client's own registration access token. The platform's credential is for the
		// registration endpoint's server, and is not handed to another one.
		return nil, &CallError{
			Reason: ReasonUpstreamError, Message: "Its client configuration URL is on a different server from its registration endpoint, " +
				"and the platform's credential is sent only to the registration endpoint's server.",
			Detail: fmt.Sprintf("%s %s %s: not on the origin of %s, and no registration access token", b.typ, method, target, b.RegistrationEndpoint),
		}
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	}

	// A registration access token authenticates the call on its own (RFC 7592), so the platform's
	// credential is not added beside it, in any header.
	res, err := b.send(req, accessToken != "")
	if err != nil {
		// DNS failure, refused connection, TLS mismatch, the SSRF checks refusing the destination, or
		// a failure the authenticator already classified.
		return nil, unreachable(fmt.Sprintf("%s %s %s", b.typ, method, target), err)
	}
	if !slices.Contains(okStatuses, res.Status) {
		// Whether this call addressed one client or the collection: some key managers answer an
		// unknown client id with a status that means something quite different at the collection URL.
		perClient := target != b.RegistrationEndpoint
		secrets := slices.Concat([]string{accessToken}, b.Secrets, res.Credentials)
		return nil, &CallError{Reason: b.Classify(res.Status, perClient), UpstreamStatus: res.Status, Message: answerMessage(res.Status, res.Body, secrets...), Detail: fmt.Sprintf(
			"%s %s %s: HTTP %d: %s", b.typ, method, target, res.Status,
			orDefault(describeUpstreamBody(res.Body, secrets...), "(no response body)"),
		)}
	}
	return b.parse(res.Body)
}

// SameOrigin reports whether target has the scheme, host and port of reference. A port is compared
// as it is dialed, so an explicit default port (443 for https, 80 for http) matches none.
func SameOrigin(target, reference string) bool {
	t, err := url.Parse(target)
	if err != nil || t.Host == "" {
		return false
	}
	r, err := url.Parse(reference)
	if err != nil || r.Host == "" {
		return false
	}
	return strings.EqualFold(t.Scheme, r.Scheme) && strings.EqualFold(canonicalHost(t), canonicalHost(r)) &&
		effectivePort(t) == effectivePort(r)
}

// canonicalHost is a URL's host name, with an IP literal in its canonical form, as a browser writes it:
// [2606:4700::1111] and [2606:4700:0:0:0:0:0:1111] are one host.
func canonicalHost(u *url.URL) string {
	if ip := net.ParseIP(u.Hostname()); ip != nil {
		return ip.String()
	}
	return u.Hostname()
}

// effectivePort is the port a URL is dialed on: its own as a number (so 0443 is 443, as a dialer and
// a browser read it), or its scheme's default.
func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err == nil {
			return strconv.Itoa(n)
		}
		return p
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	}
	return ""
}

func (b *Base) send(req *http.Request, anonymous bool) (*Response, error) {
	if b.request == nil {
		return nil, fmt.Errorf("%s was built without a requester", b.typ)
	}
	return b.request(req, anonymous)
}

func (b *Base) parse(body []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return map[string]any{}, nil
	}
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		return nil, &CallError{Reason: ReasonUpstreamError, Message: "Its answer was not valid JSON.", Detail: b.typ + ": response body was not valid JSON"}
	}
	if object, ok := value.(map[string]any); ok {
		return object, nil
	}
	// JSON, but not an object (null, say): nothing in it maps onto a key.
	return map[string]any{}, nil
}

// ClientURL is <registration endpoint>/<client id>: the client configuration endpoint of a key
// manager that returns no registration_client_uri. The client id is path-escaped: it is the key
// manager's to choose, and one with a slash in it must not address a different path.
func (b *Base) ClientURL(consumerKey string) string {
	endpoint, err := url.Parse(b.RegistrationEndpoint)
	if err != nil {
		// Saved endpoints are parsed when they are saved, so this is not reached in practice.
		return b.RegistrationEndpoint + "/" + url.PathEscape(consumerKey)
	}
	// Appended to the path as one segment, so a query on the registration endpoint stays the query.
	// Not with JoinPath, which would unescape a slash in the client id and clean away a "..". The
	// escaped path is built first and the path derived from it, so an escaped slash stays escaped.
	escaped := strings.TrimSuffix(endpoint.EscapedPath(), "/") + "/" + url.PathEscape(consumerKey)
	unescaped, err := url.PathUnescape(escaped)
	if err != nil {
		return b.RegistrationEndpoint + "/" + url.PathEscape(consumerKey)
	}
	endpoint.Path, endpoint.RawPath = unescaped, escaped
	return endpoint.String()
}

// ClassifyStatus reads the status of a failed key manager call. perClient is true when the call
// addressed a single client rather than the registration collection; a driver whose key manager
// departs from this reading replaces Base.Classify.
func ClassifyStatus(status int, _ bool) string {
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return ReasonRejected
	case http.StatusUnauthorized, http.StatusForbidden:
		return ReasonProvisioningCredentialRejected
	case http.StatusNotFound:
		return ReasonClientNotFound
	case http.StatusConflict:
		return ReasonConflict
	case http.StatusTooManyRequests:
		return ReasonRateLimited
	default:
		return ReasonUpstreamError
	}
}

const (
	// A key manager's error body is the most useful thing in a failure log: it is where the actual
	// diagnosis lives (RFC 6749 error/error_description, or whatever shape a given server uses). It is
	// logged whole rather than field-allowlisted, because which field carries the answer differs per
	// vendor, and bounded to this many characters.
	maxLoggedBodyChars = 2048
	// Below this length a "secret" is too likely to occur incidentally in ordinary text, where
	// redacting it would mangle the message it is meant to protect.
	minRedactableSecretChars = 6
)

// describeUpstreamBody renders a key manager's response body for the internal log: credentials that
// were sent are redacted, then the result is bounded. Redaction rather than omission is the point:
// the hazard is narrow (some servers echo a submitted parameter back in an error), so that one thing
// is neutralised instead of discarding the whole body and with it the diagnosis. A secret too short
// to redact without mangling the text cannot be neutralised that way, so a body that contains one is
// left out whole. Returns "" when there is no body, or it is left out.
func describeUpstreamBody(body []byte, secrets ...string) string {
	text := string(body)
	if strings.TrimSpace(text) == "" {
		return ""
	}
	text, ok := redactBody(body, text, redactions(secrets))
	if !ok {
		return ""
	}
	if utf8.RuneCountInString(text) > maxLoggedBodyChars {
		return string([]rune(text)[:maxLoggedBodyChars]) + "...[truncated]"
	}
	return text
}

// redactBody redacts secrets from a response body. A JSON body is redacted once decoded, since a
// JSON string can spell a secret with escapes (\u0022 for a quote) that no match on the raw body
// would find, and is re-encoded for the log.
func redactBody(body []byte, text string, forms []redaction) (string, bool) {
	var decoded any
	decoder := json.NewDecoder(bytes.NewReader(body))
	// Numbers are kept as their text, so a secret made of digits is found in them too.
	decoder.UseNumber()
	if decoder.Decode(&decoded) != nil || decoder.More() {
		return redactForms(text, forms)
	}
	redacted, ok := redactJSON(decoded, forms)
	if !ok {
		return "", false
	}
	encoded, _ := json.Marshal(redacted)
	return string(encoded), true
}

// redaction is one form a secret takes in text, prepared once for a whole response rather than for
// each value in it.
type redaction struct {
	form string
	// short is a form too short to redact without mangling the text it is in.
	short bool
}

// redactions are the forms of secrets to redact: each as written and as it appears inside a JSON
// string.
func redactions(secrets []string) []redaction {
	var forms []redaction
	for _, secret := range secrets {
		for _, form := range []string{secret, jsonEscaped(secret)} {
			if form != "" {
				forms = append(forms, redaction{form: form, short: utf8.RuneCountInString(form) < minRedactableSecretChars})
			}
		}
	}
	return forms
}

// redactForms replaces each form of a secret in text. It reports false when text holds a form too
// short to redact without mangling it, so the caller leaves the text out whole.
func redactForms(text string, forms []redaction) (string, bool) {
	for _, r := range forms {
		switch {
		case !r.short:
			text = strings.ReplaceAll(text, r.form, "[REDACTED]")
		case strings.Contains(text, r.form):
			return "", false
		}
	}
	return text, true
}

// redactJSON is redactForms over every key and string value of a decoded JSON document.
func redactJSON(v any, forms []redaction) (any, bool) {
	switch t := v.(type) {
	case string:
		return redactForms(t, forms)
	case json.Number:
		redacted, ok := redactForms(string(t), forms)
		if !ok || redacted == string(t) {
			return t, ok
		}
		return redacted, true
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			redacted, ok := redactJSON(item, forms)
			if !ok {
				return nil, false
			}
			out[i] = redacted
		}
		return out, true
	case map[string]any:
		out := make(map[string]any, len(t))
		for key, item := range t {
			redactedKey, ok := redactForms(key, forms)
			if !ok {
				return nil, false
			}
			if out[redactedKey], ok = redactJSON(item, forms); !ok {
				return nil, false
			}
		}
		return out, true
	}
	return v, true
}

// jsonEscaped is s as it appears inside a JSON string, without the quotes.
func jsonEscaped(s string) string {
	encoded, _ := json.Marshal(s)
	return string(encoded[1 : len(encoded)-1])
}

// maxMessageChars bounds CallError.Message: room for an error code and its description, not a page.
const maxMessageChars = 500

// noAccessTokenMessage is CallError.Message for a token endpoint that answered 200 with no token.
const noAccessTokenMessage = "Its token endpoint answered without an access token."

// upstreamMessage is a key manager's own explanation of a failure, for CallError.Message. Only the
// members that carry one are read, so whatever else an error body holds stays in the log:
//
//	RFC 6749 and RFC 7591   error, error_description
//	WSO2 and ThunderID      code, message, description (ThunderID's are {key, defaultValue})
//	Okta                    errorCode, errorSummary
//
// A body that is not JSON is used as it is when it is short plain text, and dropped when it is a
// page. The credentials sent are redacted, as in describeUpstreamBody.
func upstreamMessage(body []byte, secrets ...string) string {
	var parts []string
	unsafe := false
	forms := redactions(secrets)
	// Each value is redacted as it was sent, before it is trimmed: a secret echoed with surrounding
	// spaces would otherwise no longer match itself. Redacted as text: the values are already decoded,
	// and one such as "123456" would otherwise be read as a JSON number.
	add := func(v any) {
		if localised, ok := v.(map[string]any); ok {
			v = localised["defaultValue"]
		}
		redacted, ok := redactForms(stringOf(v), forms)
		if !ok {
			unsafe = true
			return
		}
		if s := strings.TrimSpace(redacted); s != "" && !slices.Contains(parts, s) {
			parts = append(parts, s)
		}
	}
	if data := decodeObject(body); len(data) > 0 {
		for _, member := range []string{"error", "error_description", "code", "message", "description", "errorCode", "errorSummary"} {
			add(data[member])
		}
	} else if text := string(body); strings.TrimSpace(text) != "" && !strings.HasPrefix(strings.TrimSpace(text), "<") && !json.Valid(body) {
		// Plain text only: JSON with none of the members above (an array, say) holds nothing chosen
		// to be shown, and the status speaks for it.
		add(text)
	}
	if unsafe {
		return ""
	}
	// Joined parts are redacted again, for a secret split across two of them.
	message, ok := redactForms(strings.Join(parts, ": "), forms)
	if !ok {
		return ""
	}
	if utf8.RuneCountInString(message) > maxMessageChars {
		return string([]rune(message)[:maxMessageChars]) + "..."
	}
	return message
}

// answerMessage is upstreamMessage, or the HTTP status when the body explains nothing, so a caller
// always learns how the key manager answered.
func answerMessage(status int, body []byte, secrets ...string) string {
	if message := upstreamMessage(body, secrets...); message != "" {
		return message
	}
	return strings.TrimSpace(fmt.Sprintf("HTTP %d %s", status, http.StatusText(status)))
}

func bodySuffix(described string) string {
	if described == "" {
		return " (no response body)"
	}
	return ": " + described
}

// ToDcrBody turns a key's properties into an RFC 7591 registration body. The only reshaping is scope:
// the API takes a list (easier to validate and render), RFC 7591 wants a space-delimited string.
// Everything else in the bag is passed through, so a driver's property list governs what a form
// offers, not what reaches the key manager.
func ToDcrBody(properties map[string]any) map[string]any {
	body := make(map[string]any, len(properties))
	maps.Copy(body, properties)
	switch scope := body["scope"].(type) {
	case []string:
		body["scope"] = strings.Join(scope, " ")
	case []any:
		parts := make([]string, 0, len(scope))
		for _, s := range scope {
			if s == nil {
				parts = append(parts, "")
				continue
			}
			parts = append(parts, fmt.Sprint(s))
		}
		body["scope"] = strings.Join(parts, " ")
	}
	return body
}

// ToKey maps a registration response onto a Key. The registration_client_uri and
// registration_access_token are the RFC 7592 follow-up credentials for this client.
func (b *Base) ToKey(properties, dcr map[string]any) *Key {
	return &Key{
		ConsumerKey:             stringOf(dcr["client_id"]),
		ConsumerSecret:          stringOf(dcr["client_secret"]),
		ConsumerSecretExpiresAt: epochSeconds(dcr["client_secret_expires_at"]),
		Properties:              properties,
		Registration: Registration{
			ClientURI:   stringOf(dcr["registration_client_uri"]),
			AccessToken: stringOf(dcr["registration_access_token"]),
		},
	}
}

// WithoutResponseMembers strips the members a registration response carries that are not client
// properties, plus any the key manager adds of its own, leaving the properties bag the API defines.
func WithoutResponseMembers(dcr map[string]any, extra ...string) map[string]any {
	properties := make(map[string]any, len(dcr))
	maps.Copy(properties, dcr)
	for _, member := range append([]string{
		"client_id", "client_secret", "client_id_issued_at",
		"client_secret_expires_at", "registration_client_uri", "registration_access_token",
	}, extra...) {
		delete(properties, member)
	}
	return properties
}

// ScopeAsList turns RFC 7591's space-delimited scope back into the list the API takes. Repeated
// whitespace yields no empty entries, and an absent scope stays absent.
func ScopeAsList(properties map[string]any) {
	if scope, ok := properties["scope"].(string); ok {
		properties["scope"] = strings.Fields(scope)
	}
}

func decodeObject(body []byte) map[string]any {
	var object map[string]any
	if json.Unmarshal(body, &object) != nil || object == nil {
		return map[string]any{}
	}
	return object
}

func stringOf(v any) string {
	s, _ := v.(string)
	return s
}

func orDefault(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// lastEpochSecond is the last second of year 9999: a later expiry is not a time anyone means.
const lastEpochSecond = 253402300799

// epochSeconds reads a time in seconds since the epoch that a key manager may send as a number or a
// string. 0, which RFC 7591 uses for a secret that never expires, and anything unreadable or out of
// range are 0.
func epochSeconds(v any) int64 {
	var n float64
	switch t := v.(type) {
	case float64:
		n = t
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		if err != nil {
			return 0
		}
		n = parsed
	}
	if n >= 1 && n <= lastEpochSecond {
		return int64(n)
	}
	return 0
}

// positiveSeconds reads a lifetime that a key manager may send as a number or a string. One that is
// not a positive number of seconds that fits an int32, which the API reports it as, reads as none.
func positiveSeconds(v any) int {
	var n float64
	switch t := v.(type) {
	case float64:
		n = t
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		if err != nil {
			return 0
		}
		n = parsed
	}
	if n >= 1 && n <= math.MaxInt32 {
		return int(n)
	}
	return 0
}
