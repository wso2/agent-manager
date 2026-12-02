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

import { useCallback, useEffect, useMemo } from "react";
import { useAuthHooks } from "@agent-management-platform/auth";
import {
  mintReadToken,
  ReadTokenCache,
  type ReadTokenSource,
  type TraceScope,
} from "../apis/readToken";

// The session's read tokens, minted with the latest sign-in's token. owner is
// the signed-in user and their organization; tokens of an earlier owner are
// dropped.
let mintWith: (() => Promise<string>) | undefined;
let owner = "";
const readTokens = new ReadTokenCache((scope) => mintReadToken(scope, mintWith));

function own(next: string, getToken: () => Promise<string>): void {
  mintWith = getToken;
  if (next !== owner) {
    readTokens.clear();
    owner = next;
  }
}

/**
 * Read token sources for agents' traces. Read tokens are kept in memory only,
 * renewed silently, and all dropped on sign-out and when the signed-in user
 * or their organization changes.
 */
export function useReadTokens(): (scope: TraceScope) => ReadTokenSource {
  const { getToken, isAuthenticated, userInfo } = useAuthHooks();
  const user = isAuthenticated
    ? `${userInfo?.sub ?? userInfo?.username ?? ""}@${userInfo?.orgId ?? userInfo?.orgHandle ?? ""}`
    : "";

  useEffect(() => {
    own(user, getToken);
  }, [user, getToken]);

  return useCallback(
    (scope: TraceScope) => (renew?: boolean) => {
      if (!user) return Promise.reject(new Error("Sign in to read traces"));
      own(user, getToken);
      return readTokens.get(scope, renew);
    },
    [user, getToken],
  );
}

/** A read token source for scope's agent; it refuses while scope is incomplete. */
export function useReadToken(scope: Partial<TraceScope> | undefined): ReadTokenSource {
  const sourceFor = useReadTokens();
  const { organization, project, agent, environment } = scope ?? {};
  return useMemo(
    () =>
      organization && project && agent
        ? sourceFor({ organization, project, agent, environment })
        : () => Promise.reject(new Error("Missing required parameters")),
    [sourceFor, organization, project, agent, environment],
  );
}
