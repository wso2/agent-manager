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

import { QueryClient } from "@tanstack/react-query";
import { describe, expect, it, vi } from "vitest";
import { agentCardQueryKey, invalidateA2AQueries } from "./a2a-query-keys";

describe("invalidateA2AQueries", () => {
  it("refetches the card, the proxy, the proxy lists and the agent's AI Hub publications", async () => {
    const client = new QueryClient();
    const spy = vi.spyOn(client, "invalidateQueries");
    const params = { orgName: "acme", projName: "finance", agentName: "triage", envId: "default" };
    await invalidateA2AQueries(client, params);
    expect(spy).toHaveBeenCalledWith({ queryKey: agentCardQueryKey(params).slice(0, 5) });
    expect(spy).toHaveBeenCalledWith({ queryKey: ["a2a-proxies"] });
    expect(spy).toHaveBeenCalledWith({ queryKey: ["agent-publications"] });
  });
});
