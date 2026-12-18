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
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

const templateCoreKind = "llm_provider_template/v1"

type templateFixture struct {
	svc     *ArtifactImportService
	managed *gwtest.FakeManaged
	imports gwrepo.GatewayImportRepository
	configs gwrepo.LLMProviderTemplateConfigRepository
	ouID    string
	gateway *gwmodels.Gateway
	// byID is every gateway the fixture's organization has, by id.
	byID map[string]*gwmodels.Gateway
}

func newTemplateFixture(t *testing.T) *templateFixture {
	t.Helper()
	gdb := db.GetDB()
	f := &templateFixture{ouID: dbtest.Org(t, gdb)}
	f.gateway = gwtest.Gateway(t, gdb, f.ouID, gwmodels.GatewayRoleEgress)
	f.byID = map[string]*gwmodels.Gateway{f.gateway.UUID.String(): f.gateway}
	f.managed = &gwtest.FakeManaged{DB: gdb}
	f.imports = gwrepo.NewGatewayImportRepo(gdb)
	f.configs = gwrepo.NewLLMProviderTemplateConfigRepo(gdb)
	gateways := NewPlatformGatewayService(&gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(id string) (*gwmodels.Gateway, error) { return f.byID[id], nil },
		GetEnvironmentMappingsByGatewayIDFunc: func(string) ([]gwmodels.GatewayEnvironmentMapping, error) {
			return []gwmodels.GatewayEnvironmentMapping{}, nil
		},
	})
	f.svc = NewArtifactImportService(gdb, f.managed, gwrepo.NewDeploymentRepo(gdb), f.imports, f.configs,
		gwrepo.NewLLMProviderRepo(gdb, &gwtest.Core{}), gwrepo.NewLLMProxyRepo(gdb, nil), gwrepo.NewBudgetRepository(gdb, nil),
		gateways, nil, nil, nil, discardLogger())
	return f
}

func templateConfig(handle, displayName string) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{
		"kind": kindLLMProviderTemplate, "metadata": map[string]any{"name": handle},
		"spec": map[string]any{
			"displayName": displayName,
			"metadata": map[string]any{
				"endpointUrl": "https://llm.example.com", "logoUrl": "https://llm.example.com/logo.png",
				"openapiSpecUrl": "https://llm.example.com/openapi.yaml",
				"auth":           map[string]any{"type": "api-key", "header": "x-key", "valuePrefix": "Bearer "},
			},
			"promptTokens": map[string]any{"location": "payload", "identifier": "$.usage.in"},
			"totalTokens":  map[string]any{"location": "header", "identifier": "x-total"},
		},
	})
	return raw
}

func (f *templateFixture) item(handle string, at time.Time) ImportArtifactRequest {
	return ImportArtifactRequest{
		DPID: uuid.NewString(), Configuration: templateConfig(handle, "Custom"), Status: ImportStatusDeployed,
		CreatedAt: at, UpdatedAt: at,
	}
}

func (f *templateFixture) run(items ...ImportArtifactRequest) ImportArtifactsResponse {
	return f.svc.Import(context.Background(), f.ouID, f.gateway.UUID.String(), items)
}

func (f *templateFixture) claim(t *testing.T, handle string) *gwmodels.ImportClaim {
	t.Helper()
	c, err := f.imports.Claim(context.Background(), nil, f.ouID, gwmodels.CoreKindTemplate, handle)
	require.NoError(t, err)
	return c
}

func TestImportTemplateCreatesManagedRow(t *testing.T) {
	f := newTemplateFixture(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	it := f.item("custom", at)

	resp := f.run(it)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	require.Len(t, f.managed.Applied, 1)
	applied := f.managed.Applied[0]
	assert.Equal(t, templateCoreKind, applied.Kind)
	assert.Equal(t, at.UnixMicro(), applied.Revision)
	assert.Equal(t, f.gateway.Name, applied.SourceLabel)
	assert.Equal(t, managedv1.Template{
		Handle: "custom", DisplayName: "Custom", EndpointURL: "https://llm.example.com", AuthType: "api-key",
		AuthHeader: "x-key", AuthValuePrefix: "Bearer ", LogoURL: "https://llm.example.com/logo.png",
		OpenAPISpecURL: "https://llm.example.com/openapi.yaml",
	}, applied.Spec)
	assert.Equal(t, applied.Result.ID, resp.Artifacts[it.DPID].ID)
	claim := f.claim(t, "custom")
	require.NotNil(t, claim)
	assert.Equal(t, applied.Result.ID, claim.CoreID)
	assert.False(t, claim.Detached)
	cfg, err := f.configs.Get(f.ouID, "custom")
	require.NoError(t, err)
	assert.Equal(t, "$.usage.in", cfg.PromptTokens.Identifier)
	assert.Equal(t, "x-total", cfg.TotalTokens.Identifier)
}

func TestImportTemplateBuiltinAccepted(t *testing.T) {
	f := newTemplateFixture(t)
	f.managed.Clash = map[string]*modkit.ClashError{"llm_provider_template/openai": {Owner: "builtin"}}
	it := f.item("openai", time.Now().UTC())

	resp := f.run(it)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Empty(t, resp.Artifacts[it.DPID].ID)
	assert.Nil(t, f.claim(t, "openai"))
	cfg, err := f.configs.Get(f.ouID, "openai")
	require.NoError(t, err)
	assert.Equal(t, gwmodels.TokenExtraction{}, cfg, "no module write")
}

func TestImportTemplateUserTwinRefused(t *testing.T) {
	f := newTemplateFixture(t)
	f.managed.Clash = map[string]*modkit.ClashError{"llm_provider_template/custom": {ID: "user-id", Owner: "user"}}
	it := f.item("custom", time.Now().UTC())

	resp := f.run(it)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, `a template named "custom" was created in Agent Control Plane; rename the gateway's template to import it`,
		resp.Artifacts[it.DPID].Error)
	refused, err := f.imports.TemplateRefused(context.Background(), nil, f.ouID, f.gateway.UUID, "custom")
	require.NoError(t, err)
	assert.True(t, refused, "the refusal commits although the item failed")
	assert.Nil(t, f.claim(t, "custom"))
}

