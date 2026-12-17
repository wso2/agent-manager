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
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/identityv1"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/identityv1/identitymocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"gorm.io/gorm"
)

func newIssuerRenderFixture(t *testing.T) (*mcpFixture, uuid.UUID, gwmodels.MCPProxyIssuer) {
	t.Helper()
	f := newMCPFixture(t)
	gateway := f.mapGateway(t, f.env)
	require.NoError(t, db.GetDB().Model(&gwmodels.Gateway{}).Where("id=?", gateway).Update("manifest", dbx.JSON(policyManifest("mcp-auth", "v1.4.0", "mcp-authz", "v1.3.0"))).Error)
	ep := &f.proxy.Endpoints[0]
	ep.Configuration.Security = identityEnabledSecurity()
	require.NoError(t, db.GetDB().Model(&gwmodels.MCPProxyEndpoint{}).Where("id=?", ep.UUID).Update("configuration", dbx.JSON(ep.Configuration)).Error)
	setTrustedIssuers(f, "https://idp.example")
	aud := "api://ledger"
	issuer := gwmodels.MCPProxyIssuer{OrgID: f.sync.ouID, MCPProxyUUID: f.proxy.UUID, Issuer: "https://idp.example", Audience: &aud}
	require.NoError(t, gwrepo.NewMCPProxyIssuerRepository(db.GetDB()).Create(context.Background(), &issuer))
	return f, gateway, issuer
}

func setTrustedIssuers(f *mcpFixture, issuers ...string) {
	core := f.svc.coreAPI.(*gwtest.Core)
	core.TrustedIssuers = nil
	for _, iss := range issuers {
		core.TrustedIssuers = append(core.TrustedIssuers, modkit.TrustedIssuer{Name: "okta", Issuer: iss})
	}
}

func TestIssuerTrustLossWithdrawsAndReplaysTombstone(t *testing.T) {
	ctx := context.Background()
	f, gateway, issuer := newIssuerRenderFixture(t)
	require.NoError(t, f.deploy(t))
	before := *f.mcpRow(t, gateway).DeploymentID
	ref := gwmodels.ArtifactRef{OUID: f.sync.ouID, ArtifactUUID: f.artifact, Kind: gwmodels.KindMCPMapping}
	original, err := f.sync.repo.GetPullable(ctx, f.sync.ouID, f.artifact, gateway.String())
	require.NoError(t, err)
	require.NotNil(t, original)
	assert.Contains(t, string(original.Content), mcpSystemIssuerAuthz)
	setTrustedIssuers(f) // its identity provider is deleted
	published := len(f.hub.published)
	require.NoError(t, f.svc.RedeployMCPProxy(ctx, f.proxy, f.sync.ouID))
	row := f.mcpRow(t, gateway)
	require.Nil(t, row.DeploymentID)
	require.NotNil(t, row.NextAttemptAt)
	assert.Equal(t, gwmodels.RenderWithdrawalReason, row.StatusReason)
	pulled, err := f.sync.repo.GetPullable(ctx, f.sync.ouID, f.artifact, gateway.String())
	require.NoError(t, err)
	assert.Nil(t, pulled, "revoked revision cannot be pulled")
	found := false
	for _, event := range f.hub.published[published:] {
		if event.EventType == "mcpproxy.undeployed" && event.GatewayID == gateway.String() {
			found = true
		}
	}
	assert.True(t, found, "withdrawal publishes the actual durable gateway event")
	syncRows, err := f.sync.repo.ListForGatewaySync(ctx, f.sync.ouID, gateway.String())
	require.NoError(t, err)
	tombstone := false
	for _, r := range syncRows {
		if r.ArtifactUUID == f.artifact {
			tombstone = true
			assert.Equal(t, gwmodels.GatewaySyncStateUndeployed, r.State)
			assert.Empty(t, r.DeploymentID)
		}
	}
	assert.True(t, tombstone, "offline gateways receive an explicit undeploy on reconnect")
	err = db.GetDB().Transaction(func(tx *gorm.DB) error {
		return f.svc.core.Restore(ctx, tx, gwmodels.Placement{ArtifactRef: ref, GatewayUUID: gateway}, before)
	})
	require.Error(t, err, "restore cannot revive revoked issuer trust")
	require.Nil(t, f.mcpRow(t, gateway).DeploymentID)
	setTrustedIssuers(f, issuer.Issuer)
	require.NoError(t, f.svc.RedeployMCPProxy(ctx, f.proxy, f.sync.ouID))
	recovered := f.mcpRow(t, gateway)
	require.NotNil(t, recovered.DeploymentID)
	assert.NotEqual(t, before, *recovered.DeploymentID)
	assert.Empty(t, recovered.StatusReason)
}

