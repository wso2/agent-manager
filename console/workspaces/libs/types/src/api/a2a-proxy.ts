/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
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

import { type AgentCardPathParams } from './agent-card';
import { type DocumentMetadata, type ListQuery, type OrgProjPathParams } from './common';

/** The agent's deployment status on the environment's ingress gateway. */
export type A2AProxyStatus = 'DEPLOYING' | 'DEPLOYED' | 'UNDEPLOYING' | 'UNDEPLOYED' | 'FAILED';

export interface A2AProxyUpstreamAuth {
  header: string;
  /** Omit to keep the stored secret. Never returned by the API. */
  value?: string;
}

export interface A2AProxySpec {
  /** The agent the proxy fronts; equal to metadata.name. */
  agent: string;
  /** The agent's display name. Read-only. */
  displayName?: string;
  protocol?: 'a2a';
  /** No auth clears the stored credential; a header alone keeps its secret. */
  upstream?: { auth?: A2AProxyUpstreamAuth };
}

export interface A2AProxyDocumentStatus {
  state: A2AProxyStatus;
  /** Why the state is what it is: a gateway error, what a deploy waits for, or no gateway. */
  reason?: string;
  /** Base URL on the ingress gateway, serving the card once DEPLOYED. Absent with no gateway. */
  gatewayUrl?: string;
  updateTimestamp?: string;
}

/** An agent's A2A proxy, named after the agent; the GET returns upstream.auth.header only. */
export interface A2AProxy {
  apiVersion: 'ai-control-plane.choreolabs.com/v1';
  kind: 'A2aProxy';
  metadata: DocumentMetadata;
  spec: A2AProxySpec;
  status?: A2AProxyDocumentStatus;
}

export interface A2AProxyListResponse {
  count: number;
  list: A2AProxy[];
  pagination: { offset: number; limit: number; total: number };
}

export type ListA2AProxiesQuery = ListQuery;

/** A routing save: omitting upstreamAuth clears the stored credential. */
export interface SetA2AProxyRequest {
  upstreamAuth?: A2AProxyUpstreamAuth;
}

export type A2AProxyPathParams = AgentCardPathParams;
export type ListA2AProxiesPathParams = OrgProjPathParams;

/** The header the gateway adds upstream; non-empty means a secret is stored. */
export const a2aProxyAuthHeader = (proxy?: A2AProxy): string => proxy?.spec.upstream?.auth?.header ?? '';
