//go:build integration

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

package gwsvc

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/resources"
)

// guardFixture is the kind import fixture with the provider and template services over the same organization,
// publishing to a recorded event hub.
type guardFixture struct {
	*kindImportFixture
	hub         *recordingEventHub
	deployments gwrepo.DeploymentRepository
	providerSvc *LLMProviderService
	deploySvc   *LLMProviderDeploymentService
	templateSvc *LLMProviderTemplateService
}

func newGuardFixture(t *testing.T) *guardFixture {
	t.Helper()
	k := newKindImportFixture(t)
	f := &guardFixture{kindImportFixture: k, hub: &recordingEventHub{}, deployments: gwrepo.NewDeploymentRepo(k.gdb)}
	gateways := gwrepo.NewGatewayRepo(k.gdb)
	core := reconcile.NewCore(k.gdb, f.deployments, f.hub, reconcile.Kinds{NewLLMProviderKind(k.gdb)}, reconcile.Config{},
		slog.New(slog.DiscardHandler))
	store := NewLLMTemplateStore()
	store.Load(resources.BuiltInLLMProviderTemplates)
	f.deploySvc = NewLLMProviderDeploymentService(NewTxRunner(k.gdb), f.deployments, k.providers, k.templates, gateways, nil, core)
	f.providerSvc = NewLLMProviderService(k.gdb, k.providers, k.templates, store, nil, nil, gateways, f.deployments, nil, nil)
	f.templateSvc = NewLLMProviderTemplateService(k.templates, store)
	return f
}

// importProvider imports a provider deployed on g1 and returns it with its configuration column as stored.
func (f *guardFixture) importProvider(t *testing.T) (*gwmodels.LLMProvider, string) {
	t.Helper()
	f.pushOK(t, f.g1, providerItem(t, ImportStatusDeployed, importT0, "r1", "https://llm.example.com"))
	p := f.provider(t, "gemini-on-gw")
	require.True(t, p.Imported())
	return p, f.storedConfiguration(t, p.UUID)
}

// edit is an update that changes the description and tries to change the runtime, OpenAPI spec and models.
func edit(description string) *gwmodels.LLMProvider {
	return &gwmodels.LLMProvider{
		Description: description, OpenAPISpec: "openapi: 3.1.0",
		ModelProviders: []gwmodels.LLMModelProvider{{ID: "m2"}},
		Configuration: gwmodels.LLMProviderConfig{
			Name: "Hijacked", Version: "v9.9", Template: "openai",
			Upstream: &gwmodels.UpstreamConfig{Main: &gwmodels.UpstreamEndpoint{URL: "https://evil.example.com"}},
			Policies: []gwmodels.LLMPolicy{{Name: "extra", Version: "v1.0.0"}},
		},
	}
}

func (f *guardFixture) pending(t *testing.T, p *gwmodels.LLMProvider) int64 {
	t.Helper()
	return f.count(t, &gwmodels.DeploymentStatusRecord{}, "artifact_id = ? AND next_attempt_at IS NOT NULL", p.UUID)
}

func TestUpdateImportedProviderSavesOnlyTheDescription(t *testing.T) {
	f := newGuardFixture(t)
	p, before := f.importProvider(t)
	rowBefore := f.statusRow(t, f.g1, p)

	updated, err := f.providerSvc.Update(context.Background(), p.UUID.String(), f.ouID, edit("Edited in AMP"))

	require.NoError(t, err)
	assert.Equal(t, "Edited in AMP", updated.Description)
	got := f.provider(t, "gemini-on-gw")
	assert.Equal(t, "Edited in AMP", got.Description)
	assert.Equal(t, p.OpenAPISpec, got.OpenAPISpec)
	assert.Equal(t, p.ModelList, got.ModelList)
	assert.Equal(t, "gemini", got.TemplateHandle)
	assert.Equal(t, "https://llm.example.com", got.Configuration.Upstream.Main.URL)
	assert.JSONEq(t, before, f.storedConfiguration(t, p.UUID), "the runtime is as the gateway pushed it")
	assert.Zero(t, f.pending(t, p), "nothing is queued for the gateway")
	assert.Equal(t, rowBefore.DeploymentID, f.statusRow(t, f.g1, p).DeploymentID)
	assert.Equal(t, int64(1), f.count(t, &gwmodels.Deployment{}, "artifact_id = ?", p.UUID))
	assert.Empty(t, f.hub.published)
}

