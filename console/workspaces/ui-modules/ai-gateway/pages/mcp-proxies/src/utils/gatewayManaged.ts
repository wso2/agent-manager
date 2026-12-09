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
  overview: "This MCP server is managed by the gateway that created it.",
  overviewEditable:
    "This MCP server is managed by the gateway that created it. You can edit its description here.",
  connection:
    "Connection settings are managed by the gateway that created this MCP server and are read-only here.",
  tools:
    "Tools are managed by the gateway that created this MCP server and are read-only here.",
  security:
    "Security settings are managed by the gateway that created this MCP server and are read-only here.",
  rewrite:
    "URL rewriting is managed by the gateway that created this MCP server and is read-only here.",
  policies:
    "Policies are managed by the gateway that created this MCP server and are read-only here.",
  subscriptionPlans:
    "Subscription plans are enforced by the gateway that created this MCP server and are read-only here.",
  edit: "This MCP server was created on a gateway. Its endpoint and environments are managed there; only the description can be edited here.",
  deleteHint: "Remove it from the gateway that created it first.",
} as const;
