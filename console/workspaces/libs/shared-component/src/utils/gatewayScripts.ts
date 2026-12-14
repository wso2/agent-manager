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

import { globalConfig } from "@agent-management-platform/types";
import { getAmpVersion } from "./releaseRef";

/**
 * Agent Manager release version without the leading "v", for contexts that need
 * bare semver — e.g. a Helm chart version (OCI tags are plain semver like
 * "2.0.0-rc4", not "v2.0.0-rc4"). Empty when the version is not injected (dev).
 */
export function getAmpVersionHelm(): string {
  const v = getAmpVersion();
  return v.startsWith("v") ? v.slice(1) : v;
}

/**
 * Private registry the platform was installed from, as a host and path prefix
 * (e.g. "registry.example.com/my-project"). Empty for the public registry, where
 * the generated commands keep the scripts' own public defaults.
 */
export function getAmpRegistry(): string {
  return globalConfig.ampRegistry?.trim().replace(/\/+$/, "") || "";
}

/** Helm chart registry of a private install; `<registry>/helm-charts` when not configured. */
export function getAmpChartRegistry(): string {
  const configured = globalConfig.ampChartRegistry?.trim().replace(/\/+$/, "");
  if (configured) return configured;
  const registry = getAmpRegistry();
  return registry ? `${registry}/helm-charts` : "";
}

/**
 * Version of the installed Agent Manager chart, which a gateway of your own
 * installs from too (in mode gateway). An update moves it past the release version
 * (2.0.0-u1 against 2.0.0), so it is preferred over AMP_VERSION when injected.
 */
export function getInstalledChartVersion(): string {
  return globalConfig.chartVersion?.trim() || getAmpVersionHelm();
}

/** Quote a value as one POSIX shell word without evaluating metacharacters. */
export function shellQuote(value: string): string {
  return `'${value.replace(/'/g, `'"'"'`)}'`;
}

const DEFAULT_AGENT_MANAGER_URL = "http://api.amp.localhost:8080";

/** Slash stripped because the scripts append /api/v1. */
export function getAgentManagerUrl(): string {
  const url = globalConfig.apiBaseUrl?.trim().replace(/\/+$/, "");
  return url || DEFAULT_AGENT_MANAGER_URL;
}
