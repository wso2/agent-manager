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
	"log/slog"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// proxyFixture is an org with a provider and the LLM proxy services over the real repositories.
type proxyFixture struct {
	*providerFixture
	provider *gwmodels.LLMProvider
	kind     *LLMProxyKind
	worker   *reconcile.Worker
	proxies  *LLMProxyDeploymentService
}

func newProxyFixture(t *testing.T) *proxyFixture {
	t.Helper()
	f := &proxyFixture{providerFixture: newProviderFixture(t)}
	gormDB := db.GetDB()
	gateways := gwrepo.NewGatewayRepo(gormDB)
	f.kind = NewLLMProxyKind(gormDB, gateways, f.sync.repo)
	core := reconcile.NewCore(gormDB, f.sync.repo, f.hub, reconcile.Kinds{NewLLMProviderKind(gormDB), f.kind},
		reconcile.Config{Lease: time.Minute, AttemptBudget: 3}, slog.New(slog.DiscardHandler))
	f.worker = reconcile.NewWorker(core, slog.New(slog.DiscardHandler))
	f.proxies = NewLLMProxyDeploymentService(NewTxRunner(gormDB), f.sync.repo, gwrepo.NewLLMProxyRepo(gormDB, gwtest.NewSecrets()),
		gwrepo.NewLLMProviderRepo(gormDB, gwtest.NewSecrets()), gateways, nil, core, f.kind)
	created, err := f.providers.Create(context.Background(), f.sync.ouID, "me", f.newProvider(t))
	require.NoError(t, err)
	f.provider = created
	return f
}

// mapGateway adds an egress gateway mapped to env.
func (f *proxyFixture) mapGateway(t *testing.T, env uuid.UUID) uuid.UUID {
	t.Helper()
	gateway := f.sync.seedGateway(t, f.sync.ouID)
	gwtest.MapGateway(t, db.GetDB(), f.sync.ouID, gateway, env)
	return gateway
}

func (f *proxyFixture) newProxy(t *testing.T) *gwmodels.LLMProxy {
	t.Helper()
	proxy := goldenProxy()
	proxy.UUID = uuid.Nil
	proxy.Handle = "px-" + uuid.NewString()[:8]
	// A new proxy hands its repository the credential to store.
	key := "proxy-upstream-key"
	proxy.Configuration.UpstreamAuth.SecretRef, proxy.Configuration.UpstreamAuth.Value = nil, &key
	proxy.ProjectUUID = dbtest.EnsureProject(t, db.GetDB(), f.sync.ouID, "p")
	proxy.ProviderUUID = f.provider.UUID
	proxy.Configuration.Provider = f.provider.UUID.String()
	require.NoError(t, gwrepo.NewLLMProxyRepo(db.GetDB(), gwtest.NewSecrets()).Create(context.Background(), proxy, proxy.Handle,
		proxy.Handle, "v1.0", f.sync.ouID))
	return proxy
}

// mapToAgent saves the agent-config record that says proxy should be deployed in env.
func (f *proxyFixture) mapToAgent(t *testing.T, proxy *gwmodels.LLMProxy, env uuid.UUID) {
	t.Helper()
	agent := dbtest.EnsureAgent(t, db.GetDB(), f.sync.ouID, "p", "a-"+uuid.NewString()[:8])
	gwtest.LLMConfig(t, db.GetDB(), f.sync.ouID, agent, env, proxy.UUID)
}

func (f *proxyFixture) row(t *testing.T, proxy *gwmodels.LLMProxy, gateway uuid.UUID) *gwmodels.DeploymentStatusRecord {
	t.Helper()
	row, err := f.sync.repo.GetStatusRecord(context.Background(), gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: f.sync.ouID, ArtifactUUID: proxy.UUID}, GatewayUUID: gateway,
	})
	require.NoError(t, err)
	return row
}

// deployedAnnotations are the metadata annotations of a deployment's YAML.
func deployedAnnotations(t *testing.T, deployment *gwmodels.Deployment) map[string]string {
	t.Helper()
	require.NotNil(t, deployment)
	var doc struct {
		Metadata struct {
			Annotations map[string]string `yaml:"annotations"`
		} `yaml:"metadata"`
	}
	require.NoError(t, yaml.Unmarshal(deployment.Content, &doc))
	return doc.Metadata.Annotations
}

