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

package managed

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// adapter is what the apply rules need of one kind of core resource. Every method runs in the transaction it is
// given; create and update go through the same service functions the REST API uses, so they validate alike.
type adapter interface {
	// table is the kind's core table, whose rows have id, org_id and handle.
	table() string
	// handle is the handle spec names; an error is a spec of the wrong type.
	handle(spec any) (string, error)
	// builtin reports a handle that names a built-in resource, which has no row.
	builtin(handle string) bool
	// lock locks the row with the handle and returns its id and description; not found is errNoRow.
	lock(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (uuid.UUID, string, error)
	// create creates the row spec describes and returns its id.
	create(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, spec any, createdBy string) (uuid.UUID, error)
	// update replaces the row spec names, keeping description, which users edit.
	update(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, spec any, description string) error
	// exists reports a create that lost to a row created meanwhile.
	exists(err error) bool
}

// errNoRow is a lock that found no row with the handle.
var errNoRow = errors.New("managed: no row with the handle")

func wrongSpec(kind string, spec any) error {
	return fmt.Errorf("managed: %s takes its managedv1 spec, not %T", kind, spec)
}

func lockErr(err, notFound error) error {
	if errors.Is(err, notFound) {
		return errNoRow
	}
	return err
}

// endpoint is a managed endpoint as the REST input has it: no auth type means no credential.
func endpoint(e *managedv1.Endpoint) *models.LLMProviderEndpoint {
	if e == nil {
		return nil
	}
	out := &models.LLMProviderEndpoint{URL: e.URL, Ref: e.Ref}
	if e.AuthType != "" {
		out.Auth = &models.LLMProviderEndpointAuth{Type: e.AuthType, Header: e.AuthHeader, Value: e.Credential}
	}
	return out
}

func description(d *string) string {
	if d == nil {
		return ""
	}
	return *d
}

type templateAdapter struct {
	svc  services.LLMProviderTemplateService
	repo repositories.LLMProviderTemplateRepository
}

func (templateAdapter) table() string { return models.LLMProviderTemplate{}.TableName() }

func (templateAdapter) handle(spec any) (string, error) {
	t, ok := spec.(managedv1.Template)
	if !ok {
		return "", wrongSpec(models.ManagedKindLLMProviderTemplate, spec)
	}
	return t.Handle, nil
}

func (templateAdapter) builtin(handle string) bool {
	_, ok := models.BuiltInLLMProviderTemplate(handle)
	return ok
}

func (a templateAdapter) lock(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (uuid.UUID, string, error) {
	t, err := a.repo.LockTx(ctx, tx, orgID, handle)
	if err != nil {
		return uuid.Nil, "", lockErr(err, utils.ErrLLMProviderTemplateNotFound)
	}
	return t.ID, description(t.Description), nil
}

func templateInput(spec any, desc, createdBy string) repositories.LLMProviderTemplateInput {
	t := spec.(managedv1.Template)
	in := repositories.LLMProviderTemplateInput{
		Handle: t.Handle, DisplayName: t.DisplayName, Description: desc, CreatedBy: createdBy,
		Metadata: &models.LLMProviderTemplateMetadata{EndpointURL: t.EndpointURL, LogoURL: t.LogoURL, OpenapiSpecURL: t.OpenAPISpecURL},
	}
	if t.AuthType != "" || t.AuthHeader != "" || t.AuthValuePrefix != "" {
		in.Metadata.Auth = &models.LLMProviderTemplateAuth{Type: t.AuthType, Header: t.AuthHeader, ValuePrefix: t.AuthValuePrefix}
	}
	return in
}

func (a templateAdapter) create(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, spec any, createdBy string) (uuid.UUID, error) {
	t, err := a.svc.CreateTx(ctx, tx, orgID, templateInput(spec, spec.(managedv1.Template).Description, createdBy))
	if err != nil {
		return uuid.Nil, err
	}
	return uuid.Parse(t.UUID)
}

func (a templateAdapter) update(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, spec any, desc string) error {
	_, err := a.svc.UpdateTx(ctx, tx, orgID, templateInput(spec, desc, ""))
	return err
}

func (templateAdapter) exists(err error) bool {
	return errors.Is(err, utils.ErrLLMProviderTemplateExists)
}

type providerAdapter struct {
	svc  services.LLMProviderService
	repo repositories.LLMProviderRepository
}

func (providerAdapter) table() string { return models.LLMProvider{}.TableName() }

func (providerAdapter) handle(spec any) (string, error) {
	p, ok := spec.(managedv1.Provider)
	if !ok {
		return "", wrongSpec(models.ManagedKindLLMProvider, spec)
	}
	return p.Handle, nil
}

func (providerAdapter) builtin(string) bool { return false }

func (a providerAdapter) lock(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (uuid.UUID, string, error) {
	p, err := a.repo.LockTx(ctx, tx, orgID, handle)
	if err != nil {
		return uuid.Nil, "", lockErr(err, utils.ErrLLMProviderNotFound)
	}
	return p.ID, description(p.Description), nil
}

func providerInput(spec any, desc, createdBy string) repositories.LLMProviderInput {
	p := spec.(managedv1.Provider)
	return repositories.LLMProviderInput{
		Handle: p.Handle, DisplayName: p.DisplayName, Description: desc, Template: p.Template,
		Upstream:       models.LLMProviderUpstream{Main: endpoint(p.Main), Sandbox: endpoint(p.Sandbox)},
		ModelProviders: p.ModelProviders, OpenAPI: p.OpenAPI, CreatedBy: createdBy,
	}
}

func (a providerAdapter) create(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, spec any, createdBy string) (uuid.UUID, error) {
	p, err := a.svc.CreateTx(ctx, tx, orgID, providerInput(spec, spec.(managedv1.Provider).Description, createdBy))
	if err != nil {
		return uuid.Nil, err
	}
	return uuid.Parse(p.UUID)
}

func (a providerAdapter) update(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, spec any, desc string) error {
	_, err := a.svc.UpdateTx(ctx, tx, orgID, providerInput(spec, desc, ""))
	return err
}

func (providerAdapter) exists(err error) bool { return errors.Is(err, utils.ErrLLMProviderExists) }

type serverAdapter struct {
	svc  services.MCPServerService
	repo repositories.MCPServerRepository
}

func (serverAdapter) table() string { return models.MCPServer{}.TableName() }

func (serverAdapter) handle(spec any) (string, error) {
	s, ok := spec.(managedv1.Server)
	if !ok {
		return "", wrongSpec(models.ManagedKindMCPServer, spec)
	}
	return s.Handle, nil
}

func (serverAdapter) builtin(string) bool { return false }

func (a serverAdapter) lock(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (uuid.UUID, string, error) {
	s, err := a.repo.LockTx(ctx, tx, orgID, handle)
	if err != nil {
		return uuid.Nil, "", lockErr(err, utils.ErrMCPServerNotFound)
	}
	return s.ID, description(s.Description), nil
}

func serverInput(spec any, desc, createdBy string) repositories.MCPServerInput {
	s := spec.(managedv1.Server)
	in := repositories.MCPServerInput{
		Handle: s.Handle, DisplayName: s.DisplayName, Description: desc, CreatedBy: createdBy,
		Upstream:     models.MCPServerUpstream{URL: s.Upstream.URL},
		SpecVersions: s.SpecVersions, Tools: s.Tools, Prompts: s.Prompts, Resources: s.Resources,
	}
	if s.Upstream.AuthType != "" {
		in.Upstream.Auth = &models.MCPServerAuth{Type: s.Upstream.AuthType, Header: s.Upstream.AuthHeader, Value: s.Upstream.Credential}
	}
	return in
}

func (a serverAdapter) create(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, spec any, createdBy string) (uuid.UUID, error) {
	s, err := a.svc.CreateTx(ctx, tx, orgID, serverInput(spec, spec.(managedv1.Server).Description, createdBy))
	if err != nil {
		return uuid.Nil, err
	}
	return uuid.Parse(s.UUID)
}

func (a serverAdapter) update(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, spec any, desc string) error {
	_, err := a.svc.UpdateTx(ctx, tx, orgID, serverInput(spec, desc, ""))
	return err
}

func (serverAdapter) exists(err error) bool { return errors.Is(err, utils.ErrMCPServerExists) }
