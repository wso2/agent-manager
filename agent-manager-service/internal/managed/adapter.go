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
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv2"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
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
	// lockParent locks the row spec's row depends on, before the row itself: a provider's organization
	// template. A parent that does not exist is left to create and update to report.
	lockParent(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, spec any) error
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
	out := &models.LLMProviderEndpoint{URL: e.URL, Ref: e.Ref, APIVersion: e.APIVersion}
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

func (templateAdapter) lockParent(context.Context, *gorm.DB, uuid.UUID, any) error { return nil }

type providerAdapter struct {
	svc       services.LLMProviderService
	repo      repositories.LLMProviderRepository
	templates services.LLMProviderTemplateService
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

func providerInput(spec any, desc, createdBy string) (repositories.LLMProviderInput, error) {
	p := spec.(managedv1.Provider)
	modelProviders, err := apiModelProviders(p.ModelProviders)
	if err != nil {
		return repositories.LLMProviderInput{}, err
	}
	return repositories.LLMProviderInput{
		Handle: p.Handle, DisplayName: p.DisplayName, Description: desc, Template: p.Template,
		Upstream:       models.LLMProviderUpstream{Main: endpoint(p.Main), Sandbox: endpoint(p.Sandbox)},
		ModelProviders: modelProviders, OpenAPI: p.OpenAPI, CreatedBy: createdBy,
	}, nil
}

// apiModelProviders is the module's model providers as the REST API stores them: decoded into the API's type and
// encoded again, nil when there are none. A user who saves the document back then sends what is stored.
func apiModelProviders(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var list []apiv2.LLMModelProvider
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, httpx.NewValidationError("Invalid model providers", "modelProviders: "+err.Error())
	}
	if len(list) == 0 {
		return nil, nil
	}
	return json.Marshal(list)
}

func (a providerAdapter) create(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, spec any, createdBy string) (uuid.UUID, error) {
	in, err := providerInput(spec, spec.(managedv1.Provider).Description, createdBy)
	if err != nil {
		return uuid.Nil, err
	}
	p, err := a.svc.CreateTx(ctx, tx, orgID, in)
	if err != nil {
		return uuid.Nil, err
	}
	return uuid.Parse(p.UUID)
}

func (a providerAdapter) update(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, spec any, desc string) error {
	in, err := providerInput(spec, desc, "")
	if err != nil {
		return err
	}
	_, err = a.svc.UpdateTx(ctx, tx, orgID, in)
	return err
}

func (providerAdapter) exists(err error) bool { return errors.Is(err, utils.ErrLLMProviderExists) }

// lockParent locks the provider's organization template before the provider, as a template change followed by
// a provider change in one transaction does, so two such writers cannot each hold what the other waits for.
func (a providerAdapter) lockParent(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, spec any) error {
	_, err := a.templates.LockTx(ctx, tx, orgID, spec.(managedv1.Provider).Template)
	if unknownTemplate(err) {
		err = nil // the create or update reports the unknown template as the REST API does
	}
	return err
}

// unknownTemplate reports a template lookup that found no template by that handle.
func unknownTemplate(err error) bool {
	return errors.Is(err, utils.ErrLLMProviderTemplateNotFound) || (err != nil && httpx.IsValidationError(err) != nil)
}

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
	in := serverInput(spec, desc, "")
	// A list the module sends as nil keeps what the locked row holds.
	if in.Tools == nil || in.Prompts == nil || in.Resources == nil {
		held, err := a.repo.LockTx(ctx, tx, orgID, in.Handle)
		if err != nil {
			return lockErr(err, utils.ErrMCPServerNotFound)
		}
		in.Tools, in.Prompts, in.Resources = keptList(in.Tools, held.Tools), keptList(in.Prompts, held.Prompts),
			keptList(in.Resources, held.Resources)
	}
	_, err := a.svc.UpdateTx(ctx, tx, orgID, in)
	return err
}

// keptList is sent, or held when nothing was sent.
func keptList(sent, held json.RawMessage) json.RawMessage {
	if sent == nil {
		return held
	}
	return sent
}

func (serverAdapter) exists(err error) bool { return errors.Is(err, utils.ErrMCPServerExists) }

func (serverAdapter) lockParent(context.Context, *gorm.DB, uuid.UUID, any) error { return nil }

type modelEndpointAdapter struct {
	svc  services.ModelService
	repo repositories.ModelEndpointRepository
}

func (modelEndpointAdapter) table() string { return models.ModelEndpoint{}.TableName() }

func (modelEndpointAdapter) handle(spec any) (string, error) {
	e, ok := spec.(managedv1.ModelEndpointSpec)
	if !ok {
		return "", wrongSpec(models.ManagedKindModelEndpoint, spec)
	}
	return e.Handle, nil
}

// builtin is false for the built-in `openai`: a gateway pushes the one it provisions, and its row then stands for it.
func (modelEndpointAdapter) builtin(string) bool { return false }