// An agent's proxy deploys with the agent's project, agent and environment IDs, read from the record saved in the
// deploy's transaction. A proxy no agent maps, or two agents map, deploys with none; one mapped later gets them on
// its next deployment.
func TestAgentConfigProxyDeploysWithItsAgentsAnnotations(t *testing.T) {
	f := newProxyFixture(t)
	ctx := context.Background()

	t.Run("an agent's proxy", func(t *testing.T) {
		proxy := f.newProxy(t)
		env := uuid.New()
		gateway := f.mapGateway(t, env)
		agent := dbtest.EnsureAgent(t, db.GetDB(), f.sync.ouID, "p", "a-"+uuid.NewString()[:8])

		deployed, err := f.proxies.DeployForEnvironment(ctx, proxy, f.sync.ouID, env, gateway, func(tx *gorm.DB) error {
			gwtest.LLMConfig(t, tx, f.sync.ouID, agent, env, proxy.UUID)
			return nil
		})

		require.NoError(t, err)
		assert.Equal(t, map[string]string{
			"agent-manager/project-uid":     proxy.ProjectUUID.String(),
			"agent-manager/agent-uid":       agent.String(),
			"agent-manager/environment-uid": env.String(),
		}, deployedAnnotations(t, deployed))
	})
	t.Run("a proxy no agent maps", func(t *testing.T) {
		proxy := f.newProxy(t)
		env := uuid.New()
		gateway := f.mapGateway(t, env)

		deployed, err := f.proxies.DeployForEnvironment(ctx, proxy, f.sync.ouID, env, gateway, nil)

		require.NoError(t, err)
		assert.Nil(t, deployedAnnotations(t, deployed))
	})
	t.Run("a proxy two agents map", func(t *testing.T) {
		proxy := f.newProxy(t)
		env := uuid.New()
		gateway := f.mapGateway(t, env)
		f.mapToAgent(t, proxy, env)
		f.mapToAgent(t, proxy, env)

		deployed, err := f.proxies.DeployForEnvironment(ctx, proxy, f.sync.ouID, env, gateway, nil)

		require.NoError(t, err)
		assert.Nil(t, deployedAnnotations(t, deployed))
	})
	t.Run("a proxy deployed before its agent maps it", func(t *testing.T) {
		proxy := f.newProxy(t)
		env := uuid.New()
		gateway := f.mapGateway(t, env)
		before, err := f.proxies.DeployForEnvironment(ctx, proxy, f.sync.ouID, env, gateway, nil)
		require.NoError(t, err)
		require.Nil(t, deployedAnnotations(t, before))
		f.mapToAgent(t, proxy, env)

		after, err := f.proxies.Redeploy(ctx, proxy, f.sync.ouID, gateway, "the agent's configuration changed")

		require.NoError(t, err)
		assert.Len(t, deployedAnnotations(t, after), 3)
	})
}

// An agent-config proxy undeployed from one gateway through the public route keeps its other placement.
func TestAgentConfigProxyUndeployedOnOneGatewayKeepsTheOther(t *testing.T) {
	f := newProxyFixture(t)
	proxy := f.newProxy(t)
	envA, envB := uuid.New(), uuid.New()
	gatewayA, gatewayB := f.mapGateway(t, envA), f.mapGateway(t, envB)
	f.mapToAgent(t, proxy, envA)
	f.mapToAgent(t, proxy, envB)
	deployedA, err := f.proxies.DeployForEnvironment(context.Background(), proxy, f.sync.ouID, envA, gatewayA, nil)
	require.NoError(t, err)
	_, err = f.proxies.DeployForEnvironment(context.Background(), proxy, f.sync.ouID, envB, gatewayB, nil)
	require.NoError(t, err)

	_, err = f.proxies.UndeployLLMProxyDeployment(context.Background(), proxy.Handle,
		deployedA.DeploymentID.String(), gatewayA.String(), f.sync.ouID)
	require.NoError(t, err)

	assert.Equal(t, gwmodels.DeploymentStatusUndeploying, f.row(t, proxy, gatewayA).Status)
	assert.Equal(t, gwmodels.DeploymentStatusDeploying, f.row(t, proxy, gatewayB).Status)
	require.NoError(t, f.worker.PlaceEnv(context.Background(), f.sync.ouID, envA))
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, f.row(t, proxy, gatewayA).StatusDesired,
		"the placement pass doesn't re-place an undeployed proxy whose record remains")
}

