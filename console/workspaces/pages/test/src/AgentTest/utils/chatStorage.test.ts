/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  chatStorageKey,
  chatTitle,
  loadChats,
  MAX_STORED_CHATS,
  MAX_STORED_MESSAGES,
  saveChats,
  type StoredChat,
  type StoredChatMessage,
} from "./chatStorage";

const scope = { orgId: "org-1", projectId: "proj-1", agentId: "agent-1", envId: "dev" };
const message = (id: string, content = `message ${id}`): StoredChatMessage => ({
  id,
  role: "user",
  content,
  timestamp: 1,
});
const chat = (id: string, updatedAt = 1, messages = [message("a")]): StoredChat => ({
  id,
  messages,
  updatedAt,
});

describe("chatStorage", () => {
  beforeEach(() => {
    window.sessionStorage.clear();
  });

  it("returns the saved conversations for the same agent and environment", () => {
    const saved = { activeId: "c2", chats: [chat("c2"), chat("c1")] };
    saveChats(scope, saved);
    expect(loadChats(scope)).toEqual(saved);
  });

  it("keeps conversations apart by organization, project, agent and environment", () => {
    saveChats(scope, { activeId: "c1", chats: [chat("c1")] });
    expect(loadChats({ ...scope, orgId: "org-2" })).toBeNull();
    expect(loadChats({ ...scope, projectId: "proj-2" })).toBeNull();
    expect(loadChats({ ...scope, agentId: "agent-2" })).toBeNull();
    expect(loadChats({ ...scope, envId: "prod" })).toBeNull();
  });

  it("does not confuse names that contain the separator", () => {
    expect(chatStorageKey({ ...scope, orgId: "a/b", projectId: "c" })).not.toBe(
      chatStorageKey({ ...scope, orgId: "a", projectId: "b/c" }),
    );
  });

  it("does not store conversations without messages", () => {
    saveChats(scope, { activeId: "empty", chats: [chat("empty", 1, []), chat("c1")] });
    expect(loadChats(scope)?.chats.map((c) => c.id)).toEqual(["c1"]);
    saveChats(scope, { activeId: "empty", chats: [chat("empty", 1, [])] });
    expect(window.sessionStorage.length).toBe(0);
  });

  it("keeps only the newest messages of a conversation", () => {
    const messages = Array.from({ length: MAX_STORED_MESSAGES + 5 }, (_, i) => message(String(i)));
    saveChats(scope, { activeId: "c1", chats: [chat("c1", 1, messages)] });
    const stored = loadChats(scope)?.chats[0].messages ?? [];
    expect(stored).toHaveLength(MAX_STORED_MESSAGES);
    expect(stored[0].id).toBe("5");
  });

  it("drops the conversations changed longest ago past the limit", () => {
    const chats = Array.from({ length: MAX_STORED_CHATS + 2 }, (_, i) => chat(`c${i}`, i));
    saveChats(scope, { activeId: "c5", chats });
    const ids = loadChats(scope)?.chats.map((c) => c.id) ?? [];
    expect(ids).toHaveLength(MAX_STORED_CHATS);
    expect(ids).not.toContain("c0");
    expect(ids).not.toContain("c1");
    expect(ids[0]).toBe("c2");
  });

  it("ignores unreadable or malformed data", () => {
    window.sessionStorage.setItem(chatStorageKey(scope), "{not json");
    expect(loadChats(scope)).toBeNull();
    window.sessionStorage.setItem(chatStorageKey(scope), JSON.stringify({ chats: "x" }));
    expect(loadChats(scope)).toBeNull();
    window.sessionStorage.setItem(
      chatStorageKey(scope),
      JSON.stringify({
        activeId: "c1",
        chats: [{ id: "c1", messages: [message("a"), { id: 1 }, null] }, { id: 2 }, null],
      }),
    );
    expect(loadChats(scope)?.chats).toEqual([chat("c1", 0)]);
  });

  it("titles a conversation by the start of its first message", () => {
    expect(chatTitle(chat("c1", 1, []))).toBe("New chat");
    expect(chatTitle(chat("c1", 1, [message("a", "  Reset my\n password ")]))).toBe(
      "Reset my password",
    );
    expect(chatTitle(chat("c1", 1, [message("a", "x".repeat(60))]))).toBe(`${"x".repeat(40)}…`);
  });

  it("reports a save the browser refuses", () => {
    expect(saveChats(scope, { activeId: "c1", chats: [chat("c1")] })).toBe(true);
    const setItem = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("full", "QuotaExceededError");
    });
    try {
      expect(saveChats(scope, { activeId: "c1", chats: [chat("c1")] })).toBe(false);
    } finally {
      setItem.mockRestore();
    }
  });
});
