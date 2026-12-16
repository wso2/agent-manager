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

import type { ManagedStatus } from "@agent-management-platform/types";
import { managedLockReason } from "../../components/ManagedBadge";

/** A Model or endpoint document, as far as its managed status goes. */
interface ManagedDocument {
  status?: { managed?: ManagedStatus };
}

/**
 * True for a Model or endpoint a module manages, such as one created on a gateway and pushed
 * here: only its description changes here, and it can't be deleted until released.
 */
export const isGatewayManaged = (doc: ManagedDocument | undefined): boolean =>
  Boolean(doc?.status?.managed);

/** The core refuses to delete a managed Model or endpoint (409 MANAGED_BY_MODULE). */
export const importDeleteBlocked = isGatewayManaged;

/** Why the document can't be changed here, for tooltips and notes; "" when it can. */
export const managedReason = (doc: ManagedDocument | undefined): string =>
  doc?.status?.managed ? managedLockReason(doc.status.managed) : "";
