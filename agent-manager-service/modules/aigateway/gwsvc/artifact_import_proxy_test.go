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
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

const (
	llmProxyHandle = "shop-proxy"
	proxyPrimary   = "sk-primary"
	proxySecondary = "sk-secondary"
)

type llmProxyFixture struct {
	*mcpImportFixture
	llm        gwrepo.LLMProxyRepository
	providerID uuid.UUID
	otherID    uuid.UUID
}

func newLLMProxyFixture(t *testing.T) *llmProxyFixture {
	t.Helper()
	m := newMCPImportFixture(t)
	f := &llmProxyFixture{mcpImportFixture: m, providerID: uuid.New(), otherID: uuid.New()}
	gdb := db.GetDB()
	core := &gwtest.Core{}
	core.AddLLMProvider(m.ouID, modkit.LLMProvider{ID: f.providerID.String(), Handle: "openai", DisplayName: "OpenAI", Template: "openai"}, "")
	core.AddLLMProvider(m.ouID, modkit.LLMProvider{ID: f.otherID.String(), Handle: "anthropic", DisplayName: "Anthropic", Template: "anthropic"}, "")
	f.llm = gwrepo.NewLLMProxyRepo(gdb, m.secrets)
	m.svc = NewArtifactImportService(gdb, m.managed, gwrepo.NewDeploymentRepo(gdb), m.imports,
		gwrepo.NewLLMProviderTemplateConfigRepo(gdb), gwrepo.NewLLMProviderRepo(gdb, core), f.llm,
		gwrepo.NewBudgetRepository(gdb, nil), m.svc.gateways, m.svc.mcp, repositories.NewCoreReadAPI(gdb, nil, nil), m.secrets, discardLogger())
	return f
}

// proxyPush is a pushed LlmProxy in the legacy shape unless mutate changes the spec.
func llmProxyPush(t *testing.T, project string, mutate func(spec map[string]any)) json.RawMessage {
	t.Helper()
	spec := map[string]any{
		"displayName": "Shop", "version": "v1.0", "context": "/shop", "vhost": "shop.example.com",
		"provider": map[string]any{"id": "openai", "auth": map[string]any{"type": "api-key", "header": "x-key", "value": proxyPrimary}},
		"additionalProviders": []any{map[string]any{
			"id": "anthropic", "as": "claude", "auth": map[string]any{"type": "api-key", "header": "x-api-key", "value": proxySecondary},
		}},
		"resilience": map[string]any{"timeout": "15s"},
	}
	if mutate != nil {
		mutate(spec)
	}
	meta := map[string]any{"name": llmProxyHandle}
	if project != "" {
		meta["annotations"] = map[string]any{importProjectAnnotation: project}
	}
	raw, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": kindLLMProxy, "metadata": meta, "spec": spec,
	})
	require.NoError(t, err)
	return raw
}

func (f *llmProxyFixture) item(t *testing.T, project string, at time.Time, mutate func(spec map[string]any)) ImportArtifactRequest {
	t.Helper()
	return ImportArtifactRequest{
		DPID: uuid.NewString(), Configuration: llmProxyPush(t, project, mutate), Status: ImportStatusDeployed,
		CreatedAt: at, UpdatedAt: at, DeployedAt: &at,
	}
}

func (f *llmProxyFixture) stored(t *testing.T) *gwmodels.LLMProxy {
	t.Helper()
	p, err := f.llm.GetByIDCtx(context.Background(), llmProxyHandle, f.ouID)
	require.NoError(t, err)
	return p
}

func (f *llmProxyFixture) content(t *testing.T, id uuid.UUID) string {
	t.Helper()
	var d gwmodels.Deployment
	require.NoError(t, db.GetDB().Where("artifact_id = ? AND name = ?", id, gwrepo.ImportedDeploymentName).Take(&d).Error)
	return string(d.Content)
}

func (f *llmProxyFixture) secret(t *testing.T, id uuid.UUID) string {
	t.Helper()
	v, err := f.secrets.Get(context.Background(), f.ouID, gwsecret.LLMProxy(id))
	require.NoError(t, err)
	return v
}

