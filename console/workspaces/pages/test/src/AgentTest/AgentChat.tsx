/**
 * Copyright (c) (2025-2026), Choreo Labs LLC. (https://choreolabs.com).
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

import React, { useCallback, useEffect, useMemo, useState, useRef } from "react";
import {
  Box,
  Button,
  Card,
  Divider,
  NotificationBanner,
  TextField,
  Typography,
  Alert,
  CircularProgress,
  useMediaQuery,
  useTheme,
} from "@wso2/oxygen-ui";
import { MessageCircle, Send } from "@wso2/oxygen-ui-icons-react";
import {
  useGetAgent,
  useGetAgentConfigurations,
  useGetAgentEndpoints,
  useTestAgentAPIKey,
  ConsoleAction,
  useTrack,
} from "@agent-management-platform/api-client";
import { useParams } from "react-router-dom";
import { ChatMessage } from "./subComponents/ChatMessage";
import { OAuthNotice } from "./subComponents/OAuthNotice";
import { FadeIn, useSnackBar } from "@agent-management-platform/views";
import { useConfirmationDialog } from "@agent-management-platform/shared-component";
import { readSSEStream, parseStreamChunk } from "./utils/sse";
import { INPUT_LIMITS } from "@agent-management-platform/types";
import { Appear } from "./subComponents/Appear";
import { ChatList } from "./subComponents/ChatList";
import {
  dismissChatNotice,
  hasMessages,
  isChatNoticeDismissed,
  loadChats,
  newChat,
  saveChats,
  type StoredChat,
  type StoredChatMessage,
} from "./utils/chatStorage";

/**
 * The readable part of an error body: its `detail`, `message` or `error` text when it
 * has one (as most agent frameworks send), else the body itself.
 */
function errorText(body: unknown): string {
  if (typeof body === "string") return body;
  if (body && typeof body === "object") {
    const fields = body as Record<string, unknown>;
    for (const key of ["detail", "message", "error"]) {
      if (typeof fields[key] === "string" && fields[key]) return fields[key] as string;
    }
  }
  return JSON.stringify(body, null, 2);
}

// A freshly issued test key takes a couple of seconds to reach the gateway's
// policy engine (control plane -> event hub -> websocket -> policy snapshot),
// so a single delayed retry with the same key rides out that window.
const TEST_KEY_PROPAGATION_RETRY_DELAY_MS = 2000;

const FORMAT_MISMATCH_SNACKBAR_DURATION_MS = 15000;

/** The chat area's height: what is left of the window under the page header, never tiny. */
const CHAT_HEIGHT = "max(420px, calc(100vh - 320px))";
/** The same with the "saved temporarily" notice above the chat, so the page does not scroll. */
const CHAT_HEIGHT_UNDER_NOTICE = "max(420px, calc(100vh - 392px))";

const FORMAT_MISMATCH_SNACKBAR_TEXT: Record<"streaming" | "http", string> = {
  streaming:
    "Streamed response didn't match the expected format",
  http: "Response didn't match the expected format ",
};


const FORMAT_HINT_DETAIL: Record<"streaming" | "http", string> = {
  streaming:
    "Expected an SSE data:{node: string, content: [{type: string, text?: string}]}",
  http: "Expected JSON body: {response: string}",
};