// An agent's proxy whose security config can't render is refused before anything is written, whether or not its
// environment has a gateway.
func TestAgentConfigProxyWithAnInvalidSecurityConfigCommitsNothing(t *testing.T) {
	f := newProxyFixture(t)
	proxy := f.newProxy(t)
	proxy.Configuration.Security.APIKey.Key = ""
	require.NoError(t, gwrepo.NewLLMProxyRepo(db.GetDB(), gwtest.NewSecrets()).Update(proxy, proxy.Handle, f.sync.ouID))

	t.Run("with a gateway", func(t *testing.T) {
		env := uuid.New()
		gateway := f.mapGateway(t, env)
		_, err := f.proxies.DeployForEnvironment(context.Background(), proxy, f.sync.ouID, env, gateway, nil)
		assert.ErrorIs(t, err, httpx.ErrInvalidInput)
		assert.Nil(t, f.row(t, proxy, gateway))
	})
	t.Run("without a gateway", func(t *testing.T) {
		record := reconcile.Record{
			ArtifactRef:     gwmodels.ArtifactRef{OUID: f.sync.ouID, ArtifactUUID: proxy.UUID, Kind: gwmodels.KindLLMProxy, Handle: proxy.Handle},
			EnvironmentUUID: uuid.New(),
		}
		err := NewTxRunner(db.GetDB())(context.Background(), func(tx *gorm.DB) error {
			_, err := f.proxies.core.DeployRecord(context.Background(), tx, f.kind, record)
			return err
		})
		assert.ErrorIs(t, err, httpx.ErrInvalidInput)
	})
	assert.Empty(t, f.hub.published)
}

// A provider auth-header change re-renders each dependent proxy where it is placed, and nothing else.
func TestRedeployEverywhereRendersOnlyPlacedRows(t *testing.T) {
	f := newProxyFixture(t)
	proxy, other := f.newProxy(t), f.newProxy(t)
	envA, envB := uuid.New(), uuid.New()
	gatewayA, gatewayB := f.mapGateway(t, envA), f.mapGateway(t, envB)
	deployedA, err := f.proxies.DeployForEnvironment(context.Background(), proxy, f.sync.ouID, envA, gatewayA, nil)
	require.NoError(t, err)
	deployedB, err := f.proxies.DeployForEnvironment(context.Background(), proxy, f.sync.ouID, envB, gatewayB, nil)
	require.NoError(t, err)
	otherDeployed, err := f.proxies.DeployForEnvironment(context.Background(), other, f.sync.ouID, envA, gatewayA, nil)
	require.NoError(t, err)
	_, err = f.proxies.UndeployLLMProxyDeployment(context.Background(), proxy.Handle,
		deployedB.DeploymentID.String(), gatewayB.String(), f.sync.ouID)
	require.NoError(t, err)

	require.NoError(t, f.proxies.RedeployEverywhere(context.Background(), proxy, f.sync.ouID, "provider changed"))

	rowA := f.row(t, proxy, gatewayA)
	assert.NotEqual(t, deployedA.DeploymentID, *rowA.DeploymentID, "the placed row re-rendered")
	assert.Equal(t, gwmodels.DeploymentStatusDeploying, rowA.Status)
	assert.Equal(t, gwmodels.DeploymentStatusUndeploying, f.row(t, proxy, gatewayB).Status, "an undeployed row stays")
	assert.Equal(t, otherDeployed.DeploymentID, *f.row(t, other, gatewayA).DeploymentID, "another proxy is untouched")
}

