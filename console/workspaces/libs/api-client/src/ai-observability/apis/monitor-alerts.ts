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

import { httpDELETE, httpGET, httpPUT, SERVICE_BASE } from "../../shared/utils";
import type {
  MonitorAlertPathParams,
  MonitorAlertRequest,
  MonitorAlertResponse,
} from "@agent-management-platform/types";

async function tokenOf(getToken?: () => Promise<string>) {
  return getToken ? await getToken() : undefined;
}


function monitorAlertPath(params: MonitorAlertPathParams): string {
  const { orgName, projName, agentName, monitorName } = params;
  if (!projName || !agentName || !monitorName) {
    throw new Error("projName, agentName and monitorName are required");
  }
  return `${SERVICE_BASE}/orgs/${encodeURIComponent(orgName ?? "default")}` +
    `/projects/${encodeURIComponent(projName)}/agents/${encodeURIComponent(agentName)}` +
    `/monitors/${encodeURIComponent(monitorName)}/alerting`;
}

export async function getMonitorAlert(
  params: MonitorAlertPathParams,
  getToken?: () => Promise<string>,
): Promise<MonitorAlertResponse> {
  const token = await tokenOf(getToken);
  const res = await httpGET(monitorAlertPath(params), { token });
  const data = await res.json();
  return data;
}

export async function putMonitorAlert(
  params: MonitorAlertPathParams,
  body: MonitorAlertRequest,
  getToken?: () => Promise<string>,
): Promise<MonitorAlertResponse> {
  const token = await tokenOf(getToken);
  const res = await httpPUT(monitorAlertPath(params), body, { token });
  const data = await res.json();
  return data;
}

export async function deleteMonitorAlert(
  params: MonitorAlertPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const token = await tokenOf(getToken);
  await httpDELETE(monitorAlertPath(params), { token });
}