func TestImportLLMProxyCreatesMarkedProxy(t *testing.T) {
	f := newLLMProxyFixture(t)
	projectID := f.project(t, "proj-a")
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	it := f.item(t, "proj-a", at, nil)

	resp := f.run(it)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Empty(t, f.managed.Applied, "no core write")
	assert.Zero(t, f.managed.DoCalls)
	p := f.stored(t)
	assert.Equal(t, p.UUID.String(), resp.Artifacts[it.DPID].ID)
	assert.Equal(t, f.providerID, p.ProviderUUID, "the provider is the core's")
	assert.Equal(t, projectID, p.ProjectUUID)
	assert.Equal(t, "Shop", p.Name)
	assert.Equal(t, "v1.0", p.Version)
	require.NotNil(t, p.Configuration.Context)
	assert.Equal(t, "/shop", *p.Configuration.Context)
	require.NotNil(t, p.Configuration.Vhost)
	assert.Equal(t, "shop.example.com", *p.Configuration.Vhost)
	m := f.mark(t, p.UUID)
	require.NotNil(t, m)
	assert.Nil(t, m.CoreKind)
	assert.Nil(t, m.CoreID)
	assert.Equal(t, f.gateway.Name, m.SourceLabel)
	placed, ok := f.placed(t, f.gateway, p.UUID)
	require.True(t, ok)
	assert.Equal(t, at.UnixMicro(), placed.Revision)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, placed.Status)
}

func TestImportLLMProxyStagesTheCredentialForAnExternalVault(t *testing.T) {
	f := newLLMProxyFixture(t)
	vault := f.mcpImportFixture.behindHostVault()
	f.llm = gwrepo.NewLLMProxyRepo(db.GetDB(), vault)
	f.svc.llmProxies = f.llm
	f.project(t, "proj-a")
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)

	require.Equal(t, 1, f.run(f.item(t, "proj-a", at, nil)).Success)
	rotated := f.item(t, "proj-a", at.Add(time.Minute), func(spec map[string]any) {
		spec["provider"] = map[string]any{"id": "openai", "auth": map[string]any{"type": "api-key", "value": "sk-rotated"}}
	})
	resp := f.run(rotated)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, 4, vault.runs, "each credential staged once, then run again")
	secret, err := vault.Get(context.Background(), f.ouID, gwsecret.LLMProxy(f.stored(t).UUID))
	require.NoError(t, err)
	assert.Equal(t, "sk-rotated", secret)
}

// replayingVault rolls back a transaction's first run, with the credentials it stored, and runs it again, as a retry
// after a deadlock does.
type replayingVault struct {
	*gwtest.Secrets
	stored [][2]string
	runs   int
}

func (v *replayingVault) Put(ctx context.Context, orgID, path, value string) error {
	v.stored = append(v.stored, [2]string{orgID, path})
	return v.Secrets.Put(ctx, orgID, path, value)
}

func (v *replayingVault) In(*gorm.DB) modkit.Secrets { return v }

func (v *replayingVault) WithCredentialTransaction(
	ctx context.Context, gdb *gorm.DB, fn func(context.Context, *gorm.DB) error,
) error {
	errRetry := errors.New("retry")
	v.runs, v.stored = v.runs+1, nil
	err := gdb.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := fn(ctx, tx); err != nil {
			return err
		}
		return errRetry
	})
	if !errors.Is(err, errRetry) {
		return err
	}
	for _, s := range v.stored {
		if err := v.Secrets.Delete(ctx, s[0], s[1]); err != nil {
			return err
		}
	}
	v.runs++
	return gdb.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return fn(ctx, tx) })
}