func TestImportTemplateDetached(t *testing.T) {
	f := newTemplateFixture(t)
	userID := uuid.NewString()
	require.NoError(t, f.imports.PutClaim(context.Background(), nil, gwmodels.ImportClaim{
		OUID: f.ouID, Kind: gwmodels.CoreKindTemplate, Handle: "custom", CoreID: userID,
	}))
	f.managed.Clash = map[string]*modkit.ClashError{"llm_provider_template/custom": {ID: userID, Owner: "user"}}
	it := f.item("custom", time.Now().UTC())

	resp := f.run(it)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, msgDetached, resp.Artifacts[it.DPID].Error)
	claim := f.claim(t, "custom")
	require.NotNil(t, claim)
	assert.Equal(t, userID, claim.CoreID)
	assert.True(t, claim.Detached, "the detach commits although the item failed")
}

func TestImportTemplateOtherModule(t *testing.T) {
	f := newTemplateFixture(t)
	f.managed.Clash = map[string]*modkit.ClashError{"llm_provider_template/custom": {ID: "x", Owner: "module:other"}}
	it := f.item("custom", time.Now().UTC())

	resp := f.run(it)

	assert.Equal(t, `an artifact named "custom" is managed by other in Agent Control Plane`, resp.Artifacts[it.DPID].Error)
}

func TestImportTemplateCoreRefusal(t *testing.T) {
	f := newTemplateFixture(t)
	f.managed.Refuse = map[string]error{
		"llm_provider_template/custom": httpx.NewValidationError("Invalid LLM provider template", "spec.displayName is required"),
	}
	it := f.item("custom", time.Now().UTC())

	resp := f.run(it)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, "Invalid LLM provider template: spec.displayName is required", resp.Artifacts[it.DPID].Error)
}

func TestImportTemplateAcceptedClearsRefusal(t *testing.T) {
	f := newTemplateFixture(t)
	ctx := context.Background()
	require.NoError(t, f.imports.RefuseTemplate(ctx, nil, f.ouID, f.gateway.UUID, "custom"))

	resp := f.run(f.item("custom", time.Now().UTC()))

	require.Equal(t, 1, resp.Success, "%+v", resp)
	refused, err := f.imports.TemplateRefused(ctx, nil, f.ouID, f.gateway.UUID, "custom")
	require.NoError(t, err)
	assert.False(t, refused)
}

func TestImportTemplateStaleKeepsTokenConfig(t *testing.T) {
	f := newTemplateFixture(t)
	at := time.Now().UTC().Add(-time.Hour)
	require.Equal(t, 1, f.run(f.item("custom", at)).Success)

	older := f.item("custom", at.Add(-time.Hour))
	older.Configuration = json.RawMessage(strings.ReplaceAll(string(templateConfig("custom", "Older")), "x-total", "x-other"))
	require.Equal(t, 1, f.run(older).Success)

	require.Len(t, f.managed.Applied, 2)
	assert.Equal(t, modkit.OutcomeStale, f.managed.Applied[1].Result.Outcome)
	assert.NotNil(t, f.claim(t, "custom"))
	cfg, err := f.configs.Get(f.ouID, "custom")
	require.NoError(t, err)
	assert.Equal(t, "x-total", cfg.TotalTokens.Identifier, "the stale push changes nothing")
}

func TestImportSkipsUnchangedItems(t *testing.T) {
	f := newTemplateFixture(t)
	items := []ImportArtifactRequest{f.item("one", time.Now().UTC()), f.item("two", time.Now().UTC())}

	first := f.run(items...)
	require.Equal(t, 2, first.Success, "%+v", first)
	calls := f.managed.DoCalls

	second := f.run(items...)

	assert.Equal(t, 2, second.Success, "%+v", second)
	assert.Equal(t, calls, f.managed.DoCalls, "an unchanged item opens no unit")
	for _, it := range items {
		assert.Equal(t, first.Artifacts[it.DPID].ID, second.Artifacts[it.DPID].ID)
	}
}

func TestImportTemplateRemoveSucceeds(t *testing.T) {
	f := newTemplateFixture(t)
	it := f.item("custom", time.Now().UTC())
	it.Status = ImportStatusUndeployed

	resp := f.run(it)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Empty(t, resp.Artifacts[it.DPID].ID)
	assert.Zero(t, f.managed.DoCalls)
}
