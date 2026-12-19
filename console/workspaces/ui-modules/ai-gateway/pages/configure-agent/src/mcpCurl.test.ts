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
import { mcpInitializeCurl } from "./mcpCurl";

describe("mcpInitializeCurl", () => {
  it("POSTs an initialize request with the content headers, then the given headers", () => {
    const lines = mcpInitializeCurl("https://gw.example/mcp", ['  --header "X-Key: k"']).split(" \\\n");
    expect(lines[0]).toBe("curl -N https://gw.example/mcp");
    expect(lines[1]).toBe('  --header "Content-Type: application/json"');
    expect(lines[2]).toBe('  --header "Accept: application/json, text/event-stream"');
    expect(lines[3]).toBe('  --header "X-Key: k"');
    const body = JSON.parse(lines[4].replace(/^ {2}--data '/, "").replace(/'$/, ""));
    expect(body).toMatchObject({ jsonrpc: "2.0", method: "initialize", params: { capabilities: {} } });
  });

  it("names a placeholder when the URL isn't known yet", () => {
    expect(mcpInitializeCurl(undefined)).toMatch(/^curl -N <endpoint-url> \\/);
  });
});
