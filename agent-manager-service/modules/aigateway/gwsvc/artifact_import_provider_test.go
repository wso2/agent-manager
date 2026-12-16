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
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

const providerCoreKind = "llm_provider/v1"

func providerPush(t *testing.T, contextPath, template string) json.RawMessage {
	t.Helper()
	spec := pushedProviderSpec()
	spec["context"] = contextPath
	spec["template"] = template
	return pushedProviderConfig(t, spec)
}

func (f *templateFixture) providerItem(t *testing.T, contextPath string, at time.Time) ImportArtifactRequest {
	t.Helper()
	return ImportArtifactRequest{
		DPID: uuid.NewString(), Configuration: providerPush(t, contextPath, "openai"), Status: ImportStatusDeployed,
		CreatedAt: at, UpdatedAt: at, DeployedAt: &at,
	}
}

func (f *templateFixture) otherGateway(t *testing.T) *gwmodels.Gateway {
	t.Helper()
	gw := gwtest.Gateway(t, db.GetDB(), f.ouID, gwmodels.GatewayRoleEgress)
	f.byID[gw.UUID.String()] = gw
	return gw
}

func (f *templateFixture) runOn(gw *gwmodels.Gateway, items ...ImportArtifactRequest) ImportArtifactsResponse {
	return f.svc.Import(context.Background(), f.ouID, gw.UUID.String(), items)
}

func (f *templateFixture) providerClaim(t *testing.T) *gwmodels.ImportClaim {
	t.Helper()
	c, err := f.imports.Claim(context.Background(), nil, f.ouID, gwmodels.CoreKindProvider, "openai")
	require.NoError(t, err)
	return c
}

func (f *templateFixture) placement(t *testing.T, gw *gwmodels.Gateway, id string) (gwmodels.ImportPlacement, bool) {
	t.Helper()
	placed, err := gwrepo.NewDeploymentRepo(db.GetDB()).ImportPlacements(context.Background(), f.ouID, gw.UUID)
	require.NoError(t, err)
	p, ok := placed[uuid.MustParse(id)]
	return p, ok
}

// gatewayContext is the context of the provider's gateway config row, or "" when it has none.
func (f *templateFixture) gatewayContext(t *testing.T, id string) string {
	t.Helper()
	var rows []gwmodels.LLMProviderGateway
	require.NoError(t, db.GetDB().Where("provider_id = ?", id).Find(&rows).Error)
	if len(rows) == 0 || rows[0].Context == nil {
		return ""
	}
	return *rows[0].Context
}