func TestImportLLMProxyRetryStoresTheCredentialAgain(t *testing.T) {
	f := newLLMProxyFixture(t)
	vault := &replayingVault{Secrets: gwtest.NewSecrets()}
	f.llm = gwrepo.NewLLMProxyRepo(db.GetDB(), vault)
	f.svc.llmProxies, f.svc.secrets = f.llm, vault
	f.project(t, "proj-a")

	resp := f.run(f.item(t, "proj-a", time.Now().UTC(), nil))

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, 2, vault.runs)
	secret, err := vault.Get(context.Background(), f.ouID, gwsecret.LLMProxy(f.stored(t).UUID))
	require.NoError(t, err, "the retry stores the pushed credential")
	assert.Equal(t, proxyPrimary, secret)
}

func TestImportLLMProxyNewestRevisionWinsAcrossGateways(t *testing.T) {
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	other, _ := f.otherGateway(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	withPath := func(c string) func(spec map[string]any) { return func(spec map[string]any) { spec["context"] = c } }
	require.Equal(t, 1, f.run(f.item(t, "proj-a", at, withPath("/new"))).Success)

	resp := f.runOn(other, f.item(t, "proj-a", at.Add(-time.Minute), withPath("/old")))

	require.Equal(t, 1, resp.Success, "%+v", resp)
	p := f.stored(t)
	assert.Equal(t, "/new", *p.Configuration.Context, "an older push from another gateway changes nothing")
	placed, ok := f.placed(t, other, p.UUID)
	require.True(t, ok, "the other gateway's placement is recorded")
	assert.Equal(t, at.Add(-time.Minute).UnixMicro(), placed.Revision)

	require.Equal(t, 1, f.runOn(other, f.item(t, "proj-a", at.Add(time.Minute), withPath("/newest"))).Success)
	assert.Equal(t, "/newest", *f.stored(t).Configuration.Context)
}

func TestImportLLMProxyOlderRepeatInOnePushChangesNothing(t *testing.T) {
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	require.Equal(t, 1, f.run(f.item(t, "proj-a", at, nil)).Success)
	newer := f.item(t, "proj-a", at.Add(2*time.Minute), func(spec map[string]any) { spec["context"] = "/newer" })
	older := f.item(t, "proj-a", at.Add(time.Minute), func(spec map[string]any) { spec["context"] = "/older" })

	resp := f.run(newer, older)

	require.Equal(t, 2, resp.Success, "%+v", resp)
	p := f.stored(t)
	assert.Equal(t, "/newer", *p.Configuration.Context)
	placed, _ := f.placed(t, f.gateway, p.UUID)
	assert.Equal(t, at.Add(2*time.Minute).UnixMicro(), placed.Revision)
}

func TestImportLLMProxyRemovedNewestRevisionStillWins(t *testing.T) {
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	other, _ := f.otherGateway(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	require.Equal(t, 1, f.run(f.item(t, "proj-a", at, func(spec map[string]any) { spec["context"] = "/new" })).Success)
	gone := f.item(t, "proj-a", at, nil)
	gone.Status, gone.UpdatedAt = ImportStatusUndeployed, at.Add(time.Minute)
	require.Equal(t, 1, f.run(gone).Success)

	older := f.item(t, "proj-a", at.Add(-time.Minute), func(spec map[string]any) { spec["context"] = "/old" })
	require.Equal(t, 1, f.runOn(other, older).Success)

	assert.Equal(t, "/new", *f.stored(t).Configuration.Context, "the newest revision any gateway pushed wins")
}

func TestImportLLMProxyEqualRevisionKeepsTheSettings(t *testing.T) {
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	first := f.item(t, "proj-a", at, func(spec map[string]any) { spec["context"] = "/first" })
	second := f.item(t, "proj-a", at, func(spec map[string]any) { spec["context"] = "/second" })

	resp := f.run(first, second)

	require.Equal(t, 2, resp.Success, "%+v", resp)
	assert.Equal(t, "/first", *f.stored(t).Configuration.Context, "only a newer revision rewrites the settings")
}

func TestImportedLLMProxyDescriptionSaveGoesByTheCheckedID(t *testing.T) {
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	require.Equal(t, 1, f.run(f.item(t, "proj-a", time.Now().UTC(), nil)).Success)
	svc := &LLMProxyService{proxyRepo: f.llm}

	_, err := svc.updateDescription(context.Background(), uuid.New(), llmProxyHandle, f.ouID, "edited")

	require.ErrorIs(t, err, gwerr.ErrLLMProxyNotFound, "a proxy that took the handle since is never written")
	assert.Empty(t, f.stored(t).Description)
}

func TestImportedLLMProxyUpdateCheckedRefusesAnotherProxy(t *testing.T) {
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	require.Equal(t, 1, f.run(f.item(t, "proj-a", time.Now().UTC(), nil)).Success)
	svc := &LLMProxyService{proxyRepo: f.llm}

	_, err := svc.UpdateChecked(context.Background(), uuid.New(), llmProxyHandle, f.ouID, &gwmodels.LLMProxy{Description: "edited"})

	require.ErrorIs(t, err, gwerr.ErrLLMProxyNotFound, "the handle now names a proxy other than the one checked")
	assert.Empty(t, f.stored(t).Description)
}

func TestImportedLLMProxyDeleteOfAProxyAlreadyGone(t *testing.T) {
	require.ErrorIs(t, lockLLMProxy(context.Background(), db.GetDB(), uuid.New()), gwerr.ErrLLMProxyNotFound)
}

func TestImportLLMProxyUnknownProvider(t *testing.T) {
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	it := f.item(t, "proj-a", time.Now().UTC().Add(-time.Hour), func(spec map[string]any) {
		spec["provider"] = map[string]any{"id": "nope"}
	})

	resp := f.run(it)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, `LLM provider "nope" does not exist in Agent Control Plane`, resp.Artifacts[it.DPID].Error)
}

func TestImportLLMProxyMissingProjectAndProvider(t *testing.T) {
	f := newLLMProxyFixture(t)
	noProject := f.item(t, "", time.Now().UTC(), nil)
	unknown := f.item(t, "nope", time.Now().UTC(), nil)
	f.project(t, "proj-a")
	noProvider := f.item(t, "proj-a", time.Now().UTC(), func(spec map[string]any) { delete(spec, "provider") })

	assert.Equal(t, "LlmProxy needs a project", f.run(noProject).Artifacts[noProject.DPID].Error)
	assert.Equal(t, `project "nope" does not exist in Agent Control Plane`, f.run(unknown).Artifacts[unknown.DPID].Error)
	assert.Equal(t, "LlmProxy needs a displayName, a version and a provider", f.run(noProvider).Artifacts[noProvider.DPID].Error)
}

func TestImportLLMProxyOtherProject(t *testing.T) {
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	f.project(t, "proj-b")
	at := time.Now().UTC().Add(-time.Hour)
	require.Equal(t, 1, f.run(f.item(t, "proj-a", at, nil)).Success)
	other := f.item(t, "proj-b", at.Add(time.Minute), nil)

	resp := f.run(other)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, `LLM proxy "shop-proxy" belongs to another project`, resp.Artifacts[other.DPID].Error)
}

