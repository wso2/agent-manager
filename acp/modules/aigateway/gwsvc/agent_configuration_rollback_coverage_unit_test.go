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
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
)

// rollbackProxyCalls lists the handles the proxy repository was asked for, by lookup.
func rollbackProxyCalls(f *configFixture) (byID, byIDCtx []string) {
	for _, c := range f.proxyRepo.GetByIDCalls() {
		byID = append(byID, c.ProxyID)
	}
	for _, c := range f.proxyRepo.GetByIDCtxCalls() {
		byIDCtx = append(byIDCtx, c.ProxyID)
	}
	return byID, byIDCtx
}

// failingRollbackFixture is a fixture on which every cleanup step a rollback takes fails at its first lookup.
func failingRollbackFixture(t *testing.T) *configFixture {
	t.Helper()
	f := newConfigFixture(t)
	f.proxyRepo.GetByIDFunc = func(string, string) (*gwmodels.LLMProxy, error) { return nil, errStoreDown }
	f.proxyRepo.GetByIDCtxFunc = func(context.Context, string, string) (*gwmodels.LLMProxy, error) {
		return nil, errStoreDown
	}
	f.providerRepo.GetByUUIDFunc = func(context.Context, string, string) (*gwmodels.LLMProvider, error) {
		return nil, errStoreDown
	}
	f.appRepo.GetByAgentEnvFunc = func(context.Context, string, string, string, string) (*gwmodels.AIApplication, error) {
		return nil, errStoreDown
	}
	return f
}

// A rollback is best-effort: every step is attempted for every resource even when each of them fails, and a proxy
// that existed before the operation is restored rather than deleted.
func TestRollbackProxies_AttemptsEveryStepWhenEachFails(t *testing.T) {
	f := failingRollbackFixture(t)
	db, pool := newScriptedDB(t, 0, nil) // the mapping revert finds no row
	f.svc.db, f.db = db, pool
	providerUUID, extraProvider := uuid.NewString(), uuid.NewString()

	resources := []rollbackResource{
		{
			proxyHandle: "created-proxy", deploymentID: uuid.New(), gatewayID: uuid.NewString(),
			proxyAPIKeyID: "created-proxy-key", providerAPIKeyID: "created-proxy", providerUUID: providerUUID,
			extraProviderKeys: []providerKeyRef{{providerUUID: extraProvider, keyID: "extra-key"}},
			createdNewApp:     true, appAgentID: covAgent, appProjectName: covProject, appEnvName: "dev",
			mappingKey:   &gwmodels.EnvAgentModelMapping{ConfigUUID: uuid.New(), EnvironmentUUID: uuid.New()},
			oldProxyUUID: uuid.New(),
		},
		{proxyHandle: "untracked-gateway-proxy", deploymentID: uuid.New()},
		{
			proxyHandle: "updated-proxy", priorProxyConfig: &gwmodels.LLMProxy{},
			restoreDeploymentID: uuid.New(), supersededDeploymentID: uuid.New(), gatewayID: uuid.NewString(),
		},
	}

	f.svc.rollbackProxies(context.Background(), resources, covOU)

	byID, byIDCtx := rollbackProxyCalls(f)
	// The proxy key revoke, the two deployment deletes, the prior configuration restore and the redeploy restore.
	assert.ElementsMatch(t, []string{
		"created-proxy", "created-proxy", "untracked-gateway-proxy", "updated-proxy", "updated-proxy",
	}, byID)
	// The undeploy of the one deployment with a gateway, then the deletes of the two created proxies only.
	assert.ElementsMatch(t, []string{"created-proxy", "created-proxy", "untracked-gateway-proxy"}, byIDCtx)

	revokedOn := make([]string, 0, 2)
	for _, c := range f.providerRepo.GetByUUIDCalls() {
		revokedOn = append(revokedOn, c.ProviderID)
	}
	assert.ElementsMatch(t, []string{providerUUID, extraProvider}, revokedOn)
	require.Len(t, f.appRepo.GetByAgentEnvCalls(), 1)
	assert.Equal(t, "dev", f.appRepo.GetByAgentEnvCalls()[0].EnvName)
	require.Len(t, pool.statements(), 1, "the environment mapping is pointed back at the old proxy")
	assert.Contains(t, pool.statements()[0], "llm_proxy_id")
}