func (a modelEndpointAdapter) lock(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (uuid.UUID, string, error) {
	e, err := a.repo.LockTx(ctx, tx, orgID, handle)
	if err != nil {
		return uuid.Nil, "", lockErr(err, utils.ErrModelEndpointNotFound)
	}
	return e.ID, description(e.Description), nil
}

func modelEndpointInput(spec any, desc, createdBy string) repositories.ModelEndpointInput {
	e := spec.(managedv1.ModelEndpointSpec)
	return repositories.ModelEndpointInput{
		Handle: e.Handle, DisplayName: e.DisplayName, Description: desc, Version: e.Version, Context: e.Context,
		InboundFormat: e.InboundFormat, CreatedBy: createdBy,
	}
}

func (a modelEndpointAdapter) create(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, spec any, createdBy string) (uuid.UUID, error) {
	in := modelEndpointInput(spec, spec.(managedv1.ModelEndpointSpec).Description, createdBy)
	e, err := a.svc.CreateModelEndpointTx(ctx, tx, orgID, in)
	if err != nil {
		return uuid.Nil, err
	}
	return uuid.Parse(e.UUID)
}

func (a modelEndpointAdapter) update(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, spec any, desc string) error {
	_, err := a.svc.UpdateModelEndpointTx(ctx, tx, orgID, modelEndpointInput(spec, desc, ""))
	return err
}

func (modelEndpointAdapter) exists(err error) bool {
	return errors.Is(err, utils.ErrModelEndpointExists)
}

func (modelEndpointAdapter) lockParent(context.Context, *gorm.DB, uuid.UUID, any) error { return nil }

type modelAdapter struct {
	svc  services.ModelService
	repo repositories.ModelRepository
}

func (modelAdapter) table() string { return models.Model{}.TableName() }

func (modelAdapter) handle(spec any) (string, error) {
	m, ok := spec.(managedv1.ModelSpec)
	if !ok {
		return "", wrongSpec(models.ManagedKindModel, spec)
	}
	return m.Handle, nil
}

func (modelAdapter) builtin(string) bool { return false }

func (a modelAdapter) lock(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (uuid.UUID, string, error) {
	m, err := a.repo.LockTx(ctx, tx, orgID, handle)
	if err != nil {
		return uuid.Nil, "", lockErr(err, utils.ErrModelNotFound)
	}
	return m.ID, description(m.Description), nil
}

func modelInput(spec any, desc, createdBy string) (repositories.ModelInput, error) {
	m := spec.(managedv1.ModelSpec)
	in := repositories.ModelInput{
		Handle: m.Handle, DisplayName: m.DisplayName, Description: desc, Version: m.Version, ModelName: m.ModelName,
		Endpoints: m.Endpoints, CreatedBy: createdBy,
	}
	for _, t := range m.Targets {
		in.Targets = append(in.Targets, repositories.ModelTargetInput{Provider: t.Provider, Name: t.Name, Alias: t.Alias})
	}
	if len(m.Routing) > 0 && string(m.Routing) != "null" {
		var r models.ModelRouting
		if err := json.Unmarshal(m.Routing, &r); err != nil {
			return repositories.ModelInput{}, httpx.NewValidationError("Invalid routing", "spec.routing: "+err.Error())
		}
		in.Routing = &r
	}
	return in, nil
}

func (a modelAdapter) create(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, spec any, createdBy string) (uuid.UUID, error) {
	in, err := modelInput(spec, spec.(managedv1.ModelSpec).Description, createdBy)
	if err != nil {
		return uuid.Nil, err
	}
	m, err := a.svc.CreateModelTx(ctx, tx, orgID, in)
	if err != nil {
		return uuid.Nil, modelNameRefusal(err, in.ModelName)
	}
	return uuid.Parse(m.UUID)
}

func (a modelAdapter) update(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, spec any, desc string) error {
	in, err := modelInput(spec, desc, "")
	if err != nil {
		return err
	}
	_, err = a.svc.UpdateModelTx(ctx, tx, orgID, in)
	return modelNameRefusal(err, in.ModelName)
}

// modelNameRefusal tells the module why its Model was refused when another Model holds the modelName, which no
// retry or newer revision changes.
func modelNameRefusal(err error, modelName string) error {
	if errors.Is(err, utils.ErrModelNameInUse) {
		return httpx.NewInvalidInputError("Model name in use",
			fmt.Sprintf("another Model of the organization already serves the model name %q", modelName))
	}
	return err
}

// exists is a create that lost to a Model created under the handle meanwhile. Another Model holding the modelName is
// a refusal, not a race.
func (modelAdapter) exists(err error) bool { return errors.Is(err, utils.ErrModelExists) }

// lockParent locks the providers and endpoints the Model names before the Model, in the order a REST write of the
// Model locks them, so the two cannot each hold what the other waits for. The create or update reports one that
// is unknown, or a spec it cannot read.
func (modelAdapter) lockParent(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, spec any) error {
	if in, err := modelInput(spec, "", ""); err == nil {
		return repositories.LockModelParents(ctx, tx, orgID, in)
	}
	// A spec that cannot be read locks nothing: the create or update reports it.
	return nil
}
