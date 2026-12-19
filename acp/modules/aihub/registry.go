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

package aihub

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/acp/pkg/httpx"
	"github.com/wso2/agent-manager/acp/pkg/ssrf"
)

const (
	maxPortalNameLength         = 255
	maxPortalDescriptionLength  = 1023
	maxPortalURLLength          = 500
	minPortalHandleLength       = 3
	maxPortalHandleLength       = 40
	portalSharedKeyHexLength    = 64
	portalAuthorizationScheme   = "SharedKey "
	portalAuditResource         = "api-portal"
	portalAuditKeyFingerprint   = "keyFingerprint"
	portalAuditKeyRotatedDetail = "keyRotated"
)

var (
	// As the API Control Plane's handles: hyphens only between letters or digits, never two in a row.
	portalHandlePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	// portalOrgPathPattern finds the portal organization in a public URL's path:
	// everything up to /api-portal/<organization>, and whatever page follows.
	portalOrgPathPattern   = regexp.MustCompile(`^(.*?/api-portal/[^/]+)(/.*)?$`)
	portalSharedKeyPattern = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	// reservedPortalHandles would clash with the console's own paths under
	// /ai-hubs (the create page).
	reservedPortalHandles = map[string]bool{"create": true}
)

// PortalInput registers a portal.
type PortalInput struct {
	Name        string
	Handle      string
	Description string
	URL         string
	PublicURL   string
	// SharedKey is the portal's shared key, required.
	SharedKey string
}

// PortalUpdate changes a portal; nil fields are left as they are.
type PortalUpdate struct {
	Name        *string
	Description *string
	URL         *string
	// PublicURL set to "" clears it, so links use the default organization under URL.
	PublicURL *string
	// SharedKey replaces the stored key.
	SharedKey *string
}

// Credentials turns a registered portal into the target to call it with. It is
// the only place a portal's shared key is decrypted, so how a portal is
// authenticated can change without touching the callers.
type Credentials interface {
	Target(ctx context.Context, p *Portal) (portalclient.Target, error)
}

// RegistryService manages an organization's API portal registrations. Its
// routes are audited fail-closed (the core records the intent before they
// run); the service names the portal and its details on the record.
type RegistryService interface {
	// List returns one page of the organization's portals that match q, and how many match in all.
	List(ctx context.Context, orgID string, q PortalListQuery) ([]Portal, int, error)
	Get(ctx context.Context, orgID, handle string) (*Portal, error)
	// Create registers a portal that is ready to publish to.
	Create(ctx context.Context, orgID string, in PortalInput) (*Portal, error)
	// CreateWithStatus registers a portal in the given status. A portal being
	// provisioned elsewhere starts pending and is moved on with UpdateStatus.
	CreateWithStatus(ctx context.Context, orgID string, in PortalInput, status string) (*Portal, error)
	Update(ctx context.Context, orgID, handle string, in PortalUpdate) (*Portal, error)
	UpdateStatus(ctx context.Context, orgID, handle, status string) error
	// Delete removes a portal and every draft and listing record made for it. As
	// in Platform API, the portal is not called: its listings stay there.
	Delete(ctx context.Context, orgID, handle string) error
	Credentials
}

type registryService struct {
	repo         PortalRepository
	secrets      modkit.Secrets
	allowPrivate bool
	// resolvePrivate checks where a private-allowed portal URL resolves (stubbed in tests).
	resolvePrivate func(ctx context.Context, host string) ([]netip.Addr, error)
	logger         *slog.Logger
	// webhooks removes a deleted portal's webhook secrets; nil removes none.
	webhooks portalSecretRemover
}

// portalSecretDeleteTimeout bounds removing a deleted portal's webhook secrets.
const portalSecretDeleteTimeout = 10 * time.Second

// portalSecretRemover removes the webhook secrets a portal signs its events with:
// the ones created with the portal's id as their referenceId (the console's Portal
// events card). The id, not the handle: a portal added again with the same handle
// has a new id, so a late cleanup can't remove its secret.
type portalSecretRemover interface {
	deletePortalSecrets(ctx context.Context, orgID, portalID string) error
}

// NewRegistryService creates a RegistryService. Shared keys are kept in
// secrets; allowPrivate lets portals resolve to non-public addresses.
func NewRegistryService(repo PortalRepository, secrets modkit.Secrets, allowPrivate bool, logger *slog.Logger) RegistryService {
	return &registryService{
		repo: repo, secrets: secrets, allowPrivate: allowPrivate,
		resolvePrivate: portalclient.ResolvePrivateAllowed, logger: logger,
	}
}