func TestImportProviderAppliesCoreSpec(t *testing.T) {
	f := newTemplateFixture(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	it := f.providerItem(t, "/openai", at)
	deployedAt := at
	it.CreatedAt, it.UpdatedAt = at.Add(-2*time.Hour), at.Add(-time.Hour)
	it.DeployedAt = &deployedAt

	resp := f.run(it)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	require.Len(t, f.managed.Applied, 1)
	applied := f.managed.Applied[0]
	assert.Equal(t, providerCoreKind, applied.Kind)
	assert.Equal(t, at.UnixMicro(), applied.Revision)
	assert.Equal(t, f.gateway.Name, applied.SourceLabel)
	spec, ok := applied.Spec.(managedv1.Provider)
	require.True(t, ok)
	assert.Equal(t, "openai", spec.Handle)
	assert.Equal(t, "OpenAI on GW", spec.DisplayName)
	assert.Equal(t, "openai", spec.Template)
	assert.Equal(t, "https://api.openai.com/v1", spec.Main.URL)
	assert.Equal(t, applied.Result.ID, resp.Artifacts[it.DPID].ID)
}

func TestImportProviderWritesGatewayConfigMarkAndPlacement(t *testing.T) {
	f := newTemplateFixture(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	it := f.providerItem(t, "/openai", at)

	resp := f.run(it)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	id := resp.Artifacts[it.DPID].ID
	assert.Equal(t, "/openai", f.gatewayContext(t, id))
	var cfg gwmodels.LLMProviderGateway
	require.NoError(t, db.GetDB().Where("provider_id = ?", id).Take(&cfg).Error)
	require.NotNil(t, cfg.VHost)
	assert.Equal(t, "llm.example.com", *cfg.VHost)
	require.NotNil(t, cfg.Security)
	assert.Equal(t, "X-API-Key", cfg.Security.APIKey.Key)
	for _, policy := range cfg.Policies {
		assert.NotEqual(t, apiKeyAuthPolicyName, policy.Name, "the policy became security")
	}

	mark, err := f.imports.Mark(context.Background(), nil, f.ouID, uuid.MustParse(id))
	require.NoError(t, err)
	require.NotNil(t, mark)
	require.NotNil(t, mark.CoreID)
	assert.Equal(t, id, *mark.CoreID)
	assert.Equal(t, gwmodels.CoreKindProvider, *mark.CoreKind)
	assert.Equal(t, f.gateway.Name, mark.SourceLabel)
	assert.Equal(t, id, f.providerClaim(t).CoreID)

	placed, ok := f.placement(t, f.gateway, id)
	require.True(t, ok)
	assert.Equal(t, at.UnixMicro(), placed.Revision)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, placed.Status)
	var deployment gwmodels.Deployment
	require.NoError(t, db.GetDB().Where("artifact_id = ? AND name = ?", id, gwrepo.ImportedDeploymentName).
		Take(&deployment).Error)
	require.NotEmpty(t, deployment.Content)
	assert.NotContains(t, string(deployment.Content), "OPENAI_KEY", "the content holds no auth value")
	assert.Contains(t, string(deployment.Content), "Authorization")
	assert.Contains(t, string(deployment.Content), apiKeyAuthPolicyName, "the placement holds what the gateway runs")
}

func TestImportSameProviderFromTwoGateways(t *testing.T) {
	f := newTemplateFixture(t)
	gw2 := f.otherGateway(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	first := f.providerItem(t, "/gw1", base.Add(200*time.Microsecond))
	id := f.run(first).Artifacts[first.DPID].ID
	require.NotEmpty(t, id)

	stale := f.providerItem(t, "/gw2", base.Add(100*time.Microsecond))
	resp := f.runOn(gw2, stale)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, id, resp.Artifacts[stale.DPID].ID, "one core row")
	assert.Equal(t, "/gw1", f.gatewayContext(t, id), "an older revision leaves the config alone")
	p1, ok := f.placement(t, f.gateway, id)
	require.True(t, ok)
	assert.Equal(t, base.Add(200*time.Microsecond).UnixMicro(), p1.Revision)
	p2, ok := f.placement(t, gw2, id)
	require.True(t, ok, "the second gateway is placed")
	assert.Equal(t, base.Add(100*time.Microsecond).UnixMicro(), p2.Revision)
	mark, err := f.imports.Mark(context.Background(), nil, f.ouID, uuid.MustParse(id))
	require.NoError(t, err)
	require.NotNil(t, mark)
	assert.Equal(t, f.gateway.Name, mark.SourceLabel, "a stale push leaves the label")

	newer := f.providerItem(t, "/gw2", base.Add(300*time.Microsecond))
	resp = f.runOn(gw2, newer)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, id, resp.Artifacts[newer.DPID].ID)
	assert.Equal(t, "/gw2", f.gatewayContext(t, id), "a newer revision takes the config")
	mark, err = f.imports.Mark(context.Background(), nil, f.ouID, uuid.MustParse(id))
	require.NoError(t, err)
	require.NotNil(t, mark)
	assert.Equal(t, gw2.Name, mark.SourceLabel)
}

func TestImportProviderUndeployedRemovesPlacementOnly(t *testing.T) {
	f := newTemplateFixture(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	it := f.providerItem(t, "/openai", at)
	id := f.run(it).Artifacts[it.DPID].ID
	require.NotEmpty(t, id)
	applied := len(f.managed.Applied)
	gone := f.providerItem(t, "/openai", at)
	gone.Status = ImportStatusUndeployed
	gone.UpdatedAt = at.Add(time.Minute)

	resp := f.run(gone)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, id, resp.Artifacts[gone.DPID].ID)
	placed, ok := f.placement(t, f.gateway, id)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, placed.Status)
	assert.Len(t, f.managed.Applied, applied, "no core write")
	rows, err := f.managed.List(context.Background(), providerCoreKind)
	require.NoError(t, err)
	assert.Len(t, rows, 1, "the managed row stays")
}