// Tearing an agent's or monitor's proxy down undeploys every gateway it is placed on, whatever the row's status:
// a deploy the gateway hasn't acked yet is undeployed too.
func TestUndeployEverywhereUndeploysEveryPlacedRow(t *testing.T) {
	f := newProxyFixture(t)
	proxy := f.newProxy(t)
	envA, envB := uuid.New(), uuid.New()
	gatewayA, gatewayB := f.mapGateway(t, envA), f.mapGateway(t, envB)
	_, err := f.proxies.DeployForEnvironment(context.Background(), proxy, f.sync.ouID, envA, gatewayA, nil)
	require.NoError(t, err)
	_, err = f.proxies.DeployForEnvironment(context.Background(), proxy, f.sync.ouID, envB, gatewayB, nil)
	require.NoError(t, err)
	require.Equal(t, gwmodels.DeploymentStatusDeploying, f.row(t, proxy, gatewayA).Status)

	require.NoError(t, f.proxies.UndeployEverywhere(context.Background(), proxy.Handle, f.sync.ouID))

	for _, gateway := range []uuid.UUID{gatewayA, gatewayB} {
		row := f.row(t, proxy, gateway)
		assert.Equal(t, gwmodels.DeploymentStatusUndeploying, row.Status)
		assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.StatusDesired)
	}
	assert.ErrorIs(t, f.proxies.UndeployEverywhere(context.Background(), "no-such-proxy", f.sync.ouID),
		gwerr.ErrLLMProxyNotFound)
}

// The placement pass places an agent's proxy from its record alone, on its environment's egress gateway.
func TestPlacementPassPlacesAnAgentConfigProxy(t *testing.T) {
	f := newProxyFixture(t)
	proxy := f.newProxy(t)
	env := uuid.New()
	f.mapToAgent(t, proxy, env)
	gateway := f.mapGateway(t, env)

	require.NoError(t, f.worker.PlaceEnv(context.Background(), f.sync.ouID, env))

	row := f.row(t, proxy, gateway)
	require.NotNil(t, row)
	assert.Equal(t, gwmodels.DeploymentStatusDeploying, row.Status)
}

// Deleting the deployment an undeployed agent-config proxy's row points at keeps the row, detached from it, so the
// placement pass doesn't re-place the proxy the user undeployed.
func TestDeletingAnUndeployedAgentConfigProxyDeploymentKeepsItUndeployed(t *testing.T) {
	f := newProxyFixture(t)
	proxy := f.newProxy(t)
	env := uuid.New()
	gateway := f.mapGateway(t, env)
	f.mapToAgent(t, proxy, env)
	ctx := context.Background()
	deployed, err := f.proxies.DeployForEnvironment(ctx, proxy, f.sync.ouID, env, gateway, nil)
	require.NoError(t, err)
	_, err = f.proxies.UndeployLLMProxyDeployment(ctx, proxy.Handle, deployed.DeploymentID.String(), gateway.String(),
		f.sync.ouID)
	require.NoError(t, err)
	applied, err := f.sync.repo.ApplyAck(ctx, gateway.String(), gwmodels.DeploymentAck{
		ArtifactID: proxy.Handle, Action: gwmodels.DeploymentAckActionUndeploy, Status: gwmodels.DeploymentAckStatusSuccess,
	}, nil)
	require.NoError(t, err)
	require.True(t, applied)

	require.NoError(t, f.proxies.DeleteLLMProxyDeployment(proxy.Handle, deployed.DeploymentID.String(), f.sync.ouID))
	published := len(f.hub.published)
	require.NoError(t, f.worker.PlaceAll(ctx))

	row := f.row(t, proxy, gateway)
	require.NotNil(t, row, "the undeployed row is kept")
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.Status)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.StatusDesired)
	assert.Nil(t, row.DeploymentID)
	assert.Nil(t, row.NextAttemptAt)
	assert.Len(t, f.hub.published, published, "nothing is re-placed")
}