// Only an error in the authorization inputs withdraws: a transient read error keeps the last sent deployment live,
// a stored authorization the gateway cannot enforce (differing audiences) withdraws it.
func TestIssuerRenderFailureWithdrawsOnlyForAuthorizationInputs(t *testing.T) {
	ctx := context.Background()
	f, gateway, _ := newIssuerRenderFixture(t)
	require.NoError(t, f.deploy(t))
	before := *f.mcpRow(t, gateway).DeploymentID

	core := f.svc.coreAPI.(*gwtest.Core)
	core.ListEnvironmentsFunc = func(context.Context, string) ([]*modkit.Environment, error) {
		return []*modkit.Environment{{ID: f.env.String(), Name: "default"}}, nil
	}
	unavailable := errors.New("database unavailable")
	f.svc.kind.directory = &identitymocks.DirectoryMock{
		ListProvisionedAgentsFunc: func(context.Context, string, string) ([]identityv1.ProvisionedAgent, error) {
			return nil, unavailable
		},
	}
	_ = f.svc.RedeployMCPProxy(ctx, f.proxy, f.sync.ouID)
	row := f.mcpRow(t, gateway)
	require.NotNil(t, row.DeploymentID, "a transient read error does not withdraw")
	assert.Equal(t, before, *row.DeploymentID)
	assert.NotEqual(t, gwmodels.RenderWithdrawalReason, row.StatusReason)
	pulled, err := f.sync.repo.GetPullable(ctx, f.sync.ouID, f.artifact, gateway.String())
	require.NoError(t, err)
	require.NotNil(t, pulled)
	// The redeploy only queues this proxy's render; the render itself is where the read fails, as a retryable error.
	ref := gwmodels.ArtifactRef{OUID: f.sync.ouID, ArtifactUUID: f.artifact, Kind: gwmodels.KindMCPMapping}
	rendered, err := f.svc.kind.RenderOn(ctx, ref, gateway)
	require.ErrorIs(t, err, unavailable)
	assert.Empty(t, rendered.Content)

	f.svc.kind.directory, core.ListEnvironmentsFunc = nil, nil
	setTrustedIssuers(f, "https://idp.example", "https://second.example")
	other := "api://other"
	second := gwmodels.MCPProxyIssuer{OrgID: f.sync.ouID, MCPProxyUUID: f.proxy.UUID, Issuer: "https://second.example", Audience: &other}
	require.NoError(t, gwrepo.NewMCPProxyIssuerRepository(db.GetDB()).Create(ctx, &second))
	_ = f.svc.RedeployMCPProxy(ctx, f.proxy, f.sync.ouID)
	row = f.mcpRow(t, gateway)
	require.Nil(t, row.DeploymentID, "an authorization the gateway cannot enforce withdraws")
	assert.Equal(t, gwmodels.RenderWithdrawalReason, row.StatusReason)
}

func TestIssuerWithdrawalCannotWinAgainstNewerSave(t *testing.T) {
	ctx := context.Background()
	f, gateway, _ := newIssuerRenderFixture(t)
	require.NoError(t, f.deploy(t))
	_, err := f.sync.repo.QueueRender(ctx, nil, f.sync.ouID, f.artifact, nil, "test", gwrepo.QueueScopePlaced)
	require.NoError(t, err)
	claims, err := f.sync.repo.ClaimDueRendersOf(ctx, f.sync.ouID, f.artifact, nil, time.Now().Add(time.Second), time.Minute)
	require.NoError(t, err)
	require.Len(t, claims, 1)
	_, err = f.sync.repo.QueueRender(ctx, nil, f.sync.ouID, f.artifact, nil, "newer save", gwrepo.QueueScopePlaced)
	require.NoError(t, err)
	err = db.GetDB().Transaction(func(tx *gorm.DB) error { _, err := f.svc.kind.WithdrawOnRenderFailure(ctx, tx, claims[0]); return err })
	require.ErrorIs(t, err, gwrepo.ErrRenderSuperseded)
	assert.NotNil(t, f.mcpRow(t, gateway).DeploymentID)
}