// When the cleanup steps succeed, the keys the operation minted are revoked from the store and the mapping is
// reverted; a proxy already gone is not an error.
func TestRollbackProxies_RevokesMintedKeys(t *testing.T) {
	f := newConfigFixture(t)
	proxy := &gwmodels.LLMProxy{UUID: uuid.New(), Handle: "created-proxy"}
	provider := &gwmodels.LLMProvider{UUID: uuid.New()}
	f.proxyRepo.GetByIDFunc = func(string, string) (*gwmodels.LLMProxy, error) { return proxy, nil }
	f.proxyRepo.GetByIDCtxFunc = func(context.Context, string, string) (*gwmodels.LLMProxy, error) {
		return nil, gorm.ErrRecordNotFound
	}
	f.providerRepo.GetByUUIDFunc = func(context.Context, string, string) (*gwmodels.LLMProvider, error) {
		return provider, nil
	}
	f.gatewayRepo.GetByOrganizationIDFunc = func(context.Context, string) ([]*gwmodels.Gateway, error) {
		return []*gwmodels.Gateway{{UUID: uuid.New()}}, nil
	}
	var deleted []string
	f.apiKeyRepo.DeleteFunc = func(_, name string) error {
		deleted = append(deleted, name)
		return nil
	}
	f.appRepo.GetByAgentEnvFunc = func(context.Context, string, string, string, string) (*gwmodels.AIApplication, error) {
		return nil, gorm.ErrRecordNotFound
	}

	f.svc.rollbackProxies(context.Background(), []rollbackResource{{
		proxyHandle: "created-proxy", proxyAPIKeyID: "created-proxy-key",
		providerAPIKeyID: "created-proxy", providerUUID: provider.UUID.String(),
		createdNewApp: true, appAgentID: covAgent, appProjectName: covProject, appEnvName: "dev",
		mappingKey:   &gwmodels.EnvAgentModelMapping{ConfigUUID: uuid.New(), EnvironmentUUID: uuid.New()},
		oldProxyUUID: uuid.New(),
	}}, covOU)

	assert.ElementsMatch(t, []string{"created-proxy-key", "created-proxy"}, deleted)
	assert.Len(t, f.db.statements(), 1)
	assert.Empty(t, f.deployRepo.GetWithStateCalls(), "no deployment was created, so none is deleted")
}

func TestRestorePriorDeployment(t *testing.T) {
	restoreID, supersededID, gatewayUUID := uuid.New(), uuid.New(), uuid.New()
	proxy := &gwmodels.LLMProxy{UUID: uuid.New(), Handle: "updated-proxy"}

	alreadyDeployed := func(t *testing.T) *configFixture {
		t.Helper()
		f := newConfigFixture(t)
		f.proxyRepo.GetByIDFunc = func(string, string) (*gwmodels.LLMProxy, error) { return proxy, nil }
		f.deployRepo.GetWithContentFunc = func(string, string, string) (*gwmodels.Deployment, error) {
			return &gwmodels.Deployment{DeploymentID: restoreID, GatewayUUID: gatewayUUID}, nil
		}
		f.deployRepo.GetStatusRecordFunc = func(context.Context, gwmodels.Placement) (*gwmodels.DeploymentStatusRecord, error) {
			return &gwmodels.DeploymentStatusRecord{DeploymentID: &restoreID, Status: gwmodels.DeploymentStatusDeployed}, nil
		}
		f.deployRepo.GetWithStateFunc = func(string, string, string) (*gwmodels.Deployment, error) {
			return nil, errStoreDown
		}
		return f
	}

	t.Run("nothing to restore", func(t *testing.T) {
		f := newConfigFixture(t)
		f.svc.restorePriorDeployment(rollbackResource{proxyHandle: "updated-proxy"}, covOU)
		assert.Empty(t, f.proxyRepo.GetByIDCalls())
	})

	t.Run("an already deployed prior deployment still has the superseded one deleted", func(t *testing.T) {
		f := alreadyDeployed(t)
		f.svc.restorePriorDeployment(rollbackResource{
			proxyHandle: "updated-proxy", gatewayID: gatewayUUID.String(),
			restoreDeploymentID: restoreID, supersededDeploymentID: supersededID,
		}, covOU)
		require.Len(t, f.deployRepo.GetWithStateCalls(), 1)
		assert.Equal(t, supersededID.String(), f.deployRepo.GetWithStateCalls()[0].DeploymentID)
	})

	t.Run("no superseded deployment to delete", func(t *testing.T) {
		f := alreadyDeployed(t)
		f.svc.restorePriorDeployment(rollbackResource{
			proxyHandle: "updated-proxy", gatewayID: gatewayUUID.String(),
			restoreDeploymentID: restoreID, supersededDeploymentID: restoreID,
		}, covOU)
		assert.Empty(t, f.deployRepo.GetWithStateCalls())
	})
}

// A failed creation removes the configuration row it committed, and logs rather than fails when it cannot.
func TestCompensatingDeleteConfig(t *testing.T) {
	configUUID := uuid.New()

	t.Run("deletes the configuration", func(t *testing.T) {
		f := newConfigFixture(t)
		f.configRepo.DeleteFunc = func(context.Context, *gorm.DB, uuid.UUID, string) error { return nil }
		f.svc.processRollBack(context.Background(), nil, covOU, configUUID)
		require.Len(t, f.configRepo.DeleteCalls(), 1)
		assert.Equal(t, configUUID, f.configRepo.DeleteCalls()[0].ConfigUUID)
	})

	t.Run("a failed delete is only logged", func(t *testing.T) {
		f := newConfigFixture(t)
		f.configRepo.DeleteFunc = func(context.Context, *gorm.DB, uuid.UUID, string) error { return errStoreDown }
		f.svc.compensatingDeleteConfig(context.Background(), configUUID, covOU)
		assert.Len(t, f.configRepo.DeleteCalls(), 1)
	})
}