// An agent-config save after the proxy was undeployed from its environment's gateway through the public route has
// nothing placed to refresh there: it saves.
func TestAgentConfigProxyUpdateAfterAPublicUndeploySaves(t *testing.T) {
	f := newProxyFixture(t)
	proxy := f.newProxy(t)
	env := uuid.New()
	gateway := f.mapGateway(t, env)
	f.mapToAgent(t, proxy, env)
	deployed, err := f.proxies.DeployForEnvironment(context.Background(), proxy, f.sync.ouID, env, gateway, nil)
	require.NoError(t, err)
	_, err = f.proxies.UndeployLLMProxyDeployment(context.Background(), proxy.Handle,
		deployed.DeploymentID.String(), gateway.String(), f.sync.ouID)
	require.NoError(t, err)

	gormDB := db.GetDB()
	mappings := gwrepo.NewEnvAgentModelMappingRepository(gormDB, repositories.NewCoreReadAPI(gormDB))
	var mapping gwmodels.EnvAgentModelMapping
	require.NoError(t, gormDB.Preload("LLMProxy").Where("llm_proxy_id = ?", proxy.UUID).First(&mapping).Error)
	mapping.LLMProxy.Handle = proxy.Handle
	svc := &agentConfigurationService{
		db:                        gormDB,
		envMappingRepo:            mappings,
		llmProviderRepo:           gwrepo.NewLLMProviderRepo(gormDB, gwtest.NewSecrets()),
		gatewayRepo:               gwrepo.NewGatewayRepo(gormDB),
		llmProxyService:           NewLLMProxyService(gwrepo.NewLLMProxyRepo(gormDB, gwtest.NewSecrets()), gwrepo.NewLLMProviderRepo(gormDB, gwtest.NewSecrets())),
		llmProxyDeploymentService: f.proxies,
		logger:                    slog.New(slog.DiscardHandler),
	}
	config := &gwmodels.AgentConfiguration{OUID: f.sync.ouID, AgentID: "a"}
	request := gwmodels.EnvModelConfigRequest{ProviderName: f.provider.Configuration.Handle}

	rollback, err := svc.processEnvProxyUpdate(context.Background(), config, nil, env, "dev", request, &mapping, f.sync.ouID, platformAgentPolicy)

	require.NoError(t, err)
	assert.Equal(t, uuid.Nil, rollback.deploymentID)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, f.row(t, proxy, gateway).StatusDesired, "nothing is re-placed")
}

// A placement that adds a second gateway of an environment the artifact is already placed in is refused, before the
// first placement's ack.
func TestPublicDeployRefusesASecondGatewayOfAPlacedEnvironment(t *testing.T) {
	f := newProxyFixture(t)
	env := uuid.New()
	first, second := f.mapGateway(t, env), f.mapGateway(t, env)

	t.Run("LLM proxy", func(t *testing.T) {
		proxy := f.newProxy(t)
		_, _, err := f.proxies.SyncPlacement(context.Background(), proxy.Handle, f.sync.ouID, []string{first.String()})
		require.NoError(t, err)
		require.Equal(t, gwmodels.DeploymentStatusDeploying, f.row(t, proxy, first).Status)

		_, _, err = f.proxies.SyncPlacement(context.Background(), proxy.Handle, f.sync.ouID,
			[]string{first.String(), second.String()})

		assert.ErrorIs(t, err, httpx.ErrInvalidInput)
	})
	t.Run("LLM provider", func(t *testing.T) {
		_, err := f.deployment.DeployLLMProvider(f.provider.UUID.String(),
			&gwmodels.DeployAPIRequest{GatewayID: first.String()}, f.sync.ouID)
		require.NoError(t, err)

		_, err = f.deployment.DeployLLMProvider(f.provider.UUID.String(),
			&gwmodels.DeployAPIRequest{GatewayID: second.String()}, f.sync.ouID)

		assert.ErrorIs(t, err, httpx.ErrInvalidInput)
	})
}

// A proxy's deploy event reads the vhost in the deploying transaction, so a vhost saved in it reaches the event.
func TestLLMProxyEventReadsTheVhostInTheDeployingTransaction(t *testing.T) {
	f := newProxyFixture(t)
	proxy := f.newProxy(t)
	env := uuid.New()
	gateway := f.mapGateway(t, env)
	vhost := "saved-" + uuid.NewString()[:8] + ".example.com"

	err := NewTxRunner(db.GetDB())(context.Background(), func(tx *gorm.DB) error {
		proxy.Configuration.Vhost = &vhost
		if err := gwrepo.NewLLMProxyRepo(tx, gwtest.NewSecrets()).Update(proxy, proxy.Handle, f.sync.ouID); err != nil {
			return err
		}
		_, err := f.proxies.core.Deploy(context.Background(), tx, proxyPlacement(proxy, proxy.Handle, f.sync.ouID, gateway))
		return err
	})

	require.NoError(t, err)
	require.NotEmpty(t, f.hub.published)
	assert.Contains(t, f.hub.published[len(f.hub.published)-1].EventData, vhost)
}