func TestImportLLMProxySealsAuth(t *testing.T) {
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	it := f.item(t, "proj-a", time.Now().UTC().Add(-time.Hour), nil)

	require.Equal(t, 1, f.run(it).Success)

	p := f.stored(t)
	auth := p.Configuration.UpstreamAuth
	require.NotNil(t, auth)
	assert.Nil(t, auth.Value, "the row holds a secret reference")
	require.NotNil(t, auth.SecretRef)
	assert.Equal(t, gwsecret.LLMProxy(p.UUID), *auth.SecretRef)
	assert.Equal(t, proxyPrimary, f.secret(t, p.UUID))
	var raw string
	require.NoError(t, db.GetDB().Table(gwmodels.LLMProxy{}.TableName()).Where("id = ?", p.UUID).Pluck("configuration", &raw).Error)
	assert.NotContains(t, raw, proxyPrimary)
	content := f.content(t, p.UUID)
	assert.NotContains(t, content, proxyPrimary)
	assert.NotContains(t, content, proxySecondary, "no other provider's credential is recorded")
	assert.Contains(t, content, gwsecret.LLMProxy(p.UUID))
	assert.Contains(t, content, `"header":"x-key"`, "the rest of the pushed configuration is kept")
	assert.Contains(t, content, "claude", "the additional provider is kept without its credential")
}

