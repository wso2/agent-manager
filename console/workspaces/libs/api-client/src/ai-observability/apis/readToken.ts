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

import type { ReadToken } from "@agent-management-platform/types";
import { httpPOST, SERVICE_BASE } from "../../shared/utils";

/** The agent, and optionally its environment, whose traces a read token reads. */
export interface TraceScope {
  organization: string;
  project: string;
  agent: string;
  environment?: string;
}

/** A read token for the calls' agent; with renew, a newly minted one. */
export type ReadTokenSource = (renew?: boolean) => Promise<ReadToken>;

/** Mints a read token for one agent's traces from the observability module. */
export async function mintReadToken(
  scope: TraceScope,
  getToken?: () => Promise<string>,
): Promise<ReadToken> {
  const token = getToken ? await getToken() : undefined;
  const body = {
    project: scope.project,
    agent: scope.agent,
    ...(scope.environment ? { environment: scope.environment } : {}),
  };
  const res = await httpPOST(`${SERVICE_BASE}/observability/read-token`, body, { token });
  return res.json();
}

/** Renewal point: two-thirds of the way from minting to expiry. */
const RENEW_AT = 2 / 3;

/**
 * A token's lifetime in milliseconds, from its own iat and exp claims, so a
 * browser clock set differently from the server's doesn't shorten it; 0 when
 * the token doesn't say.
 */
export function tokenLifetime(token: string): number {
  try {
    const payload = token.split(".")[1] ?? "";
    const json = atob(payload.replace(/-/g, "+").replace(/_/g, "/"));
    const { iat, exp } = JSON.parse(json) as { iat?: unknown; exp?: unknown };
    if (typeof iat !== "number" || typeof exp !== "number" || exp <= iat) return 0;
    return (exp - iat) * 1000;
  } catch {
    return 0;
  }
}

interface Kept {
  token: ReadToken;
  renewAt: number;
}

/**
 * Read tokens, in memory only, one per organization, project, agent and
 * environment. A token is reused until two-thirds of its lifetime, counted
 * from when it arrived, and then minted again; concurrent calls for one scope
 * share one mint. clear drops them all, and a mint in flight when it runs is
 * not kept.
 */
export class ReadTokenCache {
  private kept = new Map<string, Kept>();

  private minting = new Map<string, Promise<ReadToken>>();

  private generation = 0;

  constructor(
    private readonly mint: (scope: TraceScope) => Promise<ReadToken>,
    private readonly now: () => number = () => Date.now(),
  ) {}

  /** A live read token for scope; with renew, a newly minted one. */
  get(scope: TraceScope, renew = false): Promise<ReadToken> {
    const key = scopeKey(scope);
    const kept = this.kept.get(key);
    if (!renew && kept && this.now() < kept.renewAt) return Promise.resolve(kept.token);
    const inFlight = this.minting.get(key);
    if (inFlight) return inFlight;
    const generation = this.generation;
    const minting = this.mint(scope)
      .then((token) => {
        if (generation === this.generation) {
          const renewAt = this.now() + tokenLifetime(token.token) * RENEW_AT;
          this.kept.set(key, { token, renewAt });
        }
        return token;
      })
      .finally(() => {
        if (this.minting.get(key) === minting) this.minting.delete(key);
      });
    this.minting.set(key, minting);
    return minting;
  }

  /** Drops every token, as on sign-out and organization switch. */
  clear(): void {
    this.generation += 1;
    this.kept.clear();
    this.minting.clear();
  }
}

function scopeKey(scope: TraceScope): string {
  return JSON.stringify([scope.organization, scope.project, scope.agent, scope.environment ?? ""]);
}