func TestImportProviderPushOlderThanRemovalChangesNothing(t *testing.T) {
	f := newTemplateFixture(t)
	t1 := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Microsecond)
	it := f.providerItem(t, "/openai", t1)
	id := f.run(it).Artifacts[it.DPID].ID
	require.NotEmpty(t, id)
	gone := f.providerItem(t, "/openai", t1)
	gone.Status = ImportStatusUndeployed
	gone.UpdatedAt = t1.Add(2 * time.Hour)
	require.Equal(t, 1, f.run(gone).Success)
	applied := len(f.managed.Applied)

	late := f.providerItem(t, "/late", t1.Add(time.Hour))
	resp := f.run(late)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, id, resp.Artifacts[late.DPID].ID)
	assert.Len(t, f.managed.Applied, applied, "a push older than the removal leaves the core row alone")
	placed, ok := f.placement(t, f.gateway, id)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, placed.Status)

	again := f.providerItem(t, "/again", t1.Add(150*time.Minute))
	require.Equal(t, 1, f.run(again).Success)
	assert.Len(t, f.managed.Applied, applied+1, "a push after the removal applies")
	placed, ok = f.placement(t, f.gateway, id)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, placed.Status)
}

// waitUntilBlockedBy waits until a statement of another connection waits for a lock held by holder's transaction.
func waitUntilBlockedBy(t *testing.T, holder *gorm.DB) {
	t.Helper()
	var pid int
	require.NoError(t, holder.Raw("SELECT pg_backend_pid()").Scan(&pid).Error)
	require.Eventually(t, func() bool {
		var waiting int
		err := db.GetDB().Raw("SELECT COUNT(*) FROM pg_stat_activity WHERE ? = ANY(pg_blocking_pids(pid))", pid).
			Scan(&waiting).Error
		return err == nil && waiting > 0
	}, 10*time.Second, 20*time.Millisecond, "nothing waited for the held transaction")
}

// A push older than a removal still being recorded waits for it, then changes nothing.
func TestImportProviderPushWaitsForARemovalInProgress(t *testing.T) {
	gdb := db.GetDB()
	if gdb.Name() != "postgres" {
		t.Skip("needs row locks: SQLite runs one writer at a time")
	}
	f := newTemplateFixture(t)
	t1 := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Microsecond)
	it := f.providerItem(t, "/openai", t1)
	id := f.run(it).Artifacts[it.DPID].ID
	require.NotEmpty(t, id)
	applied := len(f.managed.Applied)
	removal := gdb.Begin()
	require.NoError(t, removal.Error)
	defer removal.Rollback()
	placement := gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: f.ouID, ArtifactUUID: uuid.MustParse(id), Kind: gwmodels.KindLLMProvider},
		GatewayUUID: f.gateway.UUID,
	}
	recorded, err := gwrepo.NewDeploymentRepo(gdb).RecordImportRemoved(context.Background(), removal, placement,
		t1.Add(2*time.Hour))
	require.NoError(t, err)
	require.True(t, recorded)

	late := f.providerItem(t, "/late", t1.Add(time.Hour))
	done := make(chan ImportArtifactsResponse, 1)
	go func() { done <- f.run(late) }()
	waitUntilBlockedBy(t, removal)
	require.NoError(t, removal.Commit().Error)
	resp := <-done

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, id, resp.Artifacts[late.DPID].ID)
	assert.Len(t, f.managed.Applied, applied, "the push rolled back the core row")
	assert.Equal(t, "/openai", f.gatewayContext(t, id), "and the module's rows")
	placed, ok := f.placement(t, f.gateway, id)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, placed.Status)
}