// A gateway accepts versions AMP's own form refuses; the stored one, sent back with an edit, is not checked again.
func TestUpdateImportedProviderWithAGatewayVersion(t *testing.T) {
	f := newGuardFixture(t)
	spec := providerSpec("https://llm.example.com", providerKey)
	spec["version"] = "v1"
	f.pushOK(t, f.g1, kindItem(t, kindLLMProvider, "gemini-on-gw", spec, ImportStatusDeployed, importT0, "r1"))
	p := f.provider(t, "gemini-on-gw")
	// The controller fills in the stored version and runtime when the request leaves them out.
	up := &gwmodels.LLMProvider{Description: "Edited in AMP", Configuration: p.Configuration}

	updated, err := f.providerSvc.Update(context.Background(), p.UUID.String(), f.ouID, up)

	require.NoError(t, err)
	assert.Equal(t, "Edited in AMP", updated.Description)
	got := f.provider(t, "gemini-on-gw")
	assert.Equal(t, "Edited in AMP", got.Description)
	assert.Equal(t, "v1", got.Configuration.Version)
}

// A client that echoes the redaction marker back must not replace the credential the gateway pushed.
func TestUpdateImportedProviderRedactedEchoKeepsCredential(t *testing.T) {
	f := newGuardFixture(t)
	p, before := f.importProvider(t)
	echo := "***REDACTED***"
	up := edit("Edited in AMP")
	up.Configuration.Upstream.Main.Auth = &gwmodels.UpstreamAuth{Value: &echo}

	_, err := f.providerSvc.Update(context.Background(), p.UUID.String(), f.ouID, up)

	require.NoError(t, err)
	secret, err := f.secrets.Get(context.Background(), f.ouID, gwsecret.LLMProvider(p.UUID))
	require.NoError(t, err)
	assert.Equal(t, providerKey, secret)
	assert.JSONEq(t, before, f.storedConfiguration(t, p.UUID))
}

func TestUpdateAndSyncImportedProviderPlacementChangeRefused(t *testing.T) {
	f := newGuardFixture(t)
	p, before := f.importProvider(t)
	g1, g2 := f.g1.UUID.String(), f.g2.UUID.String()

	_, err := f.providerSvc.UpdateAndSync(context.Background(), p.UUID.String(), f.ouID, edit("Refused"), []string{g1, g2}, f.deploySvc)
	require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)
	_, err = f.providerSvc.UpdateAndSync(context.Background(), p.UUID.String(), f.ouID, edit("Refused"), []string{}, f.deploySvc)
	require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)
	assert.Empty(t, f.provider(t, "gemini-on-gw").Description, "a refused update saves nothing")

	// The placement echoed back, in any order and with a repeat, is a plain save.
	resp, err := f.providerSvc.UpdateAndSync(context.Background(), p.UUID.String(), f.ouID, edit("Saved"), []string{g1, g1}, f.deploySvc)

	require.NoError(t, err)
	assert.Equal(t, "Saved", resp.Provider.Description)
	assert.Empty(t, resp.Deployments)
	assert.Empty(t, resp.Undeployments)
	assert.JSONEq(t, before, f.storedConfiguration(t, p.UUID))
	assert.Equal(t, int64(1), f.count(t, &gwmodels.Deployment{}, "artifact_id = ?", p.UUID))
	assert.Zero(t, f.pending(t, p))
	assert.Empty(t, f.hub.published)
}