func TestImportLLMProxyCanonicalProvidersShape(t *testing.T) {
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	it := f.item(t, "proj-a", time.Now().UTC().Add(-time.Hour), func(spec map[string]any) {
		delete(spec, "provider")
		delete(spec, "additionalProviders")
		spec["providers"] = []any{
			map[string]any{
				"id": "anthropic", "alias": "claude", "isPrimary": false,
				"auth": map[string]any{"type": "api-key", "header": "x-api-key", "value": proxySecondary},
			},
			map[string]any{
				"id": "openai", "isPrimary": true,
				"auth": map[string]any{"type": "api-key", "header": "x-key", "value": proxyPrimary},
			},
		}
	})

	resp := f.run(it)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	p := f.stored(t)
	assert.Equal(t, f.providerID, p.ProviderUUID, "the primary entry's provider")
	require.NotNil(t, p.Configuration.UpstreamAuth)
	assert.Nil(t, p.Configuration.UpstreamAuth.Value)
	assert.Equal(t, gwsecret.LLMProxy(p.UUID), *p.Configuration.UpstreamAuth.SecretRef)
	assert.Equal(t, proxyPrimary, f.secret(t, p.UUID))
	content := f.content(t, p.UUID)
	assert.NotContains(t, content, proxyPrimary)
	assert.NotContains(t, content, proxySecondary)
	assert.Contains(t, content, gwsecret.LLMProxy(p.UUID))
	assert.Contains(t, content, `"alias":"claude"`)
}

func TestImportLLMProxyUndeployed(t *testing.T) {
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	at := time.Now().UTC().Add(-time.Hour)
	require.Equal(t, 1, f.run(f.item(t, "proj-a", at, nil)).Success)
	p := f.stored(t)
	gone := f.item(t, "proj-a", at, nil)
	gone.Status = ImportStatusUndeployed
	gone.UpdatedAt = at.Add(time.Minute)

	resp := f.run(gone)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, p.UUID.String(), resp.Artifacts[gone.DPID].ID)
	placed, ok := f.placed(t, f.gateway, p.UUID)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, placed.Status)
	assert.NotNil(t, f.stored(t), "the proxy stays")
}

func TestImportLLMProxyNameHeldByAnotherKindIsFine(t *testing.T) {
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	require.NoError(t, db.GetDB().Create(&gwmodels.Artifact{
		UUID: uuid.New(), Handle: "some-mcp", Name: "Shop", Version: "v1.0", Kind: gwmodels.KindMCPProxy, OUID: f.ouID,
	}).Error)

	resp := f.run(f.item(t, "proj-a", time.Now().UTC().Add(-time.Hour), nil))

	require.Equal(t, 1, resp.Success, "%+v", resp)
}

func TestImportLLMProxyNameHeldByAnotherLLMProxy(t *testing.T) {
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	require.NoError(t, db.GetDB().Create(&gwmodels.Artifact{
		UUID: uuid.New(), Handle: "other", Name: "Shop", Version: "v1.0", Kind: gwmodels.KindLLMProxy, OUID: f.ouID,
	}).Error)
	it := f.item(t, "proj-a", time.Now().UTC().Add(-time.Hour), nil)

	resp := f.run(it)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, `an LLM proxy named "Shop" version "v1.0" already exists in Agent Control Plane`, resp.Artifacts[it.DPID].Error)
}

func TestImportLLMProxyUserTwin(t *testing.T) {
	f := newLLMProxyFixture(t)
	projectID := f.project(t, "proj-a")
	require.NoError(t, f.llm.Create(context.Background(), &gwmodels.LLMProxy{
		ProjectUUID: projectID, ProviderUUID: f.providerID, CreatedBy: "someone",
		Configuration: gwmodels.LLMProxyConfig{Name: "Mine", Version: "v1"},
	}, llmProxyHandle, "Mine", "v1", f.ouID))
	it := f.item(t, "proj-a", time.Now().UTC().Add(-time.Hour), nil)

	resp := f.run(it)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, `an artifact named "shop-proxy" was created in Agent Control Plane; rename the gateway's artifact to import it`,
		resp.Artifacts[it.DPID].Error)
}

