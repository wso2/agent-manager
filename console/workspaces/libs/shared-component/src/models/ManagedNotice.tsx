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

import { Alert } from "@wso2/oxygen-ui";
import type { ManagedStatus } from "@agent-management-platform/types";
import { managedLockReason } from "../components/ManagedBadge";

interface ManagedNoticeProps {
  managed?: ManagedStatus;
}

/** The info note on a tab a module manages: who manages it, and how to change it. */
export function ManagedNotice({ managed }: ManagedNoticeProps) {
  if (!managed) return null;
  return <Alert severity="info">{managedLockReason(managed)}</Alert>;
}
