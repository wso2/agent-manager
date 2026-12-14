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

/** Where the gateway publishes a hosted A2A agent's two bindings, relative to the agent's URL. */
export interface A2ATransportPaths {
  jsonrpc: string;
  httpJson: string;
}

const A2A_DEFAULT_PATHS: A2ATransportPaths = { jsonrpc: "/rpc", httpJson: "/rest" };

/** An empty base path keeps the platform's /rpc and /rest; any other puts both bindings there. */
export const a2aTransportPaths = (basePath?: string): A2ATransportPaths => {
  const trimmed = basePath?.trim() ?? "";
  return trimmed === "" ? A2A_DEFAULT_PATHS : { jsonrpc: trimmed, httpJson: trimmed };
};

/**
 * The gateway matches the normalized request path, so it refuses a route prefix that is not
 * canonical: no trailing "/" (except "/" itself), no empty segments and no "." or ".." segments.
 * Empty means no base path.
 */
export const isCanonicalA2ABasePath = (value: string): boolean => {
  if (value === "" || value === "/") return true;
  const segments = value.slice(1).split("/");
  return value.startsWith("/") && segments.every((s) => s !== "" && s !== "." && s !== "..");
};

export const A2A_BASE_PATH_MESSAGE = "Base path must not end with / or contain empty or '.' segments";
