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

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
)

// rollbackResource tracks a proxy, its deployment, and API keys for cleanup
type rollbackResource struct {
	proxyHandle      string
	deploymentID     uuid.UUID
	proxyAPIKeyID    string // API key created for the proxy
	providerAPIKeyID string // API key name created for the provider
	providerUUID     string // UUID of the provider (needed to revoke the provider API key)
	// extraProviderKeys are the keys minted on a multi-provider proxy's additional providers.
	extraProviderKeys []providerKeyRef
	mappingKey        *gwmodels.EnvAgentModelMapping // env mapping to revert (HIGH-4, Scenario A only): config and environment
	oldProxyUUID      uuid.UUID                      // old proxy UUID to restore in the mapping on rollback (HIGH-4, Scenario A only)
	gatewayID         string                         // Gateway hosting deploymentID — required to undeploy before delete
	// AI application rollback fields — only set when EnsureAndBind created a new app.
	createdNewApp  bool
	appAgentID     string
	appProjectName string
	appEnvName     string
	// Set only by processEnvProxyUpdate (Scenario B): the proxy already existed
	// before this operation, so a later failure must restore its prior
	// configuration instead of deleting it outright.
	priorProxyConfig *gwmodels.LLMProxy
	// restoreDeploymentID is the deployment the proxy was on before a Scenario-B
	// redeploy (Scenario B only). The redeploy pointed the deployment_status row
	// at the new deployment, and the rollback points it back.
	restoreDeploymentID uuid.UUID
	// supersededDeploymentID is the deployment a Scenario-B redeploy created; the
	// rollback deletes it once restoreDeploymentID is current again.
	supersededDeploymentID uuid.UUID
}

// compensatingDeleteConfig performs a best-effort DELETE of the config row committed in Phase 1,
// when a later phase fails. CASCADE on EnvMappings/EnvVariables removes any partially-written rows.
func (s *agentConfigurationService) compensatingDeleteConfig(ctx context.Context, configUUID uuid.UUID, ouID string) {
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		return s.agentConfigRepo.Delete(ctx, tx, configUUID, ouID)
	}); err != nil {
		s.logger.Error("CRITICAL: Failed to compensate config creation - orphaned config record",
			"configUUID", configUUID, "ouID", ouID, "error", err, "action", "manual cleanup required")
	} else {
		s.logger.Info("Compensating delete of config record succeeded", "configUUID", configUUID)
	}
}

// undeployAndDeleteDeployment removes a deployment created during a failed
// operation. DeleteLLMProxyDeployment rejects deployments still in the
// Deployed state (ErrDeploymentIsDeployed), so an active deployment must be
// undeployed first — mirroring the post-success cleanup path in Update().
// gatewayID may be empty for older rollback resources that predate gateway
// tracking; the undeploy step is skipped in that case and only delete is
// attempted (best-effort, matching the rest of this rollback path).
func (s *agentConfigurationService) undeployAndDeleteDeployment(ctx context.Context, proxyHandle string, deploymentID uuid.UUID, gatewayID, ouID string) {
	if gatewayID != "" {
		if _, err := s.llmProxyDeploymentService.UndeployLLMProxyDeployment(ctx, proxyHandle, deploymentID.String(), gatewayID, ouID); err != nil &&
			!errors.Is(err, gwerr.ErrDeploymentNotActive) {
			s.logger.Error(
				"Failed to undeploy deployment during rollback",
				"proxyHandle", proxyHandle,
				"deploymentID", deploymentID,
				"error", err,
			)
		}
	}
	if err := s.llmProxyDeploymentService.DeleteLLMProxyDeployment(proxyHandle, deploymentID.String(), ouID); err != nil {
		s.logger.Error(
			"Failed to delete deployment during rollback",
			"proxyHandle", proxyHandle,
			"deploymentID", deploymentID,
			"error", err,
		)
	}
}

