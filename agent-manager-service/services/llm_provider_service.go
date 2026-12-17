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

package services

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// LLMProviderService serves an organization's LLM providers.
type LLMProviderService interface {
	// List is one page of the organization's providers, oldest first, and how many there are in all.
	List(ctx context.Context, ouID string, limit, offset int32) ([]*models.LLMProviderResponse, int32, error)
	Get(ctx context.Context, ouID, handle string) (*models.LLMProviderResponse, error)
	Create(ctx context.Context, ouID string, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error)
	Update(ctx context.Context, ouID string, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error)
	Delete(ctx context.Context, ouID, handle string) error

	// CreateTx and UpdateTx check and fill a provider as Create and Update do, reading its template through tx,
	// and write it in tx, which they never leave, so a caller can make them part of its own transaction. The
	// organization must already exist. CreateTx keeps in.CreatedBy as given.
	CreateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error)
	UpdateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error)
}

type llmProviderService struct {
	repo      repositories.LLMProviderRepository
	templates LLMProviderTemplateService
}

// NewLLMProviderService returns the provider service over repo; templates resolves the template a provider names.
func NewLLMProviderService(repo repositories.LLMProviderRepository, templates LLMProviderTemplateService) LLMProviderService {
	return &llmProviderService{repo: repo, templates: templates}
}

// Auth types an endpoint takes.
const (
	upstreamAuthAPIKey = "api-key"
	upstreamAuthNone   = "none"
)

// maxProviderDescription is the longest description a provider stores.
const maxProviderDescription = 1024

func validateProviderHandle(handle string) error {
	if !templateHandlePattern.MatchString(handle) {
		return httpx.NewInvalidInputError("Invalid LLM provider handle",
			"an LLM provider handle is 1 to 255 letters, digits, '-' or '_'")
	}
	return nil
}

// prepare checks a provider and fills what its template supplies: the main endpoint's URL and its auth type and
// header where the caller left them unset, and the template's value prefix on a new credential. A create gets the
// template's auth block when it sends none; an update does not, since there an absent auth block removes the
// endpoint's credential.
func (s *llmProviderService) prepare(ctx context.Context, ouID string, in *repositories.LLMProviderInput, create bool) error {
	return s.check(in, create, func(handle string) (*models.LLMProviderTemplateResponse, error) {
		return s.templates.Get(ctx, ouID, handle)
	})
}

// prepareTx is prepare, reading the template through tx and locking it there, so a delete of the template
// waits for the provider that names it and then sees it in use.
func (s *llmProviderService) prepareTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in *repositories.LLMProviderInput, create bool) error {
	return s.check(in, create, func(handle string) (*models.LLMProviderTemplateResponse, error) {
		return s.templates.LockTx(ctx, tx, orgID, handle)
	})
}

// check is prepare's body; template looks the provider's template up.
func (s *llmProviderService) check(in *repositories.LLMProviderInput, create bool, template func(string) (*models.LLMProviderTemplateResponse, error)) error {
	if err := validateProviderHandle(in.Handle); err != nil {
		return err
	}
	if len(in.Description) > maxProviderDescription {
		return httpx.NewInvalidInputError("Invalid LLM provider description",
			fmt.Sprintf("a description is at most %d characters", maxProviderDescription))
	}
	if in.Template == "" {
		return httpx.NewInvalidInputError("Missing template", "spec.template is required")
	}
	t, err := template(in.Template)
	if errors.Is(err, utils.ErrLLMProviderTemplateNotFound) || httpx.IsValidationError(err) != nil {
		return httpx.NewInvalidInputError("Unknown template", fmt.Sprintf("no LLM provider template %q", in.Template))
	}
	if err != nil {
		return err
	}
	// Removing a credential is dropping the auth block (or type none); an empty value would do it unseen. Checked
	// before the template's prefix turns a blank value into a non-empty one.
	if err := refuseEmptyCredential(in.Upstream); err != nil {
		return err
	}
	// The defaults go into copies of the endpoints, so the caller's input stays as it sent it.
	in.Upstream.Main, in.Upstream.Sandbox = copyEndpoint(in.Upstream.Main), copyEndpoint(in.Upstream.Sandbox)
	applyTemplateDefaults(&in.Upstream, t.Metadata, create)
	// A new provider that brings no specification starts with its template's, as AI Workspace does.
	if create && in.OpenAPI == "" && t.Metadata != nil {
		in.OpenAPI = t.Metadata.OpenAPISpec
	}
	if in.Upstream.Main == nil || (in.Upstream.Main.URL == "" && in.Upstream.Main.Ref == "") {
		return httpx.NewInvalidInputError("Missing upstream", "spec.upstream.main needs a url or a ref (or a template that supplies one)")
	}
	for _, e := range providerEndpoints(in.Upstream) {
		if e.endpoint == nil || e.endpoint.Auth == nil {
			continue
		}
		if t := e.endpoint.Auth.Type; t != upstreamAuthAPIKey && t != upstreamAuthNone {
			return httpx.NewInvalidInputError("Invalid upstream auth",
				fmt.Sprintf("spec.upstream.%s.auth.type must be %q or %q", e.name, upstreamAuthAPIKey, upstreamAuthNone))
		}
	}
	return nil
}

