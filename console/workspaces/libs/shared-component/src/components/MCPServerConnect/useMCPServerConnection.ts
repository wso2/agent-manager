/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

import { useEffect, useMemo, useRef, useState } from "react";
import { useFetchMCPServerInfo } from "@agent-management-platform/api-client";
import type { MCPServerInfoFetchResponse, UpstreamAuth } from "@agent-management-platform/types";
import { getErrorMessage } from "../../utils/errorHelpers";

export const SAMPLE_MCP_SERVER_URL =
  "https://db720294-98fd-40f4-85a1-cc6a3b65bc9a-prod.e1-us-east-azure.choreoapis.dev/godzilla/mcp-everything-server/v1.0/mcp";

/**
 * How an MCP server is reached (its URL and credential header) and what it reported when
 * fetched. Fetching needs mcp_server:create.
 */
export function useMCPServerConnection(
  orgId: string,
  onFetched?: (info: MCPServerInfoFetchResponse) => void,
) {
  const { mutateAsync, isPending } = useFetchMCPServerInfo();
  const [url, setUrl] = useState("");
  const [authHeader, setAuthHeader] = useState("");
  const [authValue, setAuthValue] = useState("");
  const [info, setInfo] = useState<MCPServerInfoFetchResponse | null>(null);
  const [fetchError, setFetchError] = useState<string | null>(null);

  const auth = useMemo<UpstreamAuth | undefined>(() => {
    const header = authHeader.trim();
    return header ? { type: "api-key", header, value: authValue.trim() } : undefined;
  }, [authHeader, authValue]);

  const upstream = useMemo(() => ({ url: url.trim(), ...(auth ? { auth } : {}) }), [url, auth]);

  // The latest fetch. A newer one, a change to what it sends, or leaving the page aborts it:
  // its info may be for another URL or credential, and the API lets a user run only a few at
  // once, so one left running could have the next refused.
  const probe = useRef<AbortController | null>(null);
  useEffect(() => () => probe.current?.abort(), []);

  // A change to where or how the server is reached makes the fetched info stale.
  const change = (set: (value: string) => void) => (value: string) => {
    probe.current?.abort();
    set(value);
    setInfo(null);
    setFetchError(null);
  };

  const fetchFrom = async (target: string, sendAuth: boolean) => {
    probe.current?.abort();
    const controller = new AbortController();
    probe.current = controller;
    setFetchError(null);
    try {
      const result = await mutateAsync({
        params: { orgName: orgId },
        body: { url: target.trim(), ...(sendAuth && auth ? { auth } : {}) },
        signal: controller.signal,
      });
      if (controller.signal.aborted) return;
      setInfo(result);
      onFetched?.(result);
    } catch (error) {
      if (controller.signal.aborted) return;
      setInfo(null);
      setFetchError(getErrorMessage(error));
    }
  };

  return {
    url,
    setUrl: change(setUrl),
    authHeader,
    setAuthHeader: change(setAuthHeader),
    authValue,
    setAuthValue: change(setAuthValue),
    /** The upstream to save: the URL, with the credential when a header is set. */
    upstream,
    info,
    fetchError,
    isFetching: isPending,
    isDirty: Boolean(url || authHeader || authValue),
    fetchInfo: () => fetchFrom(url, true),
    fetchSample: () => {
      // Never send the user's credential to the sample host.
      change(setUrl)(SAMPLE_MCP_SERVER_URL);
      setAuthHeader("");
      setAuthValue("");
      return fetchFrom(SAMPLE_MCP_SERVER_URL, false);
    },
  };
}

export type MCPServerConnection = ReturnType<typeof useMCPServerConnection>;