// scenarioBRollback deploys a proxy, then changes its description and redeploys, as a Scenario-B update does. It
// returns the service to roll back with, the proxy as it was before the change, and the old and new deployments.
func scenarioBRollback(t *testing.T, f *proxyFixture) (
	svc *agentConfigurationService, proxy, prior *gwmodels.LLMProxy, gateway uuid.UUID, old, next *gwmodels.Deployment,
) {
	t.Helper()
	ctx := context.Background()
	proxy = f.newProxy(t)
	env := uuid.New()
	gateway = f.mapGateway(t, env)
	f.mapToAgent(t, proxy, env)
	old, err := f.proxies.DeployForEnvironment(ctx, proxy, f.sync.ouID, env, gateway, nil)
	require.NoError(t, err)

	gormDB := db.GetDB()
	proxies := gwrepo.NewLLMProxyRepo(gormDB, gwtest.NewSecrets())
	prior, err = proxies.GetByID(proxy.Handle, f.sync.ouID)
	require.NoError(t, err)
	prior.Handle = proxy.Handle

	svc = &agentConfigurationService{
		db:                        gormDB,
		llmProxyService:           NewLLMProxyService(proxies, gwrepo.NewLLMProviderRepo(gormDB, gwtest.NewSecrets())),
		llmProxyDeploymentService: f.proxies,
		logger:                    slog.New(slog.DiscardHandler),
	}
	changed, err := proxies.GetByID(proxy.Handle, f.sync.ouID)
	require.NoError(t, err)
	changed.Description = "changed-" + uuid.NewString()
	updated, err := svc.llmProxyService.Update(proxy.Handle, f.sync.ouID, changed)
	require.NoError(t, err)
	updated.Handle = proxy.Handle
	next, err = f.proxies.Redeploy(ctx, updated, f.sync.ouID, gateway, "scenario B update")
	require.NoError(t, err)
	require.NotEqual(t, old.DeploymentID, next.DeploymentID)
	return svc, proxy, prior, gateway, old, next
}

// deploymentExists reads the deployments table directly: GetLLMProxyDeployment answers an empty deployment, not
// ErrDeploymentNotFound, for an ID that is gone.
func deploymentExists(t *testing.T, id uuid.UUID) bool {
	t.Helper()
	var count int64
	require.NoError(t, db.GetDB().Model(&gwmodels.Deployment{}).Where("id = ?", id).Count(&count).Error)
	return count == 1
}

func proxyEventsSince(f *proxyFixture, before int, proxy *gwmodels.LLMProxy) []eventhub.Event {
	var events []eventhub.Event
	for _, evt := range f.hub.published[before:] {
		if evt.EntityID == proxy.Handle {
			events = append(events, evt)
		}
	}
	return events
}

// A failed Scenario-B update points the gateway back at the old deployment and drops the new one, without taking the
// proxy off the gateway.
func TestScenarioBRollbackRestoresTheOldDeploymentWithoutUndeploying(t *testing.T) {
	f := newProxyFixture(t)
	svc, proxy, prior, gateway, old, next := scenarioBRollback(t, f)
	before := len(f.hub.published)

	svc.rollbackProxies(context.Background(), []rollbackResource{{
		proxyHandle: proxy.Handle, gatewayID: gateway.String(), priorProxyConfig: prior,
		restoreDeploymentID: old.DeploymentID, supersededDeploymentID: next.DeploymentID,
	}}, f.sync.ouID)

	events := proxyEventsSince(f, before, proxy)
	require.Len(t, events, 1)
	assert.EqualValues(t, "llmproxy.deployed", events[0].EventType)
	assert.Contains(t, events[0].EventData, old.DeploymentID.String())
	row := f.row(t, proxy, gateway)
	assert.Equal(t, old.DeploymentID, *row.DeploymentID)
	assert.Equal(t, gwmodels.DeploymentStatusDeploying, row.Status)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.StatusDesired)
	assert.False(t, deploymentExists(t, next.DeploymentID))
	stored, err := gwrepo.NewLLMProxyRepo(db.GetDB(), gwtest.NewSecrets()).GetByID(proxy.Handle, f.sync.ouID)
	require.NoError(t, err)
	assert.Equal(t, prior.Description, stored.Description)
}

