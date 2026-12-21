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

/** The agent whose traces are read, by name. */
export interface TraceScope {
  organization: string;
  project: string;
  agent: string;
}

/** Where one agent's traces are read, and the IDs that name the agent there. */
export interface TraceSource {
  controllerUrl: string;
  projectId: string;
  agentId: string;
}

/** What reading one agent's traces needs; a backend session has no token to give. */
export type TraceAccess = TraceSource & { token?: string };

/** Gives the calls of one agent their access. */
export type TraceReader = () => Promise<TraceAccess>;
