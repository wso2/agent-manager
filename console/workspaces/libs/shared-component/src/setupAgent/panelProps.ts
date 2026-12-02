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

/**
 * Props for panels at PLUGIN_MOUNT_POINTS.setupAgentSteps. acp-core's Set up
 * agent drawer renders them after its API key step, for one agent and
 * environment; a panel for another agent or environment is a new one.
 */
export interface SetupAgentStepsPanelProps {
  orgName: string;
  projName: string;
  agentName: string;
  environment?: string;
  /** The key the drawer generated, null until then; panels never store it. */
  apiKey: string | null;
  /** The number of the panel's first step; the drawer's own steps come before. */
  firstStep: number;
}
