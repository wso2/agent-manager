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

/** A logo, or a name's initial on a colour when there is none. */
export interface AgentMapAvatar {
  name: string;
  avatarSrc?: string;
  avatarColor?: string;
}

/** An LLM provider or MCP server the agent uses. */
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
  /**
   * Logos drawn overlapping in place of the resource's own when it stands for several, e.g.
   * every provider an LLM routes to. Each is named when it is hovered.
   */
  avatars?: AgentMapAvatar[];
  /** Opens the resource; the node is clickable when set. */
  onClick?: () => void;
}

export interface AgentMapAgent {
  name: string;
  /** Second line, e.g. "External · A2A". */
  subtitle?: string;
  /** Name of the provider that identifies this agent, when identity is configured. */
  identityProviderName?: string;
}

/** Everything the map draws; the component lays it out itself. */
export interface AgentMapData {
  agent: AgentMapAgent;
  interfaces?: AgentMapInterface[];
  skills?: AgentMapSkill[];
  models?: AgentMapResource[];
  mcpServers?: AgentMapResource[];
}

/** What the map offers to add; each adds an "Add" node to its group when set. */
export interface AgentMapAddActions {
  onAddModel?: () => void;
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