// sharedKeyPath is where a portal's shared key is kept in the module's secrets.
func sharedKeyPath(p *Portal) string { return "portals/" + p.ID.String() + "/shared-key" }

func (s *registryService) List(ctx context.Context, orgID string, q PortalListQuery) ([]Portal, int, error) {
	list, total, err := s.repo.List(ctx, orgID, q)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list API portals: %w", err)
	}
	return list, int(total), nil
}

func (s *registryService) Get(ctx context.Context, orgID, handle string) (*Portal, error) {
	if err := checkText(handle); err != nil {
		return nil, err
	}
	p, err := s.repo.GetByHandle(ctx, orgID, strings.TrimSpace(handle))
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPortalNotFound
		}
		return nil, fmt.Errorf("failed to get API portal: %w", err)
	}
	return p, nil
}

func (s *registryService) Create(ctx context.Context, orgID string, in PortalInput) (*Portal, error) {
	return s.CreateWithStatus(ctx, orgID, in, PortalStatusActive)
}

func (s *registryService) CreateWithStatus(ctx context.Context, orgID string, in PortalInput, status string) (*Portal, error) {
	if orgID == "" {
		return nil, fmt.Errorf("%w: organization is required", httpx.ErrInvalidInput)
	}
	if !validPortalStatus(status) {
		return nil, fmt.Errorf("%w: status must be pending, active or failed", httpx.ErrInvalidInput)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > maxPortalNameLength {
		return nil, fmt.Errorf("%w: spec.displayName is required and must be at most %d characters", httpx.ErrInvalidInput, maxPortalNameLength)
	}
	handle := strings.TrimSpace(in.Handle)
	if len(handle) < minPortalHandleLength || len(handle) > maxPortalHandleLength || !portalHandlePattern.MatchString(handle) {
		return nil, fmt.Errorf("%w: metadata.name (the handle) must be %d to %d lowercase letters, digits or single hyphens, starting and ending with a letter or digit",
			httpx.ErrInvalidInput, minPortalHandleLength, maxPortalHandleLength)
	}
	if reservedPortalHandles[handle] {
		return nil, fmt.Errorf("%w: metadata.name (the handle) %q is reserved", httpx.ErrInvalidInput, handle)
	}
	description, err := portalDescription(in.Description)
	if err != nil {
		return nil, err
	}
	pushURL, err := s.validatePushURL(ctx, in.URL)
	if err != nil {
		return nil, err
	}
	publicURL, err := validatePublicURL(in.PublicURL)
	if err != nil {
		return nil, err
	}
	sharedKey, err := validSharedKey(in.SharedKey)
	if err != nil {
		return nil, err
	}
	if err := s.urlTaken(ctx, orgID, pushURL, ""); err != nil {
		return nil, err
	}
	p := &Portal{
		ID:          newID(),
		OrgID:       orgID,
		Handle:      handle,
		DisplayName: name,
		Description: description,
		URL:         pushURL,
		PublicURL:   publicURL,
		Status:      status,
		CreatedBy:   callerID(ctx),
		// Set by the repository when the row is written.
		CreatedAt: time.Time{},
		UpdatedAt: time.Time{},
	}
	auditPortal(ctx, p)
	modkit.AuditDetail(ctx, portalAuditKeyFingerprint, keyFingerprint(sharedKey))
	putKey, err := s.prepareKey(ctx, p, sharedKey)
	if err != nil {
		return nil, err
	}
	if err := s.repo.Create(ctx, p, putKey); err != nil {
		if !errors.Is(err, ErrPortalHandleTaken) {
			err = fmt.Errorf("failed to register API portal: %w", err)
		}
		return nil, err
	}
	s.logger.InfoContext(ctx, "API portal registered", "orgID", orgID, "portal", handle, "status", status)
	return p, nil
}

func (s *registryService) Update(ctx context.Context, orgID, handle string, in PortalUpdate) (*Portal, error) {
	p, err := s.Get(ctx, orgID, handle)
	if err != nil {
		return nil, err
	}
	readAt := p.UpdatedAt
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" || utf8.RuneCountInString(name) > maxPortalNameLength {
			return nil, fmt.Errorf("%w: spec.displayName must be 1 to %d characters", httpx.ErrInvalidInput, maxPortalNameLength)
		}
		p.DisplayName = name
	}
	if in.Description != nil {
		if p.Description, err = portalDescription(*in.Description); err != nil {
			return nil, err
		}
	}
	if in.URL != nil {
		requested, err := s.validatePushURL(ctx, *in.URL)
		if err != nil {
			return nil, err
		}
		// A pending portal's URL belongs to whoever is setting it up, as on Platform API.
		if p.Status == PortalStatusPending && requested != p.URL {
			return nil, fmt.Errorf("%w: spec.url can't change while the API portal is pending", httpx.ErrInvalidInput)
		}
		p.URL = requested
		if err := s.urlTaken(ctx, orgID, p.URL, p.Handle); err != nil {
			return nil, err
		}
	}
	if in.PublicURL != nil {
		if p.PublicURL, err = validatePublicURL(*in.PublicURL); err != nil {
			return nil, err
		}
	}
	auditPortal(ctx, p)
	rotated := in.SharedKey != nil
	var also TxStep
	if rotated {
		sharedKey, err := validSharedKey(*in.SharedKey)
		if err != nil {
			return nil, err
		}
		modkit.AuditDetail(ctx, portalAuditKeyFingerprint, keyFingerprint(sharedKey))
		also, err = s.prepareKey(ctx, p, sharedKey)
		if err != nil {
			return nil, err
		}
	}
	modkit.AuditDetail(ctx, portalAuditKeyRotatedDetail, rotated)
	if err := s.repo.Update(ctx, p, readAt, also); err != nil {
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			err = ErrPortalNotFound
		case errors.Is(err, httpx.ErrConflict), errors.Is(err, ErrPortalURLTaken):
		default:
			err = fmt.Errorf("failed to update API portal: %w", err)
		}
		return nil, err
	}
	s.logger.InfoContext(ctx, "API portal updated", "orgID", orgID, "portal", p.Handle, "keyRotated", rotated)
	return p, nil
}

