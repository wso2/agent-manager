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

import { describe, expect, it } from "vitest";
import { summarizeAgentCard } from "./agentCardSummary";

describe("summarizeAgentCard", () => {
  it("reads the interfaces and skill names of a card", () => {
    expect(
      summarizeAgentCard({
        provider: { organization: "Acme", url: "https://acme.example" },
        supportedInterfaces: [
          { url: "http://localhost:9199/rpc", protocolBinding: "JSONRPC" },
          { url: "http://localhost:9199/rest" },
        ],
        skills: [{ name: "Summarize notes" }, { name: "Extract action items" }],
      }),
    ).toEqual({
      interfaces: [
        { url: "http://localhost:9199/rpc", binding: "JSONRPC" },
        { url: "http://localhost:9199/rest", binding: undefined },
      ],
      skillNames: ["Summarize notes", "Extract action items"],
    });
  });

  it("skips malformed entries instead of failing on third-party content", () => {
    expect(
      summarizeAgentCard({
        supportedInterfaces: [null, "x", { protocolBinding: "gRPC" }, { url: 7 }],
        skills: [{}, { name: "" }, { name: "Real" }, 3],
      }),
    ).toMatchObject({ interfaces: [], skillNames: ["Real"] });
  });

  it("reads anything that is not a card as empty", () => {
    expect(summarizeAgentCard(undefined)).toEqual({ interfaces: [], skillNames: [] });
    expect(summarizeAgentCard(["not", "a", "card"])).toEqual({ interfaces: [], skillNames: [] });
  });
});