func TestIssuerRenderingUsesActualTargetAndOAuthOnly(t *testing.T) {
	ctx := context.Background()
	f, gateway, _ := newIssuerRenderFixture(t)
	other := f.mapGateway(t, f.env) // reports no per-issuer policies
	ref := gwmodels.ArtifactRef{OUID: f.sync.ouID, ArtifactUUID: f.artifact, Kind: gwmodels.KindMCPMapping}
	good, err := f.svc.kind.RenderOn(ctx, ref, gateway)
	require.NoError(t, err)
	// Rendered by issuer URL, as agent OAuth is: the gateway trusts it through its key manager with that issuer.
	assert.Contains(t, string(good.Content), "issuers:\n                - https://idp.example\n")
	wrong, err := f.svc.kind.RenderOn(ctx, ref, other)
	require.ErrorIs(t, err, reconcile.ErrInputNotReady)
	assert.Empty(t, wrong.Content, "a target without the policies cannot render issuer rules")
	_, err = f.svc.kind.RenderOn(ctx, gwmodels.ArtifactRef{OUID: uuid.NewString(), ArtifactUUID: f.artifact}, gateway)
	require.ErrorIs(t, err, reconcile.ErrRecordGone)
	f.proxy.Endpoints[0].Configuration.Security = nil
	require.NoError(t, db.GetDB().Model(&gwmodels.MCPProxyEndpoint{}).Where("id=?", f.proxy.Endpoints[0].UUID).Update("configuration", dbx.JSON(f.proxy.Endpoints[0].Configuration)).Error)
	off, err := f.svc.kind.RenderOn(ctx, ref, other)
	require.NoError(t, err)
	assert.NotContains(t, string(off.Content), mcpAuthPolicyName)
}

func TestIssuerDeletingLastCannotEnableThunderFallback(t *testing.T) {
	for _, upgrading := range []bool{false, true} {
		t.Run(fmt.Sprint("legacyIssuerRows=", upgrading), func(t *testing.T) {
			ctx := context.Background()
			f, gateway, issuer := newIssuerRenderFixture(t)
			require.NoError(t, f.deploy(t))
			ref := gwmodels.ArtifactRef{OUID: f.sync.ouID, ArtifactUUID: f.artifact, Kind: gwmodels.KindMCPMapping}
			if upgrading {
				// Older installations have issuer rows without the new explicit-mode marker.
				require.NoError(t, db.GetDB().Where("org_id=? AND mcp_proxy_id=?", f.sync.ouID, f.proxy.UUID).Delete(&gwmodels.MCPProxyExternalAuth{}).Error)
			}
			repo := gwrepo.NewMCPProxyIssuerRepository(db.GetDB())
			require.NoError(t, repo.Delete(ctx, f.sync.ouID, f.proxy.UUID, issuer.UUID))
			require.NoError(t, f.svc.RedeployMCPProxy(ctx, f.proxy, f.sync.ouID))
			pulled, err := f.sync.repo.GetPullable(ctx, f.sync.ouID, f.artifact, gateway.String())
			require.NoError(t, err)
			require.Nil(t, pulled, "deleting the final issuer withdraws access instead of trusting Thunder")
			for range 2 {
				rendered, err := f.svc.kind.RenderOn(ctx, ref, gateway)
				require.ErrorIs(t, err, reconcile.ErrInputNotReady)
				assert.Empty(t, rendered.Content, "retry cannot fall back to legacy authorization")
			}
			require.Error(t, f.svc.kind.ValidateRestore(ctx, ref, gateway, []byte("legacy Thunder revision")), "history cannot clear explicit issuer mode")
			issuer.UUID = uuid.Nil
			require.NoError(t, repo.Create(ctx, &issuer))
			require.NoError(t, f.svc.RedeployMCPProxy(ctx, f.proxy, f.sync.ouID))
			recovered, err := f.sync.repo.GetPullable(ctx, f.sync.ouID, f.artifact, gateway.String())
			require.NoError(t, err)
			require.NotNil(t, recovered)
			assert.Contains(t, string(recovered.Content), mcpSystemIssuerAuthz)
			assert.NotContains(t, string(recovered.Content), mcpIdentityIssuerKeyManager)
		})
	}
}

// rereadAs answers the redeploy's reread of the proxy with proxy, as if a save had just stored it.
type rereadAs struct {
	gwrepo.MCPProxyRepository
	proxy *gwmodels.MCPProxy
}

func (r rereadAs) GetByUUID(context.Context, string, string) (*gwmodels.MCPProxy, error) {
	return r.proxy, nil
}