func (s *registryService) UpdateStatus(ctx context.Context, orgID, handle, status string) error {
	if !validPortalStatus(status) {
		return fmt.Errorf("%w: status must be pending, active or failed", httpx.ErrInvalidInput)
	}
	p, err := s.Get(ctx, orgID, handle)
	if err != nil {
		return err
	}
	p.Status = status
	auditPortal(ctx, p)
	if err := s.repo.UpdateStatus(ctx, orgID, p.ID, status); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrPortalNotFound
		}
		return fmt.Errorf("failed to update API portal status: %w", err)
	}
	return nil
}

func (s *registryService) Delete(ctx context.Context, orgID, handle string) error {
	p, err := s.Get(ctx, orgID, handle)
	if err != nil {
		return err
	}
	auditPortal(ctx, p)
	deleted, err := s.repo.Delete(ctx, orgID, p.ID, func(tx *gorm.DB) error {
		return s.secrets.In(tx).Delete(ctx, orgID, sharedKeyPath(p))
	})
	switch {
	case errors.Is(err, httpx.ErrConflict):
	case err != nil:
		err = fmt.Errorf("failed to delete API portal: %w", err)
	case !deleted:
		err = ErrPortalNotFound
	}
	if err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "API portal removed", "orgID", orgID, "portal", p.Handle)
	// After the row, as Platform API: a failed delete keeps the secrets of a portal that is
	// still registered. A secret left behind here belongs to no portal and can be removed
	// through the webhook secrets API, so a failure is logged and the delete stands.
	if s.webhooks != nil {
		// Not cut short by the caller going away: the portal is already gone.
		secretCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), portalSecretDeleteTimeout)
		defer cancel()
		if err := s.webhooks.deletePortalSecrets(secretCtx, orgID, p.ID.String()); err != nil {
			s.logger.ErrorContext(ctx, "Failed to delete the webhook secrets of a deleted API portal",
				"orgID", orgID, "portal", p.Handle, "error", err)
		}
	}
	return nil
}

// Target reads the portal's shared key into the header the portal expects.
func (s *registryService) Target(ctx context.Context, p *Portal) (portalclient.Target, error) {
	key, err := s.secrets.Get(ctx, p.OrgID, sharedKeyPath(p))
	if err != nil {
		// Unavailable, as on Platform API; the cause stays in the log and the error chain, not the reply.
		s.logger.ErrorContext(ctx, "Failed to read an API portal's shared key", "orgID", p.OrgID, "portal", p.Handle, "error", err)
		return portalclient.Target{}, &hiddenCause{msg: ErrPortalUnavailable.Error() + ": its key can't be read", errs: []error{ErrPortalUnavailable, err}}
	}
	return portalclient.Target{BaseURL: p.URL, Authorization: portalAuthorizationScheme + key}, nil
}