// A rollback whose old and new deployment are the same one has nothing to restore or delete.
func TestScenarioBRollbackOfAnUnchangedDeploymentLeavesItLive(t *testing.T) {
	f := newProxyFixture(t)
	proxy := f.newProxy(t)
	env := uuid.New()
	gateway := f.mapGateway(t, env)
	f.mapToAgent(t, proxy, env)
	old, err := f.proxies.DeployForEnvironment(context.Background(), proxy, f.sync.ouID, env, gateway, nil)
	require.NoError(t, err)
	proxies := gwrepo.NewLLMProxyRepo(db.GetDB(), gwtest.NewSecrets())
	prior, err := proxies.GetByID(proxy.Handle, f.sync.ouID)
	require.NoError(t, err)
	prior.Handle = proxy.Handle
	svc := &agentConfigurationService{
		llmProxyService:           NewLLMProxyService(proxies, gwrepo.NewLLMProviderRepo(db.GetDB(), gwtest.NewSecrets())),
		llmProxyDeploymentService: f.proxies,
		logger:                    slog.New(slog.DiscardHandler),
	}
	before := len(f.hub.published)

	svc.rollbackProxies(context.Background(), []rollbackResource{{
		proxyHandle: proxy.Handle, gatewayID: gateway.String(), priorProxyConfig: prior,
		restoreDeploymentID: old.DeploymentID, supersededDeploymentID: old.DeploymentID,
	}}, f.sync.ouID)

	assert.Empty(t, proxyEventsSince(f, before, proxy))
	row := f.row(t, proxy, gateway)
	assert.Equal(t, old.DeploymentID, *row.DeploymentID)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.StatusDesired)
	assert.True(t, deploymentExists(t, old.DeploymentID))
}

// When the old deployment cannot be restored, the new one stays: deleting it would leave the proxy with nothing.
func TestScenarioBRollbackWhoseRestoreFailsKeepsTheNewDeployment(t *testing.T) {
	f := newProxyFixture(t)
	svc, proxy, prior, gateway, _, next := scenarioBRollback(t, f)
	before := len(f.hub.published)

	svc.rollbackProxies(context.Background(), []rollbackResource{{
		proxyHandle: proxy.Handle, gatewayID: gateway.String(), priorProxyConfig: prior,
		restoreDeploymentID: uuid.New(), supersededDeploymentID: next.DeploymentID,
	}}, f.sync.ouID)

	assert.Empty(t, proxyEventsSince(f, before, proxy))
	row := f.row(t, proxy, gateway)
	assert.Equal(t, next.DeploymentID, *row.DeploymentID)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.StatusDesired)
	assert.True(t, deploymentExists(t, next.DeploymentID))
}

// A restore that finds the old deployment already current counts as done, so the new deployment is still deleted.
func TestScenarioBRollbackAfterTheOldDeploymentIsBackStillDeletesTheNewOne(t *testing.T) {
	f := newProxyFixture(t)
	svc, proxy, prior, gateway, old, next := scenarioBRollback(t, f)
	_, err := f.proxies.RestoreLLMProxyDeployment(proxy.Handle, old.DeploymentID.String(), gateway.String(), f.sync.ouID)
	require.NoError(t, err)
	before := len(f.hub.published)

	svc.rollbackProxies(context.Background(), []rollbackResource{{
		proxyHandle: proxy.Handle, gatewayID: gateway.String(), priorProxyConfig: prior,
		restoreDeploymentID: old.DeploymentID, supersededDeploymentID: next.DeploymentID,
	}}, f.sync.ouID)

	assert.Empty(t, proxyEventsSince(f, before, proxy))
	row := f.row(t, proxy, gateway)
	assert.Equal(t, old.DeploymentID, *row.DeploymentID)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.StatusDesired)
	assert.False(t, deploymentExists(t, next.DeploymentID))
}