// An artifact whose record is already gone (an undeploy raced the redeploy) is skipped, not a failure, and the
// proxy's other bindings are still redeployed.
func TestRedeployMCPProxySkipsArtifactAlreadyGone(t *testing.T) {
	f, gateway, _ := newIssuerRenderFixture(t)
	require.NoError(t, f.deploy(t))
	gone := uuid.New()
	proxy := *f.proxy
	proxy.Endpoints = append([]gwmodels.MCPProxyEndpoint(nil), f.proxy.Endpoints...)
	proxy.Endpoints[0].Environments = append(append([]gwmodels.MCPProxyEndpointEnvironment(nil), proxy.Endpoints[0].Environments...),
		gwmodels.MCPProxyEndpointEnvironment{EnvironmentUUID: f.env, ArtifactUUID: gone})
	f.svc.repo = rereadAs{MCPProxyRepository: f.svc.repo, proxy: &proxy}
	var loaded []uuid.UUID
	load := f.svc.kind.load
	f.svc.kind.load = func(ctx context.Context, ref gwmodels.ArtifactRef) (*mcpArtifact, error) {
		loaded = append(loaded, ref.ArtifactUUID)
		return load(ctx, ref)
	}
	before := *f.mcpRow(t, gateway)

	require.NoError(t, f.svc.RedeployMCPProxy(context.Background(), f.proxy, f.sync.ouID))

	require.Contains(t, loaded, gone, "the binding the reread found reaches the redeploy")
	assert.True(t, f.mcpRow(t, gateway).UpdatedAt.After(before.UpdatedAt), "the healthy binding is still queued for a render")
}

// connectAgent records agentID as connected to the fixture's proxy in its environment, as an MCP configuration does.
func connectAgent(t *testing.T, f *mcpFixture, agentID string) {
	t.Helper()
	config, now := uuid.New(), time.Now().UTC()
	require.NoError(t, db.GetDB().Exec(
		"INSERT INTO mod_ai_gateway_agent_model_configs (id, org_id, agent_id, name, type, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
		config.String(), f.sync.ouID, agentID, "tools-"+agentID[:8], gwmodels.AgentConfigTypeMCP, now, now).Error)
	require.NoError(t, db.GetDB().Exec(
		"INSERT INTO mod_ai_gateway_agent_model_config_mcp_envs (config_id, environment_id, org_id, mcp_proxy_id, excluded, created_at) VALUES (?, ?, ?, ?, ?, ?)",
		config.String(), f.env.String(), f.sync.ouID, f.proxy.UUID.String(), false, now).Error)
}

// External issuers render beside connected agents with a trusted identity, or agents since deleted; an agent's
// identity change redeploys the proxies it is connected to; a connected Thunder-provisioned agent fails the render
// rather than mixing its tokens with external issuers.
func TestIssuerRenderChecksConnectedAgents(t *testing.T) {
	ctx := context.Background()
	f, gateway, _ := newIssuerRenderFixture(t)
	require.NoError(t, f.deploy(t))
	core := f.svc.coreAPI.(*gwtest.Core)
	core.ListEnvironmentsFunc = func(context.Context, string) ([]*modkit.Environment, error) {
		return []*modkit.Environment{{ID: f.env.String(), Name: "default"}}, nil
	}
	// Agent ids are UUIDs in the database, so the PostgreSQL and SQL Server legs accept them.
	thunderID, trustedID, deletedID, unconnectedID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	agents := map[string]modkit.Agent{
		thunderID: {Name: "thunder", ProjectName: "finance"},
		trustedID: {Name: "trusted", ProjectName: "finance", Identity: &modkit.AgentIdentity{Source: agentIdentityTrustedID}},
	}
	core.GetAgentByIDFunc = func(_ context.Context, _, id string) (modkit.Agent, error) {
		if a, ok := agents[id]; ok {
			return a, nil
		}
		return modkit.Agent{}, modkit.ErrNotFound
	}
	t.Cleanup(func() { core.ListEnvironmentsFunc, core.GetAgentByIDFunc = nil, nil })
	f.svc.kind.directory = &identitymocks.DirectoryMock{
		ListProvisionedAgentsFunc: func(context.Context, string, string) ([]identityv1.ProvisionedAgent, error) {
			return []identityv1.ProvisionedAgent{{ProjectName: "finance", AgentName: "thunder", Status: "completed", AgentID: "dir-1"}}, nil
		},
	}
	ref := gwmodels.ArtifactRef{OUID: f.sync.ouID, ArtifactUUID: f.artifact, Kind: gwmodels.KindMCPMapping}

	connectAgent(t, f, trustedID)
	connectAgent(t, f, deletedID)
	rendered, err := f.svc.kind.RenderOn(ctx, ref, gateway)
	require.NoError(t, err)
	assert.Contains(t, string(rendered.Content), mcpSystemIssuerAuthz)

	before := *f.mcpRow(t, gateway)
	require.NoError(t, f.svc.RedeployAgentMCPProxies(ctx, f.sync.ouID, trustedID))
	assert.True(t, f.mcpRow(t, gateway).UpdatedAt.After(before.UpdatedAt), "the agent's proxy is queued for a render")
	require.NoError(t, f.svc.RedeployAgentMCPProxies(ctx, f.sync.ouID, unconnectedID), "an agent connected nowhere redeploys nothing")

	connectAgent(t, f, thunderID)
	_, err = f.svc.kind.RenderOn(ctx, ref, gateway)
	require.ErrorContains(t, err, "Thunder")
}