func TestImportProviderSyncsProxiesOnlyWhenItUpdates(t *testing.T) {
	f := newTemplateFixture(t)
	synced := make(chan string, 8)
	f.svc.proxySync = func(_ context.Context, providerID uuid.UUID, ouID string) {
		synced <- ouID + "/" + providerID.String()
	}
	next := func() string {
		t.Helper()
		select {
		case got := <-synced:
			return got
		case <-time.After(5 * time.Second):
			t.Fatal("the proxies over the provider were not synced")
			return ""
		}
	}
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)

	first := f.providerItem(t, "/openai", at)
	id := f.run(first).Artifacts[first.DPID].ID
	require.NotEmpty(t, id)
	assert.Empty(t, synced, "a new provider has no proxies to sync")

	require.Equal(t, 1, f.run(f.providerItem(t, "/openai", at)).Success, "the same revision again")
	require.Equal(t, 1, f.runOn(f.otherGateway(t), f.providerItem(t, "/older", at.Add(-time.Minute))).Success,
		"an older revision from another gateway")
	newer := f.providerItem(t, "/newer", at.Add(time.Minute))
	require.Equal(t, 1, f.run(newer).Success)
	assert.Equal(t, f.ouID+"/"+id, next(), "a newer revision syncs")
	assert.Empty(t, synced, "pushes that lose sync nothing")
}

func TestImportProviderRemovalTimeIsClamped(t *testing.T) {
	f := newTemplateFixture(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	it := f.providerItem(t, "/openai", now.Add(-time.Hour))
	id := f.run(it).Artifacts[it.DPID].ID
	require.NotEmpty(t, id)
	gone := f.providerItem(t, "/openai", now.Add(-time.Hour))
	gone.Status = ImportStatusUndeployed
	gone.UpdatedAt = now.Add(365 * 24 * time.Hour)

	require.Equal(t, 1, f.run(gone).Success)

	var rows []gwmodels.DeploymentStatusRecord
	require.NoError(t, db.GetDB().Where("artifact_id = ?", id).Find(&rows).Error)
	require.Len(t, rows, 1)
	assert.False(t, rows[0].PerformedAt.After(time.Now().Add(importFutureSlack)), "removal time is capped: %s", rows[0].PerformedAt)
}

func TestImportProviderUndeployedWithoutClaimSucceeds(t *testing.T) {
	f := newTemplateFixture(t)
	it := f.providerItem(t, "/openai", time.Now().UTC())
	it.Status = ImportStatusUndeployed

	resp := f.run(it)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Empty(t, resp.Artifacts[it.DPID].ID)
	assert.Zero(t, f.managed.DoCalls)
}

func TestImportProviderRefusedWhenTemplateRefused(t *testing.T) {
	f := newTemplateFixture(t)
	require.NoError(t, f.imports.RefuseTemplate(context.Background(), nil, f.ouID, f.gateway.UUID, "custom"))
	it := f.providerItem(t, "/openai", time.Now().UTC())
	it.Configuration = providerPush(t, "/openai", "custom")

	resp := f.run(it)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, `template "custom" is a different template in Agent Control Plane`, resp.Artifacts[it.DPID].Error)
	assert.Zero(t, f.managed.DoCalls)
}

func TestImportProviderDetachedDropsPlacements(t *testing.T) {
	f := newTemplateFixture(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	first := f.providerItem(t, "/openai", at)
	id := f.run(first).Artifacts[first.DPID].ID
	require.NotEmpty(t, id)
	f.managed.Clash = map[string]*modkit.ClashError{"llm_provider/openai": {ID: id, Owner: "user"}}
	newer := f.providerItem(t, "/openai", at.Add(time.Minute))

	resp := f.run(newer)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, msgDetached, resp.Artifacts[newer.DPID].Error)
	mark, err := f.imports.Mark(context.Background(), nil, f.ouID, uuid.MustParse(id))
	require.NoError(t, err)
	assert.Nil(t, mark)
	_, ok := f.placement(t, f.gateway, id)
	assert.False(t, ok, "the placement is gone")
	claim := f.providerClaim(t)
	require.NotNil(t, claim)
	assert.True(t, claim.Detached)
}

