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

import { describe, expect, it, vi } from "vitest";
import { createWithFreeName, deriveResourceName, isNameTaken } from "./resourceName";

describe("deriveResourceName", () => {
  it.each([
    ["My Agent", 50, "my-agent"],
    ["  Hello   World  ", 50, "hello-world"],
    ["Café & Bar_v2!", 50, "caf-barv2"],
    ["a -- b", 50, "a-b"],
    ["---x---", 50, "x"],
    ["abc def", 4, "abc"],
    ["!!!", 10, ""],
  ])("%j (max %d) -> %j", (displayName, max, expected) => {
    expect(deriveResourceName(displayName, max)).toBe(expected);
  });
});

describe("createWithFreeName", () => {
  const taken = { message: "An OAuth2 key with that name already exists in this organization." };

  it("uses the name when it is free", async () => {
    const create = vi.fn(async (name: string) => name);
    await expect(createWithFreeName("orders", 255, create)).resolves.toBe("orders");
    expect(create).toHaveBeenCalledTimes(1);
  });

  it("adds -2, -3… while the name is taken", async () => {
    const used = new Set(["orders", "orders-2"]);
    const create = vi.fn(async (name: string) => {
      if (used.has(name)) throw taken;
      return name;
    });
    await expect(createWithFreeName("orders", 255, create)).resolves.toBe("orders-3");
    expect(create.mock.calls.map(([n]) => n)).toEqual(["orders", "orders-2", "orders-3"]);
  });

  it("keeps a suffixed name within the length limit", async () => {
    const create = vi.fn(async (name: string) => {
      if (!name.endsWith("-2")) throw taken;
      return name;
    });
    const name = await createWithFreeName("a".repeat(10), 10, create);
    expect(name).toBe(`${"a".repeat(8)}-2`);
  });

  it("throws any other refusal at once", async () => {
    const other = { message: "That client is already recorded for this identity provider." };
    const create = vi.fn(async () => {
      throw other;
    });
    await expect(createWithFreeName("orders", 255, create)).rejects.toBe(other);
    expect(create).toHaveBeenCalledTimes(1);
  });

  it("gives up after the attempts allowed", async () => {
    const create = vi.fn(async () => {
      throw taken;
    });
    await expect(createWithFreeName("orders", 255, create, 3)).rejects.toBe(taken);
    expect(create).toHaveBeenCalledTimes(3);
  });
});

describe("isNameTaken", () => {
  it("tells a taken name from other conflicts", () => {
    const exists = "An identity provider with that name already exists in this organization.";
    expect(isNameTaken({ message: exists })).toBe(true);
    const inUse = "OAuth2 keys still use this identity provider. Delete them first.";
    expect(isNameTaken({ message: inUse })).toBe(false);
    expect(isNameTaken(null)).toBe(false);
  });
});
