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

import { useCallback, useMemo } from "react";
import { type QueryClient, useQueryClient } from "@tanstack/react-query";
import { useAuthHooks } from "@agent-management-platform/auth";
import { agentFromDocument, getAgent } from "../../acp-core/apis/agents";
import { getProject } from "../../acp-core/apis/projects";
import { getAgentSetup } from "../apis/setup";
import type { TraceReader, TraceScope } from "../apis/traceAccess";

/**
 * IDs are looked up again once 8 seconds old, as the app's queries are; the
 * query reading the traces retries.
 */
const CACHED = { staleTime: 8000, retry: false } as const;

/**
 * The project's ID and observability-controller's URL, sharing the cache of useGetProject and
 * useAgentSetup.
 */
async function projectSource(
  queryClient: QueryClient,
  getToken: () => Promise<string>,
  scope: { organization: string; project: string },
): Promise<{ projectId?: string; controllerUrl?: string }> {
  const projectParams = { orgName: scope.organization, projName: scope.project };
  const [project, setup] = await Promise.all([
    queryClient.fetchQuery({
      queryKey: ["project", projectParams],
      queryFn: () => getProject(projectParams, getToken),
      ...CACHED,
    }),
    queryClient.fetchQuery({
      queryKey: ["observability-setup"],
      queryFn: () => getAgentSetup(getToken),
      ...CACHED,
    }),
  ]);
  return { projectId: project.metadata.uid, controllerUrl: setup.controllerUrl };
}

/** What the reader gives, once every part of it is known. */
async function access(
  { projectId, controllerUrl }: { projectId?: string; controllerUrl?: string },
  agentId: string | undefined,
  getToken: () => Promise<string>,
) {
  if (!projectId || !agentId || !controllerUrl) {
    throw new Error(
      "The project or the agent has no ID, or the observability module gave no observability-controller URL",
    );
  }
  return { controllerUrl, projectId, agentId, token: await getToken() };
}

/** Readers of agents' traces, with the signed-in user's token. */
export function useTraceReaders(): (scope: TraceScope) => TraceReader {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useCallback(
    (scope: TraceScope) => async () => {
      const agentParams = {
        orgName: scope.organization,
        projName: scope.project,
        agentName: scope.agent,
      };
      // The same query as useGetAgent, to share its cache.
      const [source, agent] = await Promise.all([
        projectSource(queryClient, getToken, scope),
        queryClient.fetchQuery({
          queryKey: ["agent", agentParams],
          queryFn: async () => agentFromDocument(await getAgent(agentParams, getToken)),
          ...CACHED,
        }),
      ]);
      return access(source, agent.uuid, getToken);
    },
    [getToken, queryClient],
  );
}

/** Readers of agents' traces by agent ID, as a monitor gives it; only the project is looked up. */
export function useTraceReadersById(): (
  scope: { organization: string; project: string; agentId: string },
) => TraceReader {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useCallback(
    (scope) => async () =>
      access(await projectSource(queryClient, getToken, scope), scope.agentId, getToken),
    [getToken, queryClient],
  );
}

/** A reader of scope's traces; it refuses while scope is incomplete. */
export function useTraceReader(scope: Partial<TraceScope> | undefined): TraceReader {
  const readerFor = useTraceReaders();
  const { organization, project, agent } = scope ?? {};
  return useMemo(
    () =>
      organization && project && agent
        ? readerFor({ organization, project, agent })
        : () => Promise.reject(new Error("Missing required parameters")),
    [readerFor, organization, project, agent],
  );
}
