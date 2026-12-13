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

import type { ReturnToState } from "@agent-management-platform/views";
import type { DestinationAvailability } from "@agent-management-platform/types";

/**
 * A subscription being edited, carried to the destination page and back by
 * "Add & use" so nothing typed is lost while a destination is added.
 */
export interface SubscriptionDraft {
  name: string;
  description: string;
  eventTypes: string[];
  destinationId?: string;
  envMode: "all" | "selected";
  envs: string[];
  enabled: boolean;
  /** Where the subscription editor itself returns to. */
  from?: string;
}

/** Router state of the destination page when "Add & use" opens it. */
export interface DestinationPageState extends ReturnToState {
  subscriptionDraft?: SubscriptionDraft;
  /** Availability a destination added for a project starts with. */
  defaultAvailability?: { availability: DestinationAvailability; projects: string[] };
}

/** Router state of the subscription editor when it is returned to with a draft. */
export interface SubscriptionEditorState extends ReturnToState {
  subscriptionDraft?: SubscriptionDraft;
}