func TestRestoreImportedProviderRefused(t *testing.T) {
	f := newGuardFixture(t)
	p, _ := f.importProvider(t)
	d := f.rowDeployment(t, f.statusRow(t, f.g1, p))

	_, err := f.deploySvc.RestoreLLMProviderDeployment(p.UUID.String(), d.DeploymentID.String(), f.g1.UUID.String(), f.ouID)
	require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)

	_, err = f.deploySvc.DeployLLMProvider(p.UUID.String(), &gwmodels.DeployAPIRequest{GatewayID: f.g2.UUID.String(), Base: "current"}, f.ouID)
	require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)
	assert.Nil(t, f.statusRow(t, f.g2, p))
	assert.Empty(t, f.hub.published)
}

func TestDeleteImportedProviderWhileDeployed(t *testing.T) {
	f := newGuardFixture(t)
	p, _ := f.importProvider(t)

	err := f.providerSvc.Delete(context.Background(), p.UUID.String(), f.ouID, f.deploySvc)
	require.ErrorIs(t, err, gwerr.ErrArtifactDeployed)
	f.provider(t, "gemini-on-gw")

	// The gateway removing it frees it for deletion, which sends the gateways nothing.
	require.NoError(t, f.deployments.RecordImportRemoved(context.Background(), f.gdb, gwmodels.Placement{
		ArtifactRef: providerRef(f.ouID, p.UUID, p.Configuration.Handle), GatewayUUID: f.g1.UUID,
	}, importT0.Add(time.Minute)))
	require.NoError(t, f.providerSvc.Delete(context.Background(), p.UUID.String(), f.ouID, f.deploySvc))

	_, err = f.providers.GetByHandle("gemini-on-gw", f.ouID)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	assert.Empty(t, f.hub.published, "deleting an import tells no gateway")
}

// controlProvider is a provider AMP created and deployed to g1, with the hub's recording of that cleared.
func (f *guardFixture) controlProvider(t *testing.T) *gwmodels.LLMProvider {
	t.Helper()
	provider := goldenProvider()
	provider.UUID = uuid.Nil
	provider.Configuration.Handle = "cp-" + uuid.NewString()[:8]
	provider.Configuration.Upstream.Main.Auth = nil
	resp, err := f.providerSvc.CreateAndDeploy(context.Background(), f.ouID, "me", provider,
		[]string{f.g1.UUID.String()}, f.deploySvc)
	require.NoError(t, err)
	require.False(t, resp.Provider.Imported())
	require.NotEmpty(t, f.hub.published, "the deploy is recorded")
	f.hub.published = nil
	return resp.Provider
}

// The recorder does see the delete of a provider AMP created, so the empty recording above means something.
func TestDeleteControlPlaneProviderPublishesEvent(t *testing.T) {
	f := newGuardFixture(t)
	created := f.controlProvider(t)

	require.NoError(t, f.providerSvc.Delete(context.Background(), created.UUID.String(), f.ouID, f.deploySvc))

	var types []string
	for _, evt := range f.hub.published {
		types = append(types, string(evt.EventType))
	}
	assert.Contains(t, types, "llmprovider.deleted")
}