// A newer push rewrites what the gateway runs; the description and OpenAPI are the Agent Control Plane's, and an
// older push leaves the proxy alone.
func TestImportLLMProxyNewerPushKeepsDescription(t *testing.T) {
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	require.Equal(t, 1, f.run(f.item(t, "proj-a", at, nil)).Success)
	p := f.stored(t)
	require.NoError(t, db.GetDB().Model(&gwmodels.LLMProxy{}).Where("id = ?", p.UUID).UpdateColumns(map[string]any{
		"description": "Edited", "openapi_spec": "openapi: 3.0.0",
	}).Error)
	newer := f.item(t, "proj-a", at.Add(time.Minute), func(spec map[string]any) {
		spec["context"] = "/shop2"
		spec["provider"] = map[string]any{"id": "anthropic", "auth": map[string]any{"type": "api-key", "value": "sk-rotated"}}
	})

	resp := f.run(newer)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	updated := f.stored(t)
	assert.Equal(t, p.UUID, updated.UUID)
	assert.Equal(t, "Edited", updated.Description)
	assert.Equal(t, "openapi: 3.0.0", updated.OpenAPISpec)
	assert.Equal(t, f.otherID, updated.ProviderUUID)
	assert.Equal(t, "/shop2", *updated.Configuration.Context)
	assert.Equal(t, "sk-rotated", f.secret(t, p.UUID))
	placed, _ := f.placed(t, f.gateway, p.UUID)
	assert.Equal(t, at.Add(time.Minute).UnixMicro(), placed.Revision)

	older := f.item(t, "proj-a", at.Add(-time.Hour), func(spec map[string]any) { spec["context"] = "/old" })
	require.Equal(t, 1, f.run(older).Success)
	assert.Equal(t, "/shop2", *f.stored(t).Configuration.Context, "an older push leaves the proxy alone")
}

func TestImportLLMProxyUnchangedOpensNoTransaction(t *testing.T) {
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	it := f.item(t, "proj-a", time.Now().UTC().Add(-time.Hour), nil)
	id := f.run(it).Artifacts[it.DPID].ID
	require.NotEmpty(t, id)

	resp := f.run(it)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, id, resp.Artifacts[it.DPID].ID)
}

func (f *llmProxyFixture) artifactRow(t *testing.T, id uuid.UUID) gwmodels.Artifact {
	t.Helper()
	var a gwmodels.Artifact
	require.NoError(t, db.GetDB().Where("id = ?", id).Take(&a).Error)
	return a
}

func TestImportLLMProxyRenameFollowsPush(t *testing.T) {
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	require.Equal(t, 1, f.run(f.item(t, "proj-a", at, nil)).Success)
	p := f.stored(t)

	resp := f.run(f.item(t, "proj-a", at.Add(time.Minute), func(spec map[string]any) {
		spec["displayName"], spec["version"] = "Shop Two", "v2.0"
	}))

	require.Equal(t, 1, resp.Success, "%+v", resp)
	a := f.artifactRow(t, p.UUID)
	assert.Equal(t, "Shop Two", a.Name)
	assert.Equal(t, "v2.0", a.Version)
	updated := f.stored(t)
	assert.Equal(t, "Shop Two", updated.Configuration.Name)
	assert.Equal(t, "v2.0", updated.Configuration.Version)
}