// prepareKey stages a shared key and returns the step that commits it with the portal.
func (s *registryService) prepareKey(ctx context.Context, p *Portal, key string) (TxStep, error) {
	path := sharedKeyPath(p)
	ctx, err := s.secrets.Prepare(ctx, p.OrgID, path, key)
	if err != nil {
		return nil, fmt.Errorf("stage the API portal's shared key: %w", err)
	}
	return func(tx *gorm.DB) error {
		return s.secrets.In(tx).Put(ctx, p.OrgID, path, key)
	}, nil
}

// urlTaken refuses a push URL another registration of the organization (other
// than the one with handle self) already has: one portal is registered once per
// organization, however it was added (registered with a new key, or linked with
// the key it already had).
// The unique (org_id, url) key settles a race between two saves.
func (s *registryService) urlTaken(ctx context.Context, orgID, pushURL, self string) error {
	p, err := s.repo.GetByURL(ctx, orgID, pushURL)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return nil
	case err != nil:
		return fmt.Errorf("failed to read API portals: %w", err)
	case p.Handle != self:
		return fmt.Errorf("%w as %q", ErrPortalURLTaken, p.Handle)
	}
	return nil
}

// validatePushURL checks the URL listings are pushed to: an absolute https URL
// without credentials, query or fragment. Unless private addresses are allowed,
// its host must resolve to public addresses only; with them allowed, never to a
// link-local (cloud metadata), unspecified, multicast or broadcast one. A host
// that doesn't resolve yet is saved: publishing to it reports it.
func (s *registryService) validatePushURL(ctx context.Context, raw string) (string, error) {
	u, err := parsePortalURL(raw, "spec.url", false)
	if err != nil {
		return "", err
	}
	if !s.allowPrivate {
		if err := ssrf.ValidateURL(ctx, u); err != nil {
			// One answer for a host that doesn't resolve and one that resolves to a private
			// address, so the reply doesn't reveal internal DNS.
			return "", fmt.Errorf("%w: url must resolve to a public address: check the host name, "+
				"or set MODULE_AI_HUB_ALLOW_PRIVATE_ADDRESSES for a portal on a private network",
				httpx.ErrInvalidInput)
		}
		return u, nil
	}
	// A private network is allowed, but never the cloud metadata endpoint and its like.
	parsed, err := url.Parse(u)
	if err != nil {
		return "", fmt.Errorf("%w: spec.url must be an absolute URL", httpx.ErrInvalidInput)
	}
	if _, err := s.resolvePrivate(ctx, parsed.Hostname()); errors.Is(err, portalclient.ErrAddressRefused) {
		return "", fmt.Errorf("%w: url must not resolve to a link-local, unspecified, multicast or broadcast address",
			httpx.ErrInvalidInput)
	}
	return u, nil
}

// validatePublicURL checks the portal organization's URL as browsers reach it, e.g.
// https://portal.example.com/api-portal/acme; "View in portal" links are built on it,
// so it names the organization. It may be http, since it is only linked to. Any
// page of the organization may be pasted: it is cut back to the organization.
// Empty means none.
func validatePublicURL(raw string) (*string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil //nolint:nilnil // no public URL: links use the default organization under the push URL
	}
	u, err := parseAbsoluteURL(raw, "spec.publicUrl", true)
	if err != nil {
		return nil, err
	}
	m := portalOrgPathPattern.FindStringSubmatch(u.Path)
	if m == nil {
		return nil, fmt.Errorf("%w: spec.publicUrl must be the portal organization's URL, e.g. https://portal.example.com/api-portal/<organization>",
			httpx.ErrInvalidInput)
	}
	u.Path, u.RawPath = m[1], ""
	public, err := canonicalWithin(u, "spec.publicUrl")
	if err != nil {
		return nil, err
	}
	return &public, nil
}

// parsePortalURL checks a portal's root URL: an absolute URL without
// credentials, query, fragment or /api-portal.
func parsePortalURL(raw, field string, allowHTTP bool) (string, error) {
	u, err := parseAbsoluteURL(raw, field, allowHTTP)
	if err != nil {
		return "", err
	}
	if strings.HasSuffix(u.Path, "/api-portal") || strings.Contains(u.Path, "/api-portal/") {
		return "", fmt.Errorf("%w: %s must be the portal's root URL, without /api-portal", httpx.ErrInvalidInput, field)
	}
	return canonicalWithin(u, field)
}