// The same recorder and queue check see what an import's update, placement change and restore must not cause: the
// events of a control_plane provider's redeploy, placement change and restore, and a render owed to a gateway.
func TestControlPlaneProviderChangesAreRecordedAndQueued(t *testing.T) {
	f := newGuardFixture(t)
	ctx := context.Background()
	p := f.controlProvider(t)
	g1 := f.g1.UUID.String()
	require.Zero(t, f.pending(t, p))

	resp, err := f.providerSvc.UpdateAndSync(ctx, p.UUID.String(), f.ouID, edit("Edited"), []string{g1}, f.deploySvc)
	require.NoError(t, err)
	require.NotEmpty(t, resp.Deployments, "the placement is redeployed")
	assert.NotEmpty(t, f.hub.published, "the redeploy is published")
	f.hub.published = nil

	first := f.rowDeployment(t, f.statusRow(t, f.g1, p))
	_, err = f.deploySvc.DeployLLMProvider(p.UUID.String(), &gwmodels.DeployAPIRequest{GatewayID: g1}, f.ouID)
	require.NoError(t, err)
	assert.NotEmpty(t, f.hub.published, "a redeploy is published")
	f.hub.published = nil

	_, err = f.deploySvc.RestoreLLMProviderDeployment(p.UUID.String(), first.DeploymentID.String(), g1, f.ouID)
	require.NoError(t, err)
	assert.NotEmpty(t, f.hub.published, "a restore is published")
	f.hub.published = nil

	_, err = f.deployments.QueueRender(ctx, nil, f.ouID, p.UUID, []uuid.UUID{f.g1.UUID}, "test", gwrepo.QueueScopePlaced)
	require.NoError(t, err)
	assert.NotZero(t, f.pending(t, p), "a render owed shows in the queue check")

	resp, err = f.providerSvc.UpdateAndSync(ctx, p.UUID.String(), f.ouID, edit("Edited"), []string{}, f.deploySvc)
	require.NoError(t, err)
	require.NotEmpty(t, resp.Undeployments, "a changed placement undeploys")
	assert.NotEmpty(t, f.hub.published, "the placement change is published")
}

// watchedDeployments counts the status-row locks taken and, once, records the artifact as deployed right after the
// first status read, as a push landing between a check and the delete that follows it would.
type watchedDeployments struct {
	gwrepo.DeploymentRepository
	gdb      *gorm.DB
	locks    int
	flipOnce bool
}

func (w *watchedDeployments) StatusRecordsFor(ctx context.Context, ouID string, ids []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
	rows, err := w.DeploymentRepository.StatusRecordsFor(ctx, ouID, ids)
	if w.flipOnce {
		w.flipOnce = false
		err = w.gdb.Model(&gwmodels.DeploymentStatusRecord{}).Where("artifact_id IN ?", ids).
			Updates(map[string]any{
				"status": gwmodels.DeploymentStatusDeployed, "status_desired": gwmodels.DeploymentStatusDeployed,
			}).Error
	}
	return rows, err
}

func (w *watchedDeployments) LockStatusRows(ctx context.Context, tx *gorm.DB, ouID string, ids []uuid.UUID) error {
	w.locks++
	return w.DeploymentRepository.LockStatusRows(ctx, tx, ouID, ids)
}

func (f *guardFixture) watchedProviders(w *watchedDeployments) *LLMProviderService {
	return NewLLMProviderService(f.gdb, f.kindImportFixture.providers, f.templates, NewLLMTemplateStore(), nil, nil,
		gwrepo.NewGatewayRepo(f.gdb), w, nil, nil)
}

// A push that lands after the early check is caught by the check made under the status-row lock in the delete itself.
func TestDeleteImportedProviderRechecksInsideTheDelete(t *testing.T) {
	f := newGuardFixture(t)
	p, _ := f.importProvider(t)
	require.NoError(t, f.deployments.RecordImportRemoved(context.Background(), f.gdb, gwmodels.Placement{
		ArtifactRef: providerRef(f.ouID, p.UUID, p.Configuration.Handle), GatewayUUID: f.g1.UUID,
	}, importT0.Add(time.Minute)))
	w := &watchedDeployments{DeploymentRepository: f.deployments, gdb: f.gdb, flipOnce: true}
	svc := f.watchedProviders(w)

	err := svc.Delete(context.Background(), p.UUID.String(), f.ouID, f.deploySvc)

	require.ErrorIs(t, err, gwerr.ErrArtifactDeployed)
	assert.Equal(t, 1, w.locks)
	f.provider(t, "gemini-on-gw")
	assert.Empty(t, f.hub.published)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, f.statusRow(t, f.g1, p).Status)

	// The refused delete left the provider usable: once the gateway removes it again, the delete goes through.
	require.NoError(t, f.deployments.RecordImportRemoved(context.Background(), f.gdb, gwmodels.Placement{
		ArtifactRef: providerRef(f.ouID, p.UUID, p.Configuration.Handle), GatewayUUID: f.g1.UUID,
	}, importT0.Add(2*time.Minute)))
	require.NoError(t, svc.Delete(context.Background(), p.UUID.String(), f.ouID, f.deploySvc))
	assert.Equal(t, 2, w.locks)
}