export function AgentChat() {
  const { pushSnackBar } = useSnackBar();
  const { addConfirmation } = useConfirmationDialog();
  const [endpoint, setEndpoint] = useState("");
  const [message, setMessage] = useState("");
  const { agentId, orgId, projectId, envId } = useParams();
  // Conversations are kept for the tab's session, per agent in one environment, so they
  // are still here after moving around the console or reloading. A conversation's id is
  // also the session id sent to the agent, so the agent carries each one on separately.
  const chatScope = useMemo(
    () => ({ orgId, projectId, agentId, envId }),
    [orgId, projectId, agentId, envId],
  );
  // The chats panel is beside the conversation from the md breakpoint, above it below.
  const theme = useTheme();
  const sideBySide = useMediaQuery(theme.breakpoints.up("md"));
  // The open conversation is always in the list, even before its first message.
  const [{ chats, activeId }, setChatState] = useState(() => {
    const stored = loadChats(chatScope);
    const open = stored?.chats.find((chat) => chat.id === stored.activeId);
    if (stored && open) return stored;
    const fresh = newChat();
    return { activeId: fresh.id, chats: [fresh, ...(stored?.chats ?? [])] };
  });
  // Chats live in session storage only; a notice says so until it is closed.
  const [noticeShown, setNoticeShown] = useState(() => !isChatNoticeDismissed());
  // True when the page opened with no chats, so the panel's first appearance is new.
  const [panelOpens] = useState(() => !chats.some(hasMessages));
  // Messages newer than this open with a transition; the ones already in a
  // conversation when it is opened are just there.
  const [animateFrom, setAnimateFrom] = useState(() => Date.now());
  const messages = useMemo(
    () => chats.find((chat) => chat.id === activeId)?.messages ?? [],
    [chats, activeId],
  );
  // Changes one conversation's messages. A request names the conversation it was sent
  // from, so its reply goes there whichever one is open by then.
  const updateChat = useCallback(
    (chatId: string, update: (prev: StoredChatMessage[]) => StoredChatMessage[]) => {
      setChatState((state) => ({
        ...state,
        chats: state.chats.map((chat): StoredChat =>
          chat.id === chatId
            ? { ...chat, messages: update(chat.messages), updatedAt: Date.now() }
            : chat,
        ),
      }));
    },
    [],
  );
  const defaultBody = useMemo(() => {
    return {
      session_id: activeId,
      message: "Hi, How can you help me?",
      context: {},
    };
  }, [activeId]);
  const [error, setError] = useState<string | null>(null);
  const [isLoading, setIsLoading] = useState(false);
  const [retryKind, setRetryKind] = useState<
    "unauthorized" | "blocked" | null
  >(null);
  const [keyAlert, setKeyAlert] = useState<
    "unauthorized" | "blocked" | "refreshed" | null
  >(null);
  const [isRefreshingKey, setIsRefreshingKey] = useState(false);
  const [isStreaming, setIsStreaming] = useState(false);
  const abortControllerRef = useRef<AbortController | null>(null);
  // A request still running when the page is left is stopped, not left reading a
  // reply nobody will see.
  useEffect(() => () => abortControllerRef.current?.abort(), []);
  // A save the browser refuses (storage full or blocked) is said once, not on every
  // message: the chat carries on, but would be gone after a reload.
  const saveFailed = useRef(false);
  useEffect(() => {
    // Not for every token of a streaming reply: it is saved once, when it ends.
    if (isStreaming) return;
    const saved = saveChats(chatScope, { activeId, chats });
    if (!saved && !saveFailed.current) {
      pushSnackBar({
        message:
          "Couldn't save this chat in the browser. It will be lost if you reload or leave the page.",
        type: "error",
      });
    }
    saveFailed.current = !saved;
  }, [chatScope, activeId, chats, isStreaming, pushSnackBar]);
  const messageListRef = useRef<HTMLDivElement>(null);
  const messageContentRef = useRef<HTMLDivElement>(null);
  // Whether the list follows its end: yes until the user scrolls up to read.
  const followEnd = useRef(true);
  const { data: endpoints, isLoading: isEndpointsLoading } =
    useGetAgentEndpoints(
      {
        projName: projectId,
        orgName: orgId,
        agentName: agentId,
      },
      {
        environment: envId ?? "",
      },
    );
  // GetAgent returns only the lowest environment's config, so read per-env here.
  const { data: envConfig } = useGetAgentConfigurations(
    {
      orgName: orgId,
      projName: projectId,
      agentName: agentId,
    },
    {
      environment: envId ?? "",
    },
  );
  // Named once here rather than fetched by every message.
  const { data: agent } = useGetAgent({
    orgName: orgId,
    projName: projectId,
    agentName: agentId,
  });
  const securityEnabled = envConfig?.enableApiKeySecurity ?? true;
  const oauthOnly = !!(
    envConfig?.enableOAuthSecurity && !envConfig?.enableApiKeySecurity
  );
  const {
    data: testKey,
    isLoading: isLoadingTestKey,
    error: testKeyError,
    refetch: refetchTestKey,
  } = useTestAgentAPIKey(
    { orgName: orgId, projName: projectId, agentName: agentId, envId },
    { enabled: securityEnabled && !oauthOnly },
  );
  const endpointOptions = useMemo(() => {
    return Object.entries(endpoints ?? {}).map(([key, value]) => ({
      label: key,
      value: value.url,
    }));
  }, [endpoints]);

  useEffect(() => {
    if (endpointOptions.length > 0) {
      setEndpoint(endpointOptions[0].value + "/chat");
    }
  }, [endpointOptions]);

  useEffect(() => {
    // A new message, or a different conversation, is followed to its end again.
    followEnd.current = true;
    // Scrolls the message list itself. scrollIntoView would also scroll every box
    // around it, the chat card included, and push the card's content out of view.
    const list = messageListRef.current;
    if (list) list.scrollTop = list.scrollHeight;
  }, [messages.length, isLoading, activeId]);

  // Keeps the end in view while the content grows after that: a message opening with
  // its transition, a reply streaming in, an image loading. Without this the scroll
  // above happens while a new message is still collapsed, and it opens out of view.
  const listShown = messages.length > 0;
  useEffect(() => {
    const list = messageListRef.current;
    const content = messageContentRef.current;
    if (!list || !content || typeof ResizeObserver === "undefined") return undefined;
    const observer = new ResizeObserver(() => {
      if (followEnd.current) list.scrollTop = list.scrollHeight;
    });
    observer.observe(content);
    return () => observer.disconnect();
  }, [listShown, activeId]);

  // Only the user scrolling up stops the following. Being far from the end is not a
  // sign of that: while a long message opens, the content grows faster than the list
  // is scrolled, and reading that as "the user left the end" froze the list part-way.
  const lastScrollTop = useRef(0);
  const handleMessageListScroll = () => {
    const list = messageListRef.current;
    if (!list) return;
    const atEnd = list.scrollHeight - list.scrollTop - list.clientHeight < 48;
    if (atEnd) {
      followEnd.current = true;
    } else if (list.scrollTop < lastScrollTop.current - 1) {
      followEnd.current = false;
    }
    lastScrollTop.current = list.scrollTop;
  };

  // A failed request is shown once, in the conversation, where it happened.
  const pushError = (chatId: string, content: string, status?: number) => {
    updateChat(chatId, (prev) => [
      ...prev,
      {
        id: `${Date.now() + 1}-error`,
        role: "assistant",
        content,
        timestamp: Date.now(),
        error: { status },
      },
    ]);
  };

  const handleStreamingResponse = async (chatId: string, body: ReadableStream<Uint8Array>) => {
    const assistantMessageId = (Date.now() + 1).toString();
    let started = false;

    try {
      for await (const raw of readSSEStream(body)) {
        const chunk = parseStreamChunk(raw);
        if (!chunk || chunk.node !== "answer") continue;

        const text = chunk.content
          .filter((part) => part.type === "text" && typeof part.text === "string")
          .map((part) => part.text as string)
          .join("");
        if (!text) continue;

        if (!started) {
          started = true;
          updateChat(chatId, (prev) => [
            ...prev,
            {
              id: assistantMessageId,
              role: "assistant",
              content: text,
              timestamp: Date.now(),
            },
          ]);
        } else {
          updateChat(chatId, (prev) =>
            prev.map((m) =>
              m.id === assistantMessageId ? { ...m, content: m.content + text } : m,
            ),
          );
        }
      }

      // Surface a hint instead of leaving the reply blank.
      if (!started) {
        updateChat(chatId, (prev) => [
          ...prev,
          {
            id: assistantMessageId,
            role: "assistant",
            content: `${FORMAT_HINT_DETAIL.streaming}`,
            timestamp: Date.now(),
          },
        ]);
        pushSnackBar({
          message: FORMAT_MISMATCH_SNACKBAR_TEXT.streaming,
          type: "info",
          duration: FORMAT_MISMATCH_SNACKBAR_DURATION_MS,
        });
      }
    } catch (err) {
      if (err instanceof DOMException && err.name === "AbortError") {
        return;
      }
      const errorMsg =
        err instanceof Error
          ? err.message
          : "An error occurred while streaming the response";
      pushError(chatId, errorMsg);
    }
  };

  const { track } = useTrack();

  const handleStopStreaming = () => {
    abortControllerRef.current?.abort();
  };

  const handleSendMessage = async () => {
    if (!message.trim() || isLoading || oauthOnly) return;
    // Testing an agent from the console is a read path as far as this service
    // is concerned, so nothing else records that the playground is used.
    // The prompt itself is never reported.
    track(ConsoleAction.TestInvoke, { invoke_mode: "chat" });
    if (securityEnabled && !testKey?.apiKey) {
      setError("API key security is enabled, but a test API key is not available yet.");
      return;
    }

    const userMessage: StoredChatMessage = {
      id: Date.now().toString(),
      role: "user",
      content: message.trim(),
      timestamp: Date.now(),
    };

    const chatId = activeId;
    updateChat(chatId, (prev) => [...prev, userMessage]);
    setMessage("");
    setError(null);
    setKeyAlert(null);
    setIsLoading(true);
    setIsStreaming(false);

    const abortController = new AbortController();
    abortControllerRef.current = abortController;

    try {
      const requestBody = {
        ...defaultBody,
        message: userMessage.content,
      };

      const sendChatRequest = (apiKey?: string) => {
        const headers: Record<string, string> = {
          "Content-Type": "application/json",
        };
        if (securityEnabled && apiKey) {
          headers["X-API-Key"] = apiKey;
        }
        return fetch(endpoint, {
          method: "POST",
          headers,
          body: JSON.stringify(requestBody),
          referrerPolicy: "",
          signal: abortController.signal,
        });
      };
      // A readable 401 is a confirmed auth failure. A thrown TypeError is
      // not: the gateway strips CORS headers from auth-rejected responses,
      // so a cross-origin 401 can surface that way, but so can a request
      // blocked before it ever reached the gateway, such as a WAF 403
      // without CORS headers. The browser cannot tell those apart, so the
      // two shapes are kept separate and only the first one blames the key.
      const attemptSend = async (): Promise<
        Response | "unauthorized" | "blocked"
      > => {
        try {
          const res = await sendChatRequest(testKey?.apiKey);
          return securityEnabled && res.status === 401
            ? "unauthorized"
            : res;
        } catch (err) {
          if (securityEnabled && err instanceof TypeError) {
            return "blocked";
          }
          throw err;
        }
      };

      let apiResponse = await attemptSend();

      // Retry once with the same key: an auth failure right after key
      // issuance usually just means the gateway has not finished loading the
      // key. Refetching here would rotate the key and restart that
      // propagation window. A blocked request gets the same single retry in
      // case the block was transient.
      if (typeof apiResponse === "string") {
        setRetryKind(apiResponse);
        try {
          await new Promise((resolve) =>
            setTimeout(resolve, TEST_KEY_PROPAGATION_RETRY_DELAY_MS),
          );
          apiResponse = await attemptSend();
        } finally {
          setRetryKind(null);
        }
      }

      // Persistent failure: hand control back to the user instead of
      // retrying blindly — restore the message so it can be resent with one
      // click. When the gateway is offline the standing warning banner
      // already explains the failure, so no additional alert is shown.
      if (typeof apiResponse === "string") {
        updateChat(chatId, (prev) => prev.filter((m) => m.id !== userMessage.id));
        setMessage(userMessage.content);
        if (testKey?.gatewayConnected !== false) {
          setKeyAlert(apiResponse);
        }
        return;
      }

      const contentType = apiResponse.headers.get("content-type");

      if (apiResponse.ok && contentType?.includes("text/event-stream") && apiResponse.body) {
        setIsStreaming(true);
        await handleStreamingResponse(chatId, apiResponse.body);
        return;
      }

      let responseData: any;
      if (contentType && contentType.includes("application/json")) {
        responseData = await apiResponse.json();
      } else {
        responseData = await apiResponse.text();
      }

      if (!apiResponse.ok) {
        pushError(chatId, errorText(responseData), apiResponse.status);
      } else {
        const hasExpectedShape = typeof responseData?.response === "string";
        const responseText = hasExpectedShape
          ? (responseData.response as string)
          : `${JSON.stringify(responseData, null, 4)}\n\n${FORMAT_HINT_DETAIL.http}`;

        const assistantMessage: StoredChatMessage = {
          id: (Date.now() + 1).toString(),
          role: "assistant",
          content: responseText,
          timestamp: Date.now(),
        };
        updateChat(chatId, (prev) => [...prev, assistantMessage]);
        if (!hasExpectedShape) {
          pushSnackBar({
            message: FORMAT_MISMATCH_SNACKBAR_TEXT.http,
            type: "info",
            duration: FORMAT_MISMATCH_SNACKBAR_DURATION_MS,
          });
        }
      }
    } catch (err) {
      // Stopping a reply is not a failure.
      if (!(err instanceof DOMException && err.name === "AbortError")) {
        pushError(
          chatId,
          err instanceof Error ? err.message : "An error occurred while making the request",
        );
      }
    } finally {
      setIsLoading(false);
      setIsStreaming(false);
    }
  };

  const handleKeyDown = (event: React.KeyboardEvent) => {
    if (event.key === "Enter" && !event.shiftKey) {
      event.preventDefault();
      handleSendMessage();
    }
  };

  // Leaving a conversation stops the reply it is waiting for, and clears what was
  // being shown about it.
  const leaveConversation = () => {
    setAnimateFrom(Date.now());
    abortControllerRef.current?.abort();
    setError(null);
    setKeyAlert(null);
  };

  const handleSelectChat = (id: string) => {
    if (id === activeId) return;
    leaveConversation();
    // A conversation left before its first message is not kept in the list.
    setChatState((state) => ({
      activeId: id,
      chats: state.chats.filter((chat) => chat.id === id || hasMessages(chat)),
    }));
  };

  // A new conversation has its own session id, so the agent starts it without the
  // context of the others.
  const handleNewChat = () => {
    if (messages.length === 0) return;
    leaveConversation();
    const fresh = newChat();
    setChatState((state) => ({ activeId: fresh.id, chats: [fresh, ...state.chats] }));
  };

  // Asks first, as for every destructive action in the console: it cannot be undone.
  const handleDeleteChat = (id: string) => {
    addConfirmation({
      title: "Delete this chat?",
      description: "This removes the chat from this browser tab. It can't be undone.",
      confirmButtonText: "Delete",
      onConfirm: () => {
        if (id === activeId) leaveConversation();
        setChatState((state) => {
          const rest = state.chats.filter((chat) => chat.id !== id);
          if (id !== state.activeId) return { ...state, chats: rest };
          // Deleting the open one opens the next, or a new one when it was the last.
          const next = rest[0] ?? newChat();
          return { activeId: next.id, chats: rest.length > 0 ? rest : [next] };
        });
      },
    });
  };

  // Removes every conversation with this agent in this environment, after asking: it
  // cannot be undone. What is left is one new, empty conversation.
  const handleClearAll = () => {
    addConfirmation({
      title: "Clear all chats?",
      description:
        "This removes every chat with this agent in this environment from this browser tab. It can't be undone.",
      confirmButtonText: "Clear all",
      onConfirm: () => {
        leaveConversation();
        const fresh = newChat();
        setChatState({ activeId: fresh.id, chats: [fresh] });
      },
    });
  };

  const handleRefreshTestKey = async () => {
    setIsRefreshingKey(true);
    try {
      await refetchTestKey();
      setKeyAlert("refreshed");
    } finally {
      setIsRefreshingKey(false);
    }
  };

  const keyAlertBanner = (
    <>
      {securityEnabled && testKey?.gatewayConnected === false && (
        <Alert severity="warning" sx={{ borderRadius: 1 }}>
          The gateway is not connected to the control plane right now. The
          test API key has been stored but will only work once the gateway
          reconnects.
        </Alert>
      )}
      {keyAlert === "unauthorized" && (
        <Alert
          severity="error"
          action={
            <Button
              color="inherit"
              size="small"
              onClick={handleRefreshTestKey}
              disabled={isRefreshingKey}
            >
              {isRefreshingKey ? "Refreshing..." : "Refresh test key"}
            </Button>
          }
          sx={{ borderRadius: 1 }}
        >
          The request was not authorized. The test API key may not be active
          on the gateway yet.
        </Alert>
      )}
      {keyAlert === "blocked" && (
        <Alert
          severity="error"
          onClose={() => setKeyAlert(null)}
          sx={{ borderRadius: 1 }}
        >
          The request could not reach the agent. It may have been blocked
          before it got there, so check the endpoint and try again.
        </Alert>
      )}
      {keyAlert === "refreshed" && (
        <Alert
          severity="info"
          onClose={() => setKeyAlert(null)}
          sx={{ borderRadius: 1 }}
        >
          Test key refreshed. Send your message again.
        </Alert>
      )}
    </>
  );

  const inputDisabled =
    oauthOnly ||
    isLoading ||
    isEndpointsLoading ||
    isLoadingTestKey ||
    (securityEnabled && !testKey?.apiKey);
  const sendDisabled = inputDisabled || !message.trim();

  if (oauthOnly) {
    return <OAuthNotice endpoint={endpoint} />;
  }

  // The list appears once there is a conversation to go back to; the chat is then a
  // card of one height, whether the open conversation has messages yet or not.
  const inCard = chats.some(hasMessages);
  const chatHeight = noticeShown ? CHAT_HEIGHT_UNDER_NOTICE : CHAT_HEIGHT;

  let conversation: React.ReactNode;
  if (messages.length === 0) {
    conversation = (
      <FadeIn>
        <Box
          display="flex"
          justifyContent="center"
          alignItems="center"
          width="100%"
          flexDirection="column"
          minHeight={inCard ? chatHeight : "calc(100vh - 550px)"}
          gap={2}
        >
          <Box
            display="flex"
            flexDirection="column"
            gap={1}
            alignItems="center"
          >
            <MessageCircle size={40} />
            <Typography variant="h5">Start a conversation</Typography>
            <Typography variant="body2">
              Send a message to begin chatting with the agent
            </Typography>
          </Box>
          <Box width="100%" maxWidth={600} display="flex" flexDirection="column" gap={1}>
            {keyAlertBanner}
            <Box
              width="100%"
              display="flex"
              justifyContent="flex-end"
              alignItems="flex-end"
              gap={1}
            >
              <TextField
                slotProps={{ htmlInput: { maxLength: INPUT_LIMITS.LONG_TEXT } }}
                fullWidth
                value={message}
                onChange={(e) => setMessage(e.target.value)}
                onKeyDown={handleKeyDown}
                placeholder="Type your message..."
                variant="outlined"
                multiline
                maxRows={6}
                disabled={inputDisabled}
              />
              <Button
                variant="contained"
                color="primary"
                onClick={handleSendMessage}
                disabled={sendDisabled}
                startIcon={
                  isLoading || isEndpointsLoading ? (
                    <CircularProgress size={16} />
                  ) : (
                    <Send size={16} />
                  )
                }
              >
                {isLoading ? "Sending" : "Send"}
              </Button>
            </Box>
          </Box>
        </Box>
      </FadeIn>
    );
  } else {
    conversation = (
      <FadeIn>
        <Box
          display="flex"
          flexDirection="column"
          height={chatHeight}
          width="100%"
        >
          <Box
            ref={messageListRef}
            onScroll={handleMessageListScroll}
            flex={1}
            display="flex"
            flexDirection="column"
            p={2}
            sx={{
              flexGrow: 1,
              minHeight: 0,
              // A long conversation scrolls here.
              overflowY: "auto",
            }}
          >
            {/* The messages as one block: a short conversation sits at the bottom, by the
                input, and its growth is what keeps the list scrolled to its end. */}
            <Box
              ref={messageContentRef}
              display="flex"
              flexDirection="column"
              gap={2}
              mt="auto"
              flexShrink={0}
            >
            {messages.map((msg, index) => {
              const previous = messages[index - 1];
              return (
                <Appear key={msg.id} animate={msg.timestamp >= animateFrom}>
                  <ChatMessage
                    role={msg.role}
                    content={msg.content}
                    error={msg.error}
                    timestamp={msg.timestamp}
                    agentName={agent?.displayName}
                    // A run of replies is named once.
                    showName={previous?.role !== "assistant" || !!previous.error}
                  />
                </Appear>
              );
            })}

            {isLoading && (
              <Box display="flex" justifyContent="flex-start" width="100%">
                <Box display="flex" gap={1} alignItems="flex-start">
                  <CircularProgress size={16} />
                  <Typography
                    variant="body2"
                    color="text.secondary"
                    sx={{ fontSize: "0.875rem" }}
                  >
                    {retryKind === "unauthorized"
                      ? "Waiting for the test API key to become active..."
                      : retryKind === "blocked"
                        ? "Retrying the request..."
                        : "Loading..."}
                  </Typography>
                </Box>
              </Box>
            )}
            </Box>
          </Box>

          {/* Error Display */}
          {keyAlertBanner}
          {error && (
            <Alert
              severity="error"
              onClose={() => setError(null)}
              sx={{
                borderRadius: 1,
              }}
            >
              {error}
            </Alert>
          )}
          {!!testKeyError && (
            <Alert severity="error" sx={{ borderRadius: 1 }}>
              Failed to obtain a test API key. Send may fail until this is resolved.
            </Alert>
          )}

          {/* Message Input Area */}
          <Box
            display="flex"
            justifyContent="flex-end"
            alignItems="flex-end"
            gap={1}
            py={2}
          >
            <TextField
              slotProps={{ htmlInput: { maxLength: INPUT_LIMITS.LONG_TEXT } }}
              fullWidth
              value={message}
              onChange={(e) => setMessage(e.target.value)}
              onKeyDown={handleKeyDown}
              placeholder="Type your message..."
              variant="outlined"
              size="small"
              multiline
              maxRows={6}
              disabled={inputDisabled}
            />
            {isStreaming ? (
              <Button variant="outlined" color="primary" onClick={handleStopStreaming}>
                Stop
              </Button>
            ) : (
              <Button
                variant="contained"
                color="primary"
                onClick={handleSendMessage}
                disabled={sendDisabled}
                startIcon={
                  isLoading || isEndpointsLoading ? (
                    <CircularProgress size={16} />
                  ) : (
                    <Send size={16} />
                  )
                }
              >
                {isLoading || isEndpointsLoading ? "Sending" : "Send"}
              </Button>
            )}
          </Box>
        </Box>
      </FadeIn>
    );
  }

  if (!inCard) {
    return conversation;
  }
  return (
    <Box display="flex" flexDirection="column" gap={2} width="100%">
      {/* Shown once there are chats to keep, until it is closed. */}
      <NotificationBanner
        visible={noticeShown}
        severity="info"
        message="Chat history is stored temporarily in this browser tab and is cleared when the tab is closed."
        onDismiss={() => {
          dismissChatNotice();
          setNoticeShown(false);
        }}
      />
      {/* One card: the open chat, a divider, then the list of chats. The list is on the
          right (above the chat on a narrow screen), away from the console's own left menu. */}
      <Card
        sx={{
          display: "flex",
          flexDirection: sideBySide ? "row" : "column-reverse",
          // Clipped, not hidden: a hidden box can still be scrolled by script.
          overflow: "clip",
          width: "100%",
          // Beside the chat, a long list scrolls instead of stretching the card.
          height: sideBySide ? chatHeight : "auto",
          boxSizing: "content-box",
        }}
      >
        <Box flex={1} minWidth={0} px={2}>
          {conversation}
        </Box>
        <Divider flexItem orientation={sideBySide ? "vertical" : "horizontal"} />
        {/* The panel slides open the first time, when the first message is sent. */}
        <Appear animate={panelOpens} orientation={sideBySide ? "horizontal" : "vertical"}>
          <ChatList
            chats={chats}
            activeId={activeId}
            onSelect={handleSelectChat}
            onNew={handleNewChat}
            onDelete={handleDeleteChat}
            onClearAll={handleClearAll}
          />
        </Appear>
      </Card>
    </Box>
  );
}