func TestImportLLMProxyRenameOntoTakenNameRefused(t *testing.T) {
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	require.Equal(t, 1, f.run(f.item(t, "proj-a", at, nil)).Success)
	p := f.stored(t)
	require.NoError(t, db.GetDB().Create(&gwmodels.Artifact{
		UUID: uuid.New(), Handle: "other", Name: "Shop Two", Version: "v2.0", Kind: gwmodels.KindLLMProxy, OUID: f.ouID,
	}).Error)
	it := f.item(t, "proj-a", at.Add(time.Minute), func(spec map[string]any) {
		spec["displayName"], spec["version"] = "Shop Two", "v2.0"
	})

	resp := f.run(it)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, `an LLM proxy named "Shop Two" version "v2.0" already exists in Agent Control Plane`, resp.Artifacts[it.DPID].Error)
	a := f.artifactRow(t, p.UUID)
	assert.Equal(t, "Shop", a.Name)
	assert.Equal(t, "Shop", f.stored(t).Configuration.Name)
}

func (f *llmProxyFixture) mcpRename(t *testing.T, project string, at time.Time, name, version string) ImportArtifactRequest {
	t.Helper()
	it := f.mcpImportFixture.item(t, "deepwiki", project, at)
	it.Configuration = mcpPush(t, "deepwiki", project, func(spec map[string]any) {
		spec["displayName"], spec["version"] = name, version
	})
	return it
}

func TestImportMCPRenameFollowsPush(t *testing.T) {
	for name, project := range map[string]string{"org": "", "project": "proj-a"} {
		t.Run(name, func(t *testing.T) {
			f := newLLMProxyFixture(t)
			f.project(t, "proj-a")
			at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
			require.Equal(t, 1, f.run(f.mcpRename(t, project, at, "DeepWiki", "v1.0")).Success)
			p := f.proxy(t, "deepwiki")

			resp := f.run(f.mcpRename(t, project, at.Add(time.Minute), "Wiki Two", "v2.0"))

			require.Equal(t, 1, resp.Success, "%+v", resp)
			a := f.artifactRow(t, p.UUID)
			updated := f.proxy(t, "deepwiki")
			assert.Equal(t, "Wiki Two", updated.Configuration.Name)
			assert.Equal(t, "v2.0", a.Version)
			assert.Equal(t, "v2.0", updated.Configuration.Version)
			if project == "" {
				assert.Equal(t, "Wiki Two", a.Name)
			} else {
				assert.Equal(t, "deepwiki", a.Name, "a project proxy's artifact name is its handle")
			}
		})
	}
}

func TestImportMCPRenameOntoTakenNameRefused(t *testing.T) {
	f := newLLMProxyFixture(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	require.Equal(t, 1, f.run(f.mcpRename(t, "", at, "DeepWiki", "v1.0")).Success)
	p := f.proxy(t, "deepwiki")
	require.NoError(t, db.GetDB().Create(&gwmodels.Artifact{
		UUID: uuid.New(), Handle: "other", Name: "Wiki Two", Version: "v2.0", Kind: gwmodels.KindMCPProxy, OUID: f.ouID,
	}).Error)
	it := f.mcpRename(t, "", at.Add(time.Minute), "Wiki Two", "v2.0")

	resp := f.run(it)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, `an MCP proxy named "Wiki Two" version "v2.0" already exists in Agent Control Plane`, resp.Artifacts[it.DPID].Error)
	a := f.artifactRow(t, p.UUID)
	assert.Equal(t, "DeepWiki", a.Name)
	assert.Equal(t, "v1.0", a.Version)
}

func TestImportLLMProxyPushOlderThanRemovalChangesNothing(t *testing.T) {
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	at := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Microsecond)
	require.Equal(t, 1, f.run(f.item(t, "proj-a", at, nil)).Success)
	gone := f.item(t, "proj-a", at, nil)
	gone.Status = ImportStatusUndeployed
	gone.UpdatedAt = at.Add(2 * time.Hour)
	require.Equal(t, 1, f.run(gone).Success)
	before := f.stored(t)

	late := f.item(t, "proj-a", at.Add(time.Hour), func(spec map[string]any) { spec["context"] = "/late" })
	resp := f.run(late)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, before.UUID.String(), resp.Artifacts[late.DPID].ID)
	assert.Equal(t, before.Configuration.Context, f.stored(t).Configuration.Context, "the proxy's settings stay")
	placed, ok := f.placed(t, f.gateway, before.UUID)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, placed.Status)

	again := f.item(t, "proj-a", at.Add(150*time.Minute), func(spec map[string]any) { spec["context"] = "/again" })
	require.Equal(t, 1, f.run(again).Success)
	assert.Equal(t, "/again", *f.stored(t).Configuration.Context)
	placed, ok = f.placed(t, f.gateway, before.UUID)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, placed.Status)
}