// copyEndpoint is a copy of e that shares nothing with it.
func copyEndpoint(e *models.LLMProviderEndpoint) *models.LLMProviderEndpoint {
	if e == nil {
		return nil
	}
	own := *e
	if e.Auth != nil {
		auth := *e.Auth
		if auth.Value != nil {
			v := *auth.Value
			auth.Value = &v
		}
		own.Auth = &auth
	}
	return &own
}

type namedEndpoint struct {
	name     string
	endpoint *models.LLMProviderEndpoint
}

func providerEndpoints(up models.LLMProviderUpstream) []namedEndpoint {
	return []namedEndpoint{{"main", up.Main}, {"sandbox", up.Sandbox}}
}

// refuseEmptyCredential refuses an endpoint whose auth (of any type but none) sends an empty value.
func refuseEmptyCredential(up models.LLMProviderUpstream) error {
	for _, e := range providerEndpoints(up) {
		if e.endpoint == nil || e.endpoint.Auth == nil || e.endpoint.Auth.Type == upstreamAuthNone {
			continue
		}
		if v := e.endpoint.Auth.Value; v != nil && strings.TrimSpace(*v) == "" {
			return httpx.NewInvalidInputError("Invalid upstream auth", fmt.Sprintf(
				"spec.upstream.%s.auth.value is empty; leave it out to keep the credential, or drop the auth block to remove it", e.name))
		}
	}
	return nil
}

// applyTemplateDefaults fills the main endpoint from the template's metadata wherever the caller left it unset;
// it adds an auth block only when addAuth is set. Caller-supplied values always win.
func applyTemplateDefaults(up *models.LLMProviderUpstream, m *models.LLMProviderTemplateMetadata, addAuth bool) {
	if m == nil {
		return
	}
	hasAuth := m.Auth != nil && (m.Auth.Type != "" || m.Auth.Header != "" || m.Auth.ValuePrefix != "")
	if m.EndpointURL == "" && !hasAuth {
		return
	}
	if up.Main == nil {
		up.Main = &models.LLMProviderEndpoint{}
	}
	main := up.Main
	if main.URL == "" && main.Ref == "" {
		main.URL = m.EndpointURL
	}
	if !hasAuth {
		return
	}
	if main.Auth == nil {
		if !addAuth {
			return
		}
		main.Auth = &models.LLMProviderEndpointAuth{}
	}
	if main.Auth.Type == "" {
		main.Auth.Type = m.Auth.Type
	}
	if main.Auth.Header == "" {
		main.Auth.Header = m.Auth.Header
	}
	if v := main.Auth.Value; m.Auth.ValuePrefix != "" && v != nil && *v != "" && !strings.HasPrefix(*v, m.Auth.ValuePrefix) {
		prefixed := m.Auth.ValuePrefix + *v
		main.Auth.Value = &prefixed
	}
}

func (s *llmProviderService) List(ctx context.Context, ouID string, limit, offset int32) ([]*models.LLMProviderResponse, int32, error) {
	all, err := s.repo.List(ctx, ouID)
	if err != nil {
		return nil, 0, err
	}
	total := int32(len(all))
	start := min(offset, total)
	end := min(start+limit, total)
	return all[start:end], total, nil
}

func (s *llmProviderService) Get(ctx context.Context, ouID, handle string) (*models.LLMProviderResponse, error) {
	if err := validateProviderHandle(handle); err != nil {
		return nil, err
	}
	return s.repo.Get(ctx, ouID, handle)
}

func (s *llmProviderService) Create(ctx context.Context, ouID string, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
	if err := s.prepare(ctx, ouID, &in, true); err != nil {
		return nil, err
	}
	if claims := jwtassertion.GetTokenClaims(ctx); claims != nil {
		in.CreatedBy = claims.Sub
	}
	return s.repo.Create(ctx, ouID, in)
}

func (s *llmProviderService) CreateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
	if err := s.prepareTx(ctx, tx, orgID, &in, true); err != nil {
		return nil, err
	}
	p, err := s.repo.CreateTx(ctx, tx, orgID, in)
	if err != nil {
		return nil, fmt.Errorf("creating LLM provider %q: %w", in.Handle, err)
	}
	return p, nil
}

func (s *llmProviderService) UpdateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
	if err := s.prepareTx(ctx, tx, orgID, &in, false); err != nil {
		return nil, err
	}
	p, err := s.repo.UpdateTx(ctx, tx, orgID, in)
	if err != nil {
		return nil, fmt.Errorf("updating LLM provider %q: %w", in.Handle, err)
	}
	return p, nil
}

func (s *llmProviderService) Update(ctx context.Context, ouID string, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
	if err := s.prepare(ctx, ouID, &in, false); err != nil {
		return nil, err
	}
	return s.repo.Update(ctx, ouID, in)
}

func (s *llmProviderService) Delete(ctx context.Context, ouID, handle string) error {
	if err := validateProviderHandle(handle); err != nil {
		return err
	}
	return s.repo.Delete(ctx, ouID, handle)
}
