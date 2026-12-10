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

export const GATEWAY_MANAGED_MESSAGES = {
  connection:
    "Connection settings are managed by the gateway that created this provider and are read-only here.",
  deployment:
    "Deployments are managed by the gateway that created this provider and are read-only here.",
  accessControl:
    "Access control is managed by the gateway that created this provider and is read-only here.",
  security:
    "Security settings are managed by the gateway that created this provider and are read-only here.",
  rateLimiting:
    "Rate limiting is managed by the gateway that created this provider and is read-only here.",
  guardrails:
    "Guardrails are managed by the gateway that created this provider and are read-only here.",
  provider: "This provider is managed by the gateway that created it.",
  providerEditable:
    "This provider is managed by the gateway that created it. You can edit its description and create API keys for it here.",
  deleteHint: "Remove it from the gateway that created it first.",
} as const;