// When the policy write of a Scenario-B update fails, processEnvProxyUpdate hands back the new deployment as
// superseded, so the rollback restores the old one over it instead of undeploying the proxy.
func TestScenarioBPolicyWriteFailureRollsBackWithoutUndeploying(t *testing.T) {
	f := newProxyFixture(t)
	proxy := f.newProxy(t)
	env := uuid.New()
	gateway := f.mapGateway(t, env)
	f.mapToAgent(t, proxy, env)
	old, err := f.proxies.DeployForEnvironment(context.Background(), proxy, f.sync.ouID, env, gateway, nil)
	require.NoError(t, err)

	gormDB := db.GetDB()
	mappings := gwrepo.NewEnvAgentModelMappingRepository(gormDB, repositories.NewCoreReadAPI(gormDB))
	var mapping gwmodels.EnvAgentModelMapping
	require.NoError(t, gormDB.Preload("LLMProxy").Where("llm_proxy_id = ?", proxy.UUID).Take(&mapping).Error)
	mapping.LLMProxy.Handle = proxy.Handle
	refusePolicyWrites(t, gormDB)
	svc := &agentConfigurationService{
		db:                        gormDB,
		envMappingRepo:            mappings,
		llmProviderRepo:           gwrepo.NewLLMProviderRepo(gormDB, gwtest.NewSecrets()),
		gatewayRepo:               gwrepo.NewGatewayRepo(gormDB),
		llmProxyService:           NewLLMProxyService(gwrepo.NewLLMProxyRepo(gormDB, gwtest.NewSecrets()), gwrepo.NewLLMProviderRepo(gormDB, gwtest.NewSecrets())),
		llmProxyDeploymentService: f.proxies,
		logger:                    slog.New(slog.DiscardHandler),
	}
	config := &gwmodels.AgentConfiguration{OUID: f.sync.ouID, AgentID: "a"}
	request := gwmodels.EnvModelConfigRequest{ProviderName: f.provider.Configuration.Handle}

	rollback, err := svc.processEnvProxyUpdate(context.Background(), config, nil, env, "dev", request, &mapping, f.sync.ouID, platformAgentPolicy)

	require.ErrorContains(t, err, "failed to update policy configuration")
	assert.Equal(t, uuid.Nil, rollback.deploymentID)
	assert.Equal(t, old.DeploymentID, rollback.restoreDeploymentID)
	assert.NotEqual(t, uuid.Nil, rollback.supersededDeploymentID)
	assert.NotEqual(t, old.DeploymentID, rollback.supersededDeploymentID)

	before := len(f.hub.published)
	svc.rollbackProxies(context.Background(), []rollbackResource{rollback}, f.sync.ouID)

	events := proxyEventsSince(f, before, proxy)
	require.Len(t, events, 1)
	assert.EqualValues(t, "llmproxy.deployed", events[0].EventType)
	assert.Contains(t, events[0].EventData, old.DeploymentID.String())
	row := f.row(t, proxy, gateway)
	assert.Equal(t, old.DeploymentID, *row.DeploymentID)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.StatusDesired)
	assert.False(t, deploymentExists(t, rollback.supersededDeploymentID))
}

// refusePolicyWrites makes every update of an agent's LLM mapping fail, until the test ends.
func refusePolicyWrites(t *testing.T, gormDB *gorm.DB) {
	t.Helper()
	name := "refuse_policy_write_" + uuid.NewString()[:8]
	require.NoError(t, gormDB.Callback().Update().Before("gorm:update").Register(name, func(tx *gorm.DB) {
		if tx.Statement.Table == (gwmodels.EnvAgentModelMapping{}).TableName() {
			_ = tx.AddError(errors.New("policy write refused"))
		}
	}))
	t.Cleanup(func() { require.NoError(t, gormDB.Callback().Update().Remove(name)) })
}
