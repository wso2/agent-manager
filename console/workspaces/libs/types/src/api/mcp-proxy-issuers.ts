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

import type { DocumentMetadata, OrgPathParams } from "./common";
export interface MCPProxyIssuerClaim {
  claim: string;
  values: string[];
}
export interface MCPProxyIssuerTool {
  name: string;
  claims: MCPProxyIssuerClaim[];
}
export interface MCPProxyIssuerSpec {
  issuer?: string;
  audience?: string | null;
  tools?: MCPProxyIssuerTool[];
}
export interface MCPProxyIssuerDocument {
  apiVersion: "ai-control-plane.choreolabs.com/v1";
  kind: "MCPProxyIssuer";
  metadata: DocumentMetadata;
  spec: MCPProxyIssuerSpec;
  status?: {
    revision?: string;
    trusted?: boolean;
    connectedAgents?: { name: string; project?: string }[];
    effectiveAudiences?: { environment: string; audience: string }[];
    tools?: { name: string; access: "open" | "restricted" }[];
  };
}
export interface MCPProxyIssuerListResponse {
  count?: number;
  externalAuthConfigured?: boolean;
  list: MCPProxyIssuerDocument[];
}
export type MCPProxyIssuersPathParams = OrgPathParams & {
  proxyId: string | undefined;
};
export type MCPProxyIssuerPathParams = MCPProxyIssuersPathParams & {
  issuerId: string | undefined;
};