// holdRemoval records the gateway's removal of artifact at, in a transaction left open for the test to commit.
func holdRemoval(t *testing.T, ouID string, gw *gwmodels.Gateway, artifact uuid.UUID, at time.Time) *gorm.DB {
	t.Helper()
	gdb := db.GetDB()
	tx := gdb.Begin()
	require.NoError(t, tx.Error)
	t.Cleanup(func() { tx.Rollback() })
	p := gwmodels.Placement{ArtifactRef: gwmodels.ArtifactRef{OUID: ouID, ArtifactUUID: artifact}, GatewayUUID: gw.UUID}
	recorded, err := gwrepo.NewDeploymentRepo(gdb).RecordImportRemoved(context.Background(), tx, p, at)
	require.NoError(t, err)
	require.True(t, recorded)
	return tx
}

// runWhileHeld runs the push, waits until it waits for held, then commits held and returns the push's response.
func runWhileHeld(t *testing.T, run func() ImportArtifactsResponse, held *gorm.DB) ImportArtifactsResponse {
	t.Helper()
	done := make(chan ImportArtifactsResponse, 1)
	go func() { done <- run() }()
	waitUntilBlockedBy(t, held)
	require.NoError(t, held.Commit().Error)
	return <-done
}

// A push older than a removal still being recorded waits for it, then changes nothing.
func TestImportLLMProxyPushWaitsForARemovalInProgress(t *testing.T) {
	if db.GetDB().Name() != "postgres" {
		t.Skip("needs row locks: SQLite runs one writer at a time")
	}
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	at := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Microsecond)
	require.Equal(t, 1, f.run(f.item(t, "proj-a", at, nil)).Success)
	before := f.stored(t)
	removal := holdRemoval(t, f.ouID, f.gateway, before.UUID, at.Add(2*time.Hour))

	late := f.item(t, "proj-a", at.Add(time.Hour), func(spec map[string]any) { spec["context"] = "/late" })
	resp := runWhileHeld(t, func() ImportArtifactsResponse { return f.run(late) }, removal)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, before.UUID.String(), resp.Artifacts[late.DPID].ID)
	assert.Equal(t, before.Configuration.Context, f.stored(t).Configuration.Context, "the proxy's settings stay")
	placed, ok := f.placed(t, f.gateway, before.UUID)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, placed.Status)
}

func TestProviderKeySyncLeavesImportedProxiesAlone(t *testing.T) {
	f := newLLMProxyFixture(t)
	f.project(t, "proj-a")
	require.Equal(t, 1, f.run(f.item(t, "proj-a", time.Now().UTC().Add(-time.Hour), nil)).Success)
	before := f.stored(t)
	gdb := db.GetDB()
	guard := NewImportGuard(gdb, f.imports, gwrepo.NewDeploymentRepo(gdb), f.managed)
	providers := f.svc.providers
	proxySvc := NewLLMProxyService(f.llm, providers).WithImportGuard(guard)
	providerSvc := NewLLMProviderService(gdb, providers, f.llm, nil, nil, nil, nil, nil, nil)

	err := providerSvc.SyncDependentProxyAuthHeaders(context.Background(), &gwmodels.LLMProvider{UUID: f.providerID},
		f.ouID, proxySvc, &LLMProxyDeploymentService{})

	require.NoError(t, err)
	after := f.stored(t)
	assert.Equal(t, before.Configuration.UpstreamAuth, after.Configuration.UpstreamAuth)
	assert.Equal(t, before.Configuration.Security, after.Configuration.Security)
}
