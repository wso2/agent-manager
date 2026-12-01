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

import { MCP_ACL_POLICY_NAME } from "@agent-management-platform/shared-component";

// Defined in shared-component, where Agent Runtime reads the same policy.
export const ACL_POLICY_NAME = MCP_ACL_POLICY_NAME;
export const AUTHENTICATION_POLICY_NAME = "mcp-auth";
export const AUTHORIZATION_POLICY_NAME = "mcp-authz";
export const REWRITE_POLICY_NAME = "mcp-rewrite";

export const MANAGED_MCP_POLICY_NAMES: readonly string[] = [
  ACL_POLICY_NAME,
  AUTHENTICATION_POLICY_NAME,
  AUTHORIZATION_POLICY_NAME,
  REWRITE_POLICY_NAME,
];