// canonicalWithin writes u canonically and checks the result still fits its column:
// escaping can make it longer than the raw value checked in parseAbsoluteURL.
func canonicalWithin(u *url.URL, field string) (string, error) {
	c := canonicalURL(u)
	if len(c) > maxPortalURLLength {
		return "", fmt.Errorf("%w: %s must be at most %d characters once escaped", httpx.ErrInvalidInput, field, maxPortalURLLength)
	}
	return c, nil
}

func parseAbsoluteURL(raw, field string, allowHTTP bool) (*url.URL, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" || len(trimmed) > maxPortalURLLength {
		return nil, fmt.Errorf("%w: %s is required and must be at most %d characters", httpx.ErrInvalidInput, field, maxPortalURLLength)
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return nil, fmt.Errorf("%w: %s must be an absolute URL", httpx.ErrInvalidInput, field)
	}
	if u.Scheme != "https" && (!allowHTTP || u.Scheme != "http") {
		if allowHTTP {
			return nil, fmt.Errorf("%w: %s must be an http or https URL", httpx.ErrInvalidInput, field)
		}
		return nil, fmt.Errorf("%w: %s must be an https URL", httpx.ErrInvalidInput, field)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("%w: %s must not carry credentials, a query or a fragment", httpx.ErrInvalidInput, field)
	}
	return u, nil
}

// canonicalURL writes a portal URL one way, so the same portal compares equal
// however it was typed: lowercase scheme and host, no default port, no
// trailing slash.
func canonicalURL(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	defaultPort := map[string]string{"https": "443", "http": "80"}[strings.ToLower(u.Scheme)]
	if port := u.Port(); port != "" && port != defaultPort {
		host += ":" + port
	}
	c := url.URL{Scheme: strings.ToLower(u.Scheme), Host: host, Path: u.Path, RawPath: u.RawPath}
	return strings.TrimRight(c.String(), "/")
}

func portalDescription(raw string) (*string, error) {
	d := strings.TrimSpace(raw)
	if utf8.RuneCountInString(d) > maxPortalDescriptionLength {
		return nil, fmt.Errorf("%w: spec.description must be at most %d characters", httpx.ErrInvalidInput, maxPortalDescriptionLength)
	}
	if d == "" {
		return nil, nil //nolint:nilnil // an empty description is stored as none
	}
	return &d, nil
}

// validSharedKey checks a raw shared key and returns it as typed: the portal
// hashes the header's text as is, so a key with uppercase letters (one linked
// from a portal set up elsewhere) must be sent unchanged, as Platform API does.
func validSharedKey(key string) (string, error) {
	// Spaces around a pasted key are dropped, as the API Control Plane does; the key is otherwise kept as typed.
	key = strings.TrimSpace(key)
	if len(key) != portalSharedKeyHexLength || !portalSharedKeyPattern.MatchString(key) {
		return "", fmt.Errorf("%w: spec.sharedKey must be %d hexadecimal characters", httpx.ErrInvalidInput, portalSharedKeyHexLength)
	}
	return key, nil
}

// keyFingerprint is a non-reversible reference to a shared key for the audit
// trail, in the core's format: a SHA-256 prefix and the last four characters.
func keyFingerprint(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "sha256:" + hex.EncodeToString(sum[:])[:12] + "…" + key[len(key)-4:]
}

func validPortalStatus(status string) bool {
	switch status {
	case PortalStatusPending, PortalStatusActive, PortalStatusFailed:
		return true
	default:
		return false
	}
}

// auditPortal names the portal and its details on the request's audit record.
func auditPortal(ctx context.Context, p *Portal) {
	modkit.AuditResource(ctx, portalAuditResource, p.ID.String(), p.Handle)
	modkit.AuditDetail(ctx, "url", p.URL)
	modkit.AuditDetail(ctx, "status", p.Status)
	if p.PublicURL != nil {
		modkit.AuditDetail(ctx, "publicUrl", *p.PublicURL)
	}
}

// callerID is the subject of the caller's token, or nil when there is none.
func callerID(ctx context.Context) *string {
	sub := modkit.PrincipalFrom(ctx).User
	if sub == "" {
		return nil
	}
	return &sub
}

// hiddenCause is an error whose message is safe to show, while errors.Is and errors.As
// still reach its cause.
type hiddenCause struct {
	msg  string
	errs []error
}

func (e *hiddenCause) Error() string   { return e.msg }
func (e *hiddenCause) Unwrap() []error { return e.errs }