// restorePriorDeployment points the gateway back at res.restoreDeploymentID and deletes the deployment it
// replaced. The replaced one is kept when the restore fails, so the proxy is never left with nothing.
func (s *agentConfigurationService) restorePriorDeployment(res rollbackResource, ouID string) {
	if res.restoreDeploymentID == uuid.Nil {
		return
	}
	// A rollback runs whatever became of the request that started it.
	_, err := s.llmProxyDeploymentService.RestoreLLMProxyDeployment(
		context.Background(),
		res.proxyHandle, res.restoreDeploymentID.String(), res.gatewayID, ouID,
	)
	if err != nil && !errors.Is(err, gwerr.ErrDeploymentAlreadyDeployed) {
		s.logger.Error("Failed to restore prior deployment during rollback",
			"proxyHandle", res.proxyHandle, "deploymentID", res.restoreDeploymentID,
			"supersededDeploymentID", res.supersededDeploymentID, "error", err)
		return
	}
	outcome := "Restored prior deployment during rollback"
	if err != nil {
		outcome = "Prior deployment was already deployed during rollback"
	}
	s.logger.Info(outcome, "proxyHandle", res.proxyHandle, "deploymentID", res.restoreDeploymentID)

	if res.supersededDeploymentID == uuid.Nil || res.supersededDeploymentID == res.restoreDeploymentID {
		return
	}
	if err := s.llmProxyDeploymentService.DeleteLLMProxyDeployment(
		res.proxyHandle, res.supersededDeploymentID.String(), ouID,
	); err != nil {
		s.logger.Error("Failed to delete superseded deployment during rollback",
			"proxyHandle", res.proxyHandle, "deploymentID", res.supersededDeploymentID, "error", err)
	}
}