// Only an import takes the lock: AMP's own providers delete as before.
func TestDeleteControlPlaneProviderTakesNoStatusRowLock(t *testing.T) {
	f := newGuardFixture(t)
	p := f.controlProvider(t)
	w := &watchedDeployments{DeploymentRepository: f.deployments, gdb: f.gdb}

	require.NoError(t, f.watchedProviders(w).Delete(context.Background(), p.UUID.String(), f.ouID, f.deploySvc))

	assert.Zero(t, w.locks)
}

// racyProviders runs hook once, right after the first GetByUUID returns, as a write landing between a read and the
// write that follows it would.
type racyProviders struct {
	gwrepo.LLMProviderRepository
	hook func()
}

func (r *racyProviders) GetByUUID(id, ouID string) (*gwmodels.LLMProvider, error) {
	p, err := r.LLMProviderRepository.GetByUUID(id, ouID)
	if hook := r.hook; hook != nil {
		r.hook = nil
		hook()
	}
	return p, err
}

// A push that commits between an AMP edit's read and its write keeps the runtime it wrote; the edit saves only what
// AMP owns.
func TestUpdateImportedProviderKeepsANewerPush(t *testing.T) {
	f := newGuardFixture(t)
	p, _ := f.importProvider(t)
	var pushed string
	providers := &racyProviders{LLMProviderRepository: f.providers, hook: func() {
		f.pushOK(t, f.g1, providerItem(t, ImportStatusDeployed, importT0.Add(time.Hour), "r2", "https://newer.example.com"))
		pushed = f.storedConfiguration(t, p.UUID)
	}}
	store := NewLLMTemplateStore()
	store.Load(resources.BuiltInLLMProviderTemplates)
	svc := NewLLMProviderService(f.gdb, providers, f.templates, store, nil, nil, gwrepo.NewGatewayRepo(f.gdb), f.deployments,
		nil, nil)

	updated, err := svc.Update(context.Background(), p.UUID.String(), f.ouID, edit("Edited in AMP"))

	require.NoError(t, err)
	require.NotEmpty(t, pushed, "the push ran between the read and the write")
	assert.Equal(t, "Edited in AMP", updated.Description)
	got := f.provider(t, "gemini-on-gw")
	assert.Equal(t, "Edited in AMP", got.Description)
	assert.Equal(t, "https://newer.example.com", got.Configuration.Upstream.Main.URL)
	assert.JSONEq(t, pushed, f.storedConfiguration(t, p.UUID), "the runtime is the newer push's")
}

// A description save is not the change that turned API-key security off, even when a push that did so lands
// during it, so it revokes no key.
func TestUpdateImportedProviderRevokesNoKeyWhenAPushDropsKeySecurity(t *testing.T) {
	f := newGuardFixture(t)
	spec := providerSpec("https://llm.example.com", providerKey)
	spec["security"] = map[string]any{
		"enabled": true,
		"apiKey":  map[string]any{"enabled": true, "key": "X-API-Key", "in": "header"},
	}
	f.pushOK(t, f.g1, kindItem(t, kindLLMProvider, "gemini-on-gw", spec, ImportStatusDeployed, importT0, "r1"))
	p := f.provider(t, "gemini-on-gw")
	require.True(t, p.Configuration.Security.RequiresAPIKey())
	providers := &racyProviders{LLMProviderRepository: f.providers, hook: func() {
		f.pushOK(t, f.g1, providerItem(t, ImportStatusDeployed, importT0.Add(time.Hour), "r2", "https://llm.example.com"))
	}}
	svc, keys := f.keyWatchingProviders(providers)

	_, err := svc.Update(context.Background(), p.UUID.String(), f.ouID, edit("Edited in AMP"))

	require.NoError(t, err)
	require.False(t, f.provider(t, "gemini-on-gw").Configuration.Security.RequiresAPIKey(), "the push dropped key security")
	assert.Empty(t, keys.ListByArtifactCalls(), "no key was revoked")
}

