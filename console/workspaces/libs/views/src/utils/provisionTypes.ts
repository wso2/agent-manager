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

export function displayProvisionTypes(provisionType?: string) {
  if (!provisionType) {
    return "Unknown";
  }
  switch (provisionType) {
    case "external":
      return "External";
    case "internal":
      return "Platform";
  }
}

export function displayAgentSubType(subType?: string) {
  switch (subType) {
    case "custom-api":
      return "Custom API";
    case "chat-api":
      return "Chat";
    case "a2a-agent":
      return "A2A";
  }
}

type AgentWithType = { agentType?: { type?: string; subType?: string } };

/** agentType.type is "external-agent-api" iff provisioning is external. */
export function isExternalAgent(agent?: AgentWithType) {
  return agent?.agentType?.type === "external-agent-api";
}

/** Any external agent can register an A2A card; a platform agent must be built as one. */
export function servesA2A(agent?: AgentWithType) {
  return isExternalAgent(agent) || agent?.agentType?.subType === "a2a-agent";
}
