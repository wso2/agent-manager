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

import { useCallback } from "react";
import { useCreateMCPProxy } from "@agent-management-platform/api-client";
import type { MCPProxy } from "@agent-management-platform/types";
import { newProxyEndpoint } from "./mcpEndpoints";
import { generatedProxyName, randomNameSuffix } from "./proxyName";

const DEFAULT_PROXY_VERSION = "1.0.0";
const SEMVER = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z-.]+)?(?:\+[0-9A-Za-z-.]+)?$/;

function toHandle(value: string): string {
  return value
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
}

/** "v1.2.0" → "1.2.0"; anything that is not a semantic version falls back to 1.0.0. */
function proxyVersion(serverVersion?: string) {
  const v = serverVersion?.trim().replace(/^v/i, "") ?? "";
  return SEMVER.test(v) ? v : DEFAULT_PROXY_VERSION;
}

/**
 * Creates an MCP server's proxy on the picked gateways: the server's handle, a generated name.
 * The proxy must live where its server does: projectId is the server's project, if it has one.
 */
export function useCreateServerProxy(orgId: string, projectId?: string) {
  // mutateAsync is stable across renders, unlike the mutation object.
  const { mutateAsync, isPending } = useCreateMCPProxy();
  const createServerProxy = useCallback(
    async (server: { id: string; name: string; version?: string }, gateways: string[]) => {
      const name = generatedProxyName(server.name, randomNameSuffix());
      // The API refuses any handle but the server's.
      const id = server.id;
      const body: MCPProxy = {
        id,
        name,
        version: proxyVersion(server.version),
        // A project proxy's context is already served under its project.
        context: `${projectId ? "/" : "/default/"}${toHandle(name)}`,
        mcpServer: server.id,
        projectName: projectId,
        endpoints: [newProxyEndpoint(gateways)],
      };
      await mutateAsync({ params: { orgName: orgId }, body });
      return id;
    },
    [mutateAsync, orgId, projectId],
  );
  return { createServerProxy, isPending };
}
