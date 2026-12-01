/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs LLC licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { useQueryClient } from '@tanstack/react-query';
import {
  updateAgentDeploySettings,
  listAgentDeployments,
  getAgentConfigurations,
  listEnvironments,
  getEnvironment,
} from '../apis/deployments';
import { useAuthHooks } from '@agent-management-platform/auth';
import type {
  UpdateAgentDeploySettingsPathParams,
  UpdateAgentDeploySettingsRequest,
  DeploymentListResponse,
  ListAgentDeploymentsPathParams,
  EnvironmentQuery,
  GetAgentConfigurationsPathParams,
  ConfigurationResponse,
  ListEnvironmentsPathParams,
  EnvironmentListResponse,
  GetEnvironmentPathParams,
  DeploymentDetailsResponse,
  Environment,
} from '@agent-management-platform/types';
import { POLL_INTERVAL } from '../../shared/utils';
import { useApiMutation, useApiQuery } from '../../shared/react-query-notifications';
import { invalidateA2AQueries } from './a2a-query-keys';

export function useUpdateAgentDeploySettings() {
  const queryClient = useQueryClient();
  const { getToken } = useAuthHooks();
  return useApiMutation<void, unknown,
  { params: UpdateAgentDeploySettingsPathParams; body: UpdateAgentDeploySettingsRequest }>({
    action: { verb: 'update', target: 'deploy settings' },
    // In mutationFn, since onSuccess is not awaited; A2A settings re-queue the proxy publish.
    mutationFn: async ({ params, body }) => {
      await updateAgentDeploySettings(params, body, getToken);
      await invalidateA2AQueries(queryClient, { ...params, envId: body.environmentName });
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['agent'] });
      queryClient.invalidateQueries({ queryKey: ['agent-configurations'] });
      queryClient.invalidateQueries({ queryKey: ['agent-deployments'] });
    },
  });
}

export function useListAgentDeployments(
  params: ListAgentDeploymentsPathParams, 
  options?: { enabled?: boolean }
) {
  const { getToken } = useAuthHooks();
  
  return useApiQuery<DeploymentListResponse>({
    queryKey: ['agent-deployments', params.orgName, params.projName, params.agentName],
    queryFn: () => listAgentDeployments(params, getToken),
    // The caller's flag can only narrow this: it never sends a request without the agent's path.
    enabled:
      (options?.enabled ?? true) && !!params.orgName && !!params.projName && !!params.agentName,
    refetchInterval: (queryState) => {
      // Check if any deployment is in progress
      const hasInProgressDeployment = 
        queryState?.state?.data && 
        Object.values(queryState.state.data).some(
          (deployment: DeploymentDetailsResponse) => 
            deployment.status === 'in-progress'
        );
      return hasInProgressDeployment ? POLL_INTERVAL : false;
    },
  });
}

export function useGetAgentConfigurations
(params: GetAgentConfigurationsPathParams, query: EnvironmentQuery) {
  const { getToken } = useAuthHooks();
  return useApiQuery<ConfigurationResponse>({
    queryKey: ['agent-configurations', params, query],
    queryFn: () => getAgentConfigurations(params, query, getToken),
    enabled: !!params.orgName && !!params.projName && !!params.agentName && !!query.environment,
  });
}

// Environments are fetched in every mode: pages need the real environment
// UUID (MCP proxy bindings, LLM provider filters), and only this API returns
// it. In single-environment mode the service returns just "default".
export function useListEnvironments(params: ListEnvironmentsPathParams) {
  const { getToken } = useAuthHooks();
  return useApiQuery<EnvironmentListResponse>({
    queryKey: ['environments', params],
    queryFn: () => listEnvironments(params, getToken),
    enabled: !!params.orgName,
  });
}

export function useGetEnvironment(params: GetEnvironmentPathParams) {
  const { getToken } = useAuthHooks();
  return useApiQuery<Environment>({
    queryKey: ['environment', params],
    queryFn: () => getEnvironment(params, getToken),
    enabled: !!params.orgName && !!params.envName,
  });
}