// rollbackProxies cleans up created proxies, deployments, and API keys on failure
func (s *agentConfigurationService) rollbackProxies(ctx context.Context, resources []rollbackResource, ouID string) {
	s.logger.Warn("Rolling back created proxies and API keys", "count", len(resources))

	// Track unique proxies to delete
	proxyHandles := make(map[string]bool)

	// Clean up each resource
	for _, res := range resources {
		// Revoke the proxy API key if one was created
		if res.proxyAPIKeyID != "" {
			if err := s.llmProxyAPIKeyService.RevokeAPIKey(ctx, ouID, res.proxyHandle, res.proxyAPIKeyID); err != nil {
				s.logger.Error(
					"Failed to revoke proxy API key during rollback",
					"proxyHandle", res.proxyHandle,
					"apiKeyID", res.proxyAPIKeyID,
					"error", err,
				)
			} else {
				s.logger.Info(
					"Revoked proxy API key during rollback",
					"proxyHandle", res.proxyHandle,
					"apiKeyID", res.proxyAPIKeyID,
				)
			}
		}

		// Delete the AI application only if this rollback resource was the one that
		// created it (i.e. it didn't exist before this operation).
		if res.createdNewApp {
			if err := s.aiApplicationService.Delete(ctx, ouID, res.appProjectName, res.appAgentID, res.appEnvName); err != nil {
				s.logger.Warn("Failed to delete AI application during rollback (best-effort)",
					"agentID", res.appAgentID, "envName", res.appEnvName, "error", err)
			}
		}

		// Undeploy deployment — only if a deployment was actually created.
		if res.proxyHandle != "" && res.deploymentID != uuid.Nil {
			s.undeployAndDeleteDeployment(ctx, res.proxyHandle, res.deploymentID, res.gatewayID, ouID)
		}

		// A proxy whose prior configuration is restored below keeps its new keys until the restore stops naming them.
		if res.priorProxyConfig == nil {
			s.revokeRollbackProviderKeys(ctx, ouID, res.extraProviderKeys)
		}

		// Revoke provider API key if one was created (CRIT-3).
		if res.providerAPIKeyID != "" && res.providerUUID != "" {
			if err := s.llmProviderAPIKeyService.RevokeAPIKey(ctx, ouID, res.providerUUID, res.providerAPIKeyID); err != nil {
				s.logger.Error(
					"Failed to revoke provider API key during rollback",
					"providerAPIKeyID", res.providerAPIKeyID,
					"providerUUID", res.providerUUID,
					"error", err,
				)
			} else {
				s.logger.Info(
					"Revoked provider API key during rollback",
					"providerAPIKeyID", res.providerAPIKeyID,
				)
			}
		}

		// Scenario B (in-place proxy update) rollback: the proxy pre-existed this
		// operation, so restore its prior configuration, then point the gateway back at
		// the old deployment without undeploying — the generic full-proxy teardown below
		// assumes the proxy was newly created.
		if res.priorProxyConfig != nil {
			if _, err := s.llmProxyService.Update(ctx, res.proxyHandle, ouID, res.priorProxyConfig); err != nil {
				s.logger.Error("Failed to restore prior proxy configuration during rollback",
					"proxyHandle", res.proxyHandle, "error", err)
			} else {
				s.logger.Info("Restored prior proxy configuration during rollback",
					"proxyHandle", res.proxyHandle)
				s.revokeRollbackProviderKeys(ctx, ouID, res.extraProviderKeys)
			}
			s.restorePriorDeployment(res, ouID)
			continue
		}

		if res.proxyHandle != "" {
			proxyHandles[res.proxyHandle] = true
		}
	}

	// Revert DB mappings for Scenario A BEFORE deleting the replacement proxy
	// below (HIGH-4): the mapping's llm_proxy_uuid FK still points at the new
	// proxy at this point (processEnvProviderChange already committed that
	// repoint), and fk_env_mapping_proxy is ON DELETE CASCADE — deleting the
	// new proxy first would cascade-delete the mapping row outright, leaving
	// the environment with no LLM mapping at all instead of one merely
	// pointing at the old proxy. Reverting first repoints the FK away from the
	// new proxy so its deletion below only removes the orphaned proxy row.
	for _, res := range resources {
		if res.mappingKey != nil && res.oldProxyUUID != uuid.Nil {
			revertErr := s.db.Transaction(func(tx *gorm.DB) error {
				result := tx.Model(&gwmodels.EnvAgentModelMapping{}).
					Where("config_id = ? AND environment_id = ?", res.mappingKey.ConfigUUID, res.mappingKey.EnvironmentUUID).
					Update("llm_proxy_id", res.oldProxyUUID)
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected == 0 {
					return fmt.Errorf("mapping %s/%s not found", res.mappingKey.ConfigUUID, res.mappingKey.EnvironmentUUID)
				}
				return nil
			})
			if revertErr != nil {
				s.logger.Error(
					"Failed to revert DB mapping to old proxy UUID during rollback — mapping may be dangling",
					"configUUID", res.mappingKey.ConfigUUID, "environmentUUID", res.mappingKey.EnvironmentUUID,
					"oldProxyUUID", res.oldProxyUUID,
					"error", revertErr,
				)
			}
		}
	}

	// Delete all unique proxies
	for handle := range proxyHandles {
		if err := s.llmProxyService.Delete(ctx, handle, ouID, s.llmProxyDeploymentService); err != nil {
			s.logger.Error(
				"Failed to delete proxy during rollback",
				"handle", handle,
				"error", err,
			)
		}
	}
}

func (s *agentConfigurationService) processRollBack(ctx context.Context, rollbackResources []rollbackResource, ouID string, configUUID uuid.UUID) {
	s.logger.Error("Rolling back created proxies and API keys", "count", len(rollbackResources))
	s.rollbackProxies(ctx, rollbackResources, ouID)
	s.compensatingDeleteConfig(ctx, configUUID, ouID)
	s.logger.Error("Rolled back created proxies and API keys", "count", len(rollbackResources))
}
