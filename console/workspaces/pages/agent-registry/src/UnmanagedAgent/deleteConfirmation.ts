/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import type { ConfirmationEvent } from "@agent-management-platform/shared-component";

// Shared by the agent's page and the registry list, so a delete reads the same everywhere.

/** Confirms deleting one unmanaged agent. */
export function deleteAgentConfirmation(name: string, onConfirm: () => void): ConfirmationEvent {
  return {
    title: `Delete ${name}?`,
    description:
      "The agent and its evidence are deleted from Agent Manager. The scans that found it " +
      "keep only its name and source. Nothing changes on the platform or repository, so a " +
      "later scan or inventory file lists it again as a new agent if it is still there.",
    confirmButtonText: "Delete",
    confirmButtonColor: "error",
    onConfirm,
  };
}

/** Confirms deleting the unmanaged agents selected in the registry list. */
export function deleteAgentsConfirmation(count: number, onConfirm: () => void): ConfirmationEvent {
  return {
    title: `Delete ${count} unmanaged ${count === 1 ? "agent" : "agents"}?`,
    description:
      "The agents and their evidence are deleted from Agent Manager. The scans that found " +
      "them keep only their names and sources. Nothing changes on the platforms or " +
      "repositories, so a later scan or inventory file lists an agent again as a new agent " +
      "if it is still there.",
    confirmButtonText: "Delete",
    confirmButtonColor: "error",
    onConfirm,
  };
}