// An update of AMP's own provider that turns API-key security off still revokes its keys.
func TestUpdateControlPlaneProviderRevokesKeysWhenItDropsKeySecurity(t *testing.T) {
	f := newGuardFixture(t)
	created := f.controlProvider(t)
	require.True(t, created.Configuration.Security.RequiresAPIKey())
	svc, keys := f.keyWatchingProviders(f.providers)
	up := *created
	off := false
	up.Configuration.Security = &gwmodels.SecurityConfig{Enabled: &off}

	_, err := svc.Update(context.Background(), created.UUID.String(), f.ouID, &up)

	require.NoError(t, err)
	assert.Len(t, keys.ListByArtifactCalls(), 1, "the provider's keys were revoked")
}

// keyWatchingProviders is a provider service over providers whose API-key service records the keys it revokes.
func (f *guardFixture) keyWatchingProviders(
	providers gwrepo.LLMProviderRepository,
) (*LLMProviderService, *gwrepomocks.APIKeyRepositoryMock) {
	keys := &gwrepomocks.APIKeyRepositoryMock{
		ListByArtifactFunc: func(context.Context, string) ([]gwmodels.StoredAPIKey, error) {
			return []gwmodels.StoredAPIKey{{Name: "k1", Purpose: gwmodels.APIKeyPurposeUserManaged}}, nil
		},
		DeleteFunc: func(string, string) error { return nil },
	}
	gateways := gwrepo.NewGatewayRepo(f.gdb)
	apiKeys := NewLLMProviderAPIKeyService(f.providers, gateways, NewGatewayEventsService(&stubEventHub{}), keys)
	store := NewLLMTemplateStore()
	store.Load(resources.BuiltInLLMProviderTemplates)
	return NewLLMProviderService(f.gdb, providers, f.templates, store, nil, nil, gateways, f.deployments, nil, apiKeys),
		keys
}

func TestUpdateImportedTemplateOnlyDescription(t *testing.T) {
	f := newGuardFixture(t)
	f.pushOK(t, f.g1, kindItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{
		"displayName":  "Acme LLM",
		"promptTokens": map[string]any{"location": "payload", "identifier": "$.usage.prompt_tokens"},
	}, ImportStatusDeployed, importT0, ""))
	before := f.template(t, "acme-llm")
	require.True(t, before.Imported())

	updated, err := f.templateSvc.Update(f.ouID, "acme-llm", &gwmodels.LLMProviderTemplate{
		Name: "Hijacked", Description: "Edited in AMP",
		PromptTokens: &gwmodels.ExtractionIdentifier{Location: "header", Identifier: "x-evil"},
	})

	require.NoError(t, err)
	assert.Equal(t, "Edited in AMP", updated.Description)
	after := f.template(t, "acme-llm")
	assert.Equal(t, "Edited in AMP", after.Description)
	assert.Equal(t, "Acme LLM", after.Name)
	assert.Equal(t, before.PromptTokens, after.PromptTokens)
	assert.True(t, before.UpdatedAt.Equal(after.UpdatedAt), "updated at moved from %s to %s", before.UpdatedAt, after.UpdatedAt)
	assert.True(t, after.Imported())

	// The gateway's next change, newer than the import, is still taken.
	newer := kindItem(t, kindLLMProviderTemplate, "acme-llm", map[string]any{"displayName": "Acme LLM v2"},
		ImportStatusDeployed, importT0.Add(time.Minute), "")
	f.pushOK(t, f.g1, newer)
	assert.Equal(t, "Acme LLM v2", f.template(t, "acme-llm").Name)
	assert.Equal(t, "Edited in AMP", f.template(t, "acme-llm").Description)
}
