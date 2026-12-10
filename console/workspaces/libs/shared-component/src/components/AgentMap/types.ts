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

import type { ReactNode } from "react";

/** An endpoint the agent serves, e.g. `{ binding: "JSON-RPC", url: "http://…/rpc" }`. */
export interface AgentMapInterface {
  /** Unique within the map; defaults to the URL. */
  id?: string;
  /** Protocol binding shown as a chip, e.g. JSON-RPC, HTTP+JSON, gRPC. */
  binding?: string;
  url: string;
}

/** Something the agent can do, from its agent card. */
export interface AgentMapSkill {
  /** Unique within the map; defaults to the name. */
  id?: string;
  name: string;
}

/** An LLM provider, Model or MCP server the agent uses. */
export interface AgentMapResource {
  /** Unique within its group. */
  id: string;
  name: string;
  /** Second line, e.g. the provider ("OpenAI") or "4 tools". */
  subtitle?: string;
  /** Logo URL; falls back to the name's initial on `avatarColor`. */
  avatarSrc?: string;
  /** Background for the initial when there is no logo (theme token or CSS color). */
  avatarColor?: string;
  /** Icon drawn instead of the initial when there is no logo, e.g. for a Model. */
  avatarIcon?: ReactNode;
  /** Opens the resource; the node is clickable when set. */
  onClick?: () => void;
}

export interface AgentMapAgent {
  name: string;
  /** Second line, e.g. "External · A2A". */
  subtitle?: string;
}

/** Everything the map draws; the component lays it out itself. */
export interface AgentMapData {
  agent: AgentMapAgent;
  interfaces?: AgentMapInterface[];
  skills?: AgentMapSkill[];
  /** LLM providers the agent calls directly. */
  models?: AgentMapResource[];
  /**
   * Models (the organization's Models, served by the AI gateway) the agent calls. Drawn in one
   * Models group with the LLM providers, after them; the group's limit covers both.
   */
  gatewayModels?: AgentMapResource[];
  mcpServers?: AgentMapResource[];
}

/** What the map offers to add; each adds an "Add" node to its group when set. */
export interface AgentMapAddActions {
  /** The Models group's one Add: an LLM provider or a Model. */
  onAddModel?: () => void;
  /** Used for that Add when onAddModel isn't set. */
  onAddGatewayModel?: () => void;
  onAddMcpServer?: () => void;
  /**
   * Adds an "add" row to the interfaces: in their place when there are none, else below
   * them.
   */
  onAddInterface?: () => void;
  /**
   * Label of that row. Defaults to "Register agent card URL" when there are no
   * interfaces, else "Add interface".
   */
  addInterfaceLabel?: string;
}

/** A list on the map that can fold into a "+N" node and open in full. */
export type AgentMapListKind = "interfaces" | "skills" | "models" | "tools";