func TestImportProviderUserTwin(t *testing.T) {
	f := newTemplateFixture(t)
	f.managed.Clash = map[string]*modkit.ClashError{"llm_provider/openai": {ID: "user-id", Owner: "user"}}
	it := f.providerItem(t, "/openai", time.Now().UTC())

	resp := f.run(it)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, `an artifact named "openai" was created in Agent Control Plane; rename the gateway's artifact to import it`,
		resp.Artifacts[it.DPID].Error)
	assert.Nil(t, f.providerClaim(t))
}

func TestImportProviderRepeatedInOnePushKeepsItsLastStatus(t *testing.T) {
	f := newTemplateFixture(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	it := f.providerItem(t, "/openai", at)
	id := f.run(it).Artifacts[it.DPID].ID
	require.NotEmpty(t, id)
	failed := f.providerItem(t, "/openai", at)
	failed.Status = ImportStatusFailed
	deployed := f.providerItem(t, "/openai", at)

	resp := f.run(failed, deployed)

	require.Equal(t, 2, resp.Success, "%+v", resp)
	placed, ok := f.placement(t, f.gateway, id)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, placed.Status)
}

// namedProviderItem is providerItem for the provider with the handle name.
func (f *templateFixture) namedProviderItem(t *testing.T, name, contextPath string, at time.Time) ImportArtifactRequest {
	t.Helper()
	it := f.providerItem(t, contextPath, at)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(it.Configuration, &doc))
	doc["metadata"] = map[string]any{"name": name}
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	it.Configuration = raw
	return it
}

func TestImportProviderSyncsUpdatedProvidersOneAtATime(t *testing.T) {
	f := newTemplateFixture(t)
	var running, most atomic.Int32
	synced := make(chan string, 8)
	f.svc.proxySync = func(_ context.Context, providerID uuid.UUID, _ string) {
		n := running.Add(1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		time.Sleep(20 * time.Millisecond)
		running.Add(-1)
		synced <- providerID.String()
	}
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	a, b := f.namedProviderItem(t, "openai-a", "/a", at), f.namedProviderItem(t, "openai-b", "/b", at)
	created := f.run(a, b)
	require.Equal(t, 2, created.Success, "%+v", created)

	resp := f.run(f.namedProviderItem(t, "openai-a", "/a2", at.Add(time.Minute)),
		f.namedProviderItem(t, "openai-b", "/b2", at.Add(time.Minute)))

	require.Equal(t, 2, resp.Success, "%+v", resp)
	var got []string
	for range 2 {
		select {
		case id := <-synced:
			got = append(got, id)
		case <-time.After(5 * time.Second):
			t.Fatal("the proxies over the updated providers were not synced")
		}
	}
	assert.Equal(t, []string{created.Artifacts[a.DPID].ID, created.Artifacts[b.DPID].ID}, got, "in push order")
	assert.Equal(t, int32(1), most.Load(), "one provider at a time")
}

func TestImportProviderCoreRefusal(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"invalid": {
			httpx.NewInvalidInputError("Unknown template", `no LLM provider template "openai"`),
			`Unknown template: no LLM provider template "openai"`,
		},
		"other": {errors.New("connection reset"), "import failed"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newTemplateFixture(t)
			f.managed.Refuse = map[string]error{"llm_provider/openai": tc.err}
			it := f.providerItem(t, "/openai", time.Now().UTC())

			resp := f.run(it)

			require.Equal(t, 1, resp.Failed, "%+v", resp)
			assert.Equal(t, tc.want, resp.Artifacts[it.DPID].Error)
			assert.Nil(t, f.providerClaim(t))
		})
	}
}

func TestImportProviderUnchangedOpensNoUnit(t *testing.T) {
	f := newTemplateFixture(t)
	it := f.providerItem(t, "/openai", time.Now().UTC().Add(-time.Hour))
	require.Equal(t, 1, f.run(it).Success)
	calls := f.managed.DoCalls

	resp := f.run(it)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, calls, f.managed.DoCalls)
}
