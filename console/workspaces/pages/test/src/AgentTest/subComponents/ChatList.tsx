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

import {
  Box,
  Button,
  IconButton,
  List,
  ListItem,
  ListItemButton,
  ListItemIcon,
  ListItemText,
  ListSubheader,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { MessageSquare, Plus, Trash2 } from "@wso2/oxygen-ui-icons-react";
import { useState } from "react";
import { chatTitle, type StoredChat } from "../utils/chatStorage";
import { revealOnHover } from "../utils/revealOnHover";
import { Appear } from "./Appear";

interface ChatListProps {
  /** Newest first. */
  chats: StoredChat[];
  activeId: string;
  onSelect: (id: string) => void;
  onNew: () => void;
  onDelete: (id: string) => void;
  /** Remove every conversation. The caller confirms it. */
  onClearAll: () => void;
}

/**
 * The conversations with this agent in this browser tab: start one, go back to one, or
 * remove one. The right-hand panel of the chat card on a wide screen, its top on a
 * narrow one.
 */
export function ChatList({
  chats,
  activeId,
  onSelect,
  onNew,
  onDelete,
  onClearAll,
}: ChatListProps) {
  // The chats that were here when the list was first shown; one added later opens
  // with a transition.
  const [shownAtFirst] = useState(() => new Set(chats.map((chat) => chat.id)));
  return (
    <Box
      component="nav"
      aria-label="Conversations"
      sx={{
        display: "flex",
        flexDirection: "column",
        gap: 2,
        flexShrink: 0,
        width: { xs: "100%", md: 240 },
        // Fills the panel's height, padding included, so a long list scrolls inside it.
        height: { md: "100%" },
        boxSizing: "border-box",
        minHeight: 0,
        maxHeight: { xs: 240, md: "none" },
        p: 2,
        // The page's own background, so the panel reads apart from the conversation,
        // which sits on the card's surface.
        bgcolor: "background.default",
      }}
    >
      <Box display="flex" gap={1}>
        <Button
          variant="outlined"
          size="small"
          startIcon={<Plus size={16} />}
          onClick={onNew}
          sx={{ flex: 1, whiteSpace: "nowrap" }}
        >
          New chat
        </Button>
        <Button
          variant="text"
          color="inherit"
          size="small"
          onClick={onClearAll}
          sx={{ whiteSpace: "nowrap" }}
        >
          Clear all
        </Button>
      </Box>
      <List
        dense
        disablePadding
        sx={{ overflowY: "auto", minHeight: 0 }}
        subheader={
          <ListSubheader disableGutters disableSticky sx={{ bgcolor: "transparent" }}>
            <Typography variant="overline">Chats</Typography>
          </ListSubheader>
        }
      >
        {chats.map((chat) => {
          const title = chatTitle(chat);
          const selected = chat.id === activeId;
          return (
            <Appear key={chat.id} animate={!shownAtFirst.has(chat.id)}>
              {/* The row and its delete button are siblings (ListItem's secondaryAction),
                  not a button inside a button. */}
              <ListItem
                disablePadding
                secondaryAction={
                  <Tooltip title="Delete chat">
                    <IconButton
                      className="chat-delete"
                      edge="end"
                      size="small"
                      aria-label={`Delete chat: ${title}`}
                      onClick={() => onDelete(chat.id)}
                    >
                      <Trash2 size={14} />
                    </IconButton>
                  </Tooltip>
                }
                // The delete button shows for the row in use, so the list stays calm.
                sx={revealOnHover(".chat-delete", selected ? 1 : 0)}
              >
                {/* Selection is the theme's own selected state; only the icon takes the
                    accent, as in the console's other side lists. */}
                <ListItemButton
                  selected={selected}
                  aria-current={selected ? "true" : undefined}
                  onClick={() => onSelect(chat.id)}
                >
                  <ListItemIcon sx={{ minWidth: 28, color: selected ? "primary.main" : "inherit" }}>
                    <MessageSquare size={16} />
                  </ListItemIcon>
                  <ListItemText
                    primary={title}
                    slotProps={{ primary: { noWrap: true, variant: "body2" } }}
                  />
                </ListItemButton>
              </ListItem>
            </Appear>
          );
        })}
      </List>
    </Box>
  );
}
