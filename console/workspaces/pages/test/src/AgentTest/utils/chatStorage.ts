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

// The try-it conversations, kept for the browser tab's session so they survive moving
// around the console and a reload. One list per agent in one environment.

export interface StoredChatMessage {
  id: string;
  role: "user" | "assistant";
  content: string;
  /** Milliseconds since the epoch. */
  timestamp: number;
  /** A failed request, shown as an error rather than as the agent's reply. */
  error?: { status?: number };
}

export interface StoredChat {
  /** Also the session id sent with every message, so the agent sees one conversation. */
  id: string;
  messages: StoredChatMessage[];
  /** When it last changed, in milliseconds since the epoch. */
  updatedAt: number;
}

export interface StoredChats {
  /** The conversation that was open. */
  activeId: string;
  /** Newest first. */
  chats: StoredChat[];
}

export interface ChatScope {
  orgId?: string;
  projectId?: string;
  agentId?: string;
  envId?: string;
}

const KEY_PREFIX = "amp:agent-chats:v1:";
/** Older messages are dropped past this, so a long session can't fill the storage. */
export const MAX_STORED_MESSAGES = 200;
/** The conversations changed longest ago are dropped past this. */
export const MAX_STORED_CHATS = 20;
const TITLE_LENGTH = 40;

/** Each part is encoded, so a name with a "/" cannot collide with another scope. */
export const chatStorageKey = ({ orgId, projectId, agentId, envId }: ChatScope) =>
  KEY_PREFIX + [orgId, projectId, agentId, envId].map((p) => encodeURIComponent(p ?? "")).join("/");

export const newChat = (): StoredChat => ({
  id: `session-${Date.now().toString(36)}-${Math.floor(Math.random() * 1_000_000)}`,
  messages: [],
  updatedAt: Date.now(),
});

/** What a conversation is listed as: the start of its first message. */
export function chatTitle(chat: StoredChat) {
  const first = chat.messages.find((m) => m.role === "user")?.content.trim().replace(/\s+/g, " ");
  if (!first) return "New chat";
  return first.length > TITLE_LENGTH ? `${first.slice(0, TITLE_LENGTH).trimEnd()}…` : first;
}

const NOTICE_DISMISSED_KEY = "amp:agent-chats:notice-dismissed";

/** Whether the "chats are saved temporarily" notice was closed in this browser tab. */
export function isChatNoticeDismissed() {
  try {
    return window.sessionStorage.getItem(NOTICE_DISMISSED_KEY) === "1";
  } catch {
    return false;
  }
}

/** Remembers, for this browser tab, that the notice was closed. */
export function dismissChatNotice() {
  try {
    window.sessionStorage.setItem(NOTICE_DISMISSED_KEY, "1");
  } catch {
    // It only shows again on the next visit.
  }
}

/** A conversation the user has started; an empty one is neither listed alone nor stored. */
export const hasMessages = (chat: StoredChat) => chat.messages.length > 0;

const isMessage = (m: unknown): m is StoredChatMessage => {
  const v = m as StoredChatMessage | null;
  return (
    !!v &&
    typeof v.id === "string" &&
    (v.role === "user" || v.role === "assistant") &&
    typeof v.content === "string"
  );
};

const isChat = (c: unknown): c is StoredChat => {
  const v = c as StoredChat | null;
  return !!v && typeof v.id === "string" && Array.isArray(v.messages);
};

/** The stored conversations, or null when there are none or they cannot be read. */
export function loadChats(scope: ChatScope): StoredChats | null {
  try {
    const raw = window.sessionStorage.getItem(chatStorageKey(scope));
    if (!raw) return null;
    const parsed = JSON.parse(raw) as Partial<StoredChats>;
    if (typeof parsed.activeId !== "string" || !Array.isArray(parsed.chats)) return null;
    return {
      activeId: parsed.activeId,
      chats: parsed.chats.filter(isChat).map((chat) => ({
        id: chat.id,
        messages: chat.messages.filter(isMessage),
        updatedAt: typeof chat.updatedAt === "number" ? chat.updatedAt : 0,
      })),
    };
  } catch {
    return null;
  }
}

/**
 * Saves the conversations that have messages; with none, removes the entry. Returns
 * false when the browser refused the write (storage full or blocked), so the caller
 * can say the chats will not survive a reload.
 */
export function saveChats(scope: ChatScope, { activeId, chats }: StoredChats): boolean {
  try {
    const started = chats.filter(hasMessages);
    if (started.length === 0) {
      window.sessionStorage.removeItem(chatStorageKey(scope));
      return true;
    }
    // Past the limit, the ones changed longest ago go; the rest keep their order.
    const dropped = new Set(
      [...started]
        .sort((a, b) => b.updatedAt - a.updatedAt)
        .slice(MAX_STORED_CHATS)
        .map((chat) => chat.id),
    );
    const kept = started
      .filter((chat) => !dropped.has(chat.id))
      .map((chat) => ({ ...chat, messages: chat.messages.slice(-MAX_STORED_MESSAGES) }));
    window.sessionStorage.setItem(chatStorageKey(scope), JSON.stringify({ activeId, chats: kept }));
    return true;
  } catch {
    return false;
  }
}
