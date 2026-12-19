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

/** The first request an MCP client sends: the server refuses any other until a session starts. */
const INITIALIZE_BODY = JSON.stringify({
  jsonrpc: "2.0",
  id: 1,
  method: "initialize",
  params: {
    protocolVersion: "2025-06-18",
    capabilities: {},
    clientInfo: { name: "curl", version: "1.0" },
  },
});

/**
 * A cURL command that calls an MCP server's `initialize` over streamable HTTP, sending the
 * given header lines (each `  --header "Name: value"`) after the content headers.
 */
export function mcpInitializeCurl(
  url: string | undefined,
  headerLines: readonly string[] = [],
): string {
  return [
    `curl -N ${url || "<endpoint-url>"}`,
    `  --header "Content-Type: application/json"`,
    `  --header "Accept: application/json, text/event-stream"`,
    ...headerLines,
    `  --data '${INITIALIZE_BODY}'`,
  ].join(" \\\n");
}