// The drift check queues a render for a per-issuer placement whose inputs changed, and leaves an unchanged one, or
// a proxy that never used external issuers, alone.
func TestIssuerDriftQueuesOnlyChangedAuthorization(t *testing.T) {
	ctx := context.Background()
	f, gateway, issuer := newIssuerRenderFixture(t)
	require.NoError(t, f.deploy(t))
	placement := gwmodels.Placement{ArtifactRef: gwmodels.ArtifactRef{OUID: f.sync.ouID, ArtifactUUID: f.artifact, Kind: gwmodels.KindMCPMapping}, GatewayUUID: gateway}

	_, drifted, err := f.svc.kind.Drifted(ctx, placement)
	require.NoError(t, err)
	assert.False(t, drifted, "nothing changed since the deploy")

	setTrustedIssuers(f, "https://idp.example", "https://second.example")
	second := gwmodels.MCPProxyIssuer{OrgID: f.sync.ouID, MCPProxyUUID: f.proxy.UUID, Issuer: "https://second.example", Audience: issuer.Audience}
	require.NoError(t, gwrepo.NewMCPProxyIssuerRepository(db.GetDB()).Create(ctx, &second))
	reason, drifted, err := f.svc.kind.Drifted(ctx, placement)
	require.NoError(t, err)
	assert.True(t, drifted, "an added issuer changes the authorization")
	assert.NotEmpty(t, reason)

	// A revision that is not the current render cannot be restored over it.
	require.ErrorContains(t, f.svc.kind.ValidateRestore(ctx, placement.ArtifactRef, gateway, []byte("stale revision")), "cannot restore stale")
}

// An issuer deleted while a render loads the proxy cannot make it fall back to platform tokens: the delete's
// mark is found even when the issuer list is read first and finds the issuer already gone.
func TestLoadSeesTheMarkOfAnIssuerDeletedMidRead(t *testing.T) {
	ctx := context.Background()
	f, _, issuer := newIssuerRenderFixture(t)
	ref := gwmodels.ArtifactRef{OUID: f.sync.ouID, ArtifactUUID: f.artifact, Kind: gwmodels.KindMCPMapping}
	// The upgrade state: an issuer, and no mark yet.
	require.NoError(t, db.GetDB().Exec("DELETE FROM mod_ai_gateway_mcp_proxy_external_auth WHERE org_id = ?", f.sync.ouID).Error)

	// The last issuer is deleted, with its mark, just before the render reads the issuer list (a Scan, which gorm
	// runs as a row read).
	fired := false
	name := "test:delete-issuer-before-list"
	hook := func(tx *gorm.DB) {
		// The list reads the issuers' table under an alias, which gorm keeps in the table expression.
		if fired || tx.Statement.TableExpr == nil || !strings.HasPrefix(tx.Statement.TableExpr.SQL, (gwmodels.MCPProxyIssuer{}).TableName()+" ") {
			return
		}
		fired = true
		require.NoError(t, gwrepo.NewMCPProxyIssuerRepository(db.GetDB()).Delete(ctx, f.sync.ouID, f.proxy.UUID, issuer.UUID))
	}
	require.NoError(t, db.GetDB().Callback().Row().Before("gorm:row").Register(name, hook))
	t.Cleanup(func() { _ = db.GetDB().Callback().Row().Remove(name) })

	a, err := loadMCPArtifact(ctx, db.GetDB(), ref)
	require.NoError(t, err)
	require.True(t, fired)
	assert.Empty(t, a.issuers)
	assert.True(t, a.externalAuth, "no issuer left, but the proxy stays external")
}
