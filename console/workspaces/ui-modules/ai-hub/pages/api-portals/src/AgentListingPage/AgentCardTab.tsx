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

import { useState } from "react";
import {
  Box,
  Card,
  Chip,
  Stack,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
} from "@wso2/oxygen-ui";
import { CommandBlock } from "@agent-management-platform/shared-component";
import { TextInput } from "@agent-management-platform/views";
import type { AgentCard } from "@agent-management-platform/types";
import { cardInterfaces, cardSkills, cardString } from "./agentListing";

/** Which card the tab shows, and so what it says about it. */
export type AgentCardSource =
  /** The draft's saved card, or the one the form holds: the next Publish sends it. */
  | "draft"
  /** The live listing's card: what the AI Hub has now. */
  | "publication";

interface AgentCardTabProps {
  /** The whole card, as it is (or will be) sent to the AI Hub. */
  card: AgentCard | null | undefined;
  source: AgentCardSource;
  portalName: string;
  /** The gateway doesn't serve the agent: its card and URLs are its own. */
  direct?: boolean;
}

/**
 * The Agent Card a listing sends to the AI Hub, read-only and exactly as it is sent: the portal
 * shows the agent's name, skills and interfaces from it. The card is changed on the agent; the
 * listing takes the agent's current card when asked, from the note above the tabs.
 */
export function AgentCardTab({
  card,
  source,
  portalName,
  direct = false,
}: AgentCardTabProps) {
  const [view, setView] = useState<"card" | "json">("card");
  const name = cardString(card?.name);
  const description = cardString(card?.description);
  const version = cardString(card?.version)?.replace(/^v/i, "");
  const provider =
    card?.provider && typeof card.provider === "object"
      ? cardString((card.provider as Record<string, unknown>).organization)
      : undefined;
  const interfaces = cardInterfaces(card);
  const skills = cardSkills(card);
  const capabilities =
    card?.capabilities && typeof card.capabilities === "object"
      ? (card.capabilities as Record<string, unknown>)
      : {};
  const capabilityChips = [
    capabilities.streaming === true && "Streaming",
    capabilities.pushNotifications === true && "Push notifications",
  ].filter((c): c is string => !!c);
  const empty = !card || Object.keys(card).length === 0;

  return (
    <Stack spacing={2}>
      <Typography variant="body2" color="text.secondary">
        {source === "publication"
          ? `The Agent Card ${portalName} has now.`
          : `The Agent Card the next Publish sends to ${portalName}.`}{" "}
        {direct
          ? "The AI Gateway doesn't serve this agent, so A2A clients reach it at its own URLs."
          : "A2A clients reach the agent through the AI Gateway's URLs."}{" "}
        Change the card on the agent itself.
      </Typography>
      {!empty && (
        <Box sx={{ display: "flex", justifyContent: "flex-end" }}>
          <ToggleButtonGroup
            size="small"
            exclusive
            color="primary"
            value={view}
            aria-label="Show the Agent Card as"
            onChange={(_e, next: "card" | "json" | null) => {
              if (next) setView(next);
            }}
          >
            <ToggleButton value="card" sx={{ textTransform: "none" }}>
              Preview
            </ToggleButton>
            <ToggleButton value="json" sx={{ textTransform: "none" }}>
              JSON
            </ToggleButton>
          </ToggleButtonGroup>
        </Box>
      )}
      {empty ? (
        <Typography variant="body2" color="text.secondary">
          No Agent Card yet. A listing needs one: it is taken from the agent once its card can be
          read.
        </Typography>
      ) : view === "json" ? (
        <CommandBlock
          display={JSON.stringify(card, null, 2)}
          copyLabel="Agent Card JSON"
          language="json"
          analyticsId="listing-agent-card-json"
        />
      ) : (
        <Card variant="outlined">
          <Stack spacing={3} sx={{ p: 3 }}>
            <Box>
              <Stack direction="row" spacing={1} alignItems="baseline" useFlexGap flexWrap="wrap">
                <Typography variant="h6" sx={{ wordBreak: "break-word" }}>
                  {name || "Unnamed agent"}
                </Typography>
                {version && (
                  <Typography variant="caption" color="text.secondary">
                    v{version}
                  </Typography>
                )}
                {provider && (
                  <Typography variant="caption" color="text.secondary">
                    · by {provider}
                  </Typography>
                )}
              </Stack>
              {description && (
                <Typography variant="body2" color="text.secondary" sx={{ mt: 0.5 }}>
                  {description}
                </Typography>
              )}
              {capabilityChips.length > 0 && (
                <Stack direction="row" spacing={0.75} sx={{ mt: 1.5 }}>
                  {capabilityChips.map((c) => (
                    <Chip key={c} size="small" variant="outlined" label={c} />
                  ))}
                </Stack>
              )}
            </Box>
            {interfaces.length > 0 && (
              <Box>
                <Typography variant="overline" color="text.secondary" display="block" sx={{ mb: 1 }}>
                  Interfaces
                </Typography>
                <Stack spacing={1}>
                  {interfaces.map((iface, i) => (
                    <Stack key={`${i}-${iface.url}`} direction="row" spacing={1.5} alignItems="center">
                      {iface.binding && (
                        <Chip size="small" label={iface.binding} sx={{ minWidth: 96, flexShrink: 0 }} />
                      )}
                      <TextInput
                        value={iface.url}
                        copyable
                        copyTooltipText="Copy URL"
                        size="small"
                        aria-label={`${iface.binding ?? "Interface"} URL`}
                        slotProps={{ input: { readOnly: true, sx: { fontFamily: "monospace" } } }}
                      />
                    </Stack>
                  ))}
                </Stack>
              </Box>
            )}
            <Box>
              <Typography variant="overline" color="text.secondary" display="block" sx={{ mb: 1 }}>
                Skills
              </Typography>
              {skills.length === 0 ? (
                <Typography variant="body2" color="text.secondary">
                  The card lists no skills.
                </Typography>
              ) : (
                <Stack spacing={1.5}>
                  {skills.map((skill, i) => (
                    <Box
                      key={`${i}-${skill.id}`}
                      sx={{ p: 2, border: 1, borderColor: "divider", borderRadius: 1 }}
                    >
                      <Typography variant="subtitle2">{skill.name}</Typography>
                      {skill.description && (
                        <Typography variant="body2" color="text.secondary" sx={{ mt: 0.5 }}>
                          {skill.description}
                        </Typography>
                      )}
                      {skill.tags.length > 0 && (
                        <Stack direction="row" useFlexGap flexWrap="wrap" sx={{ mt: 1.5, gap: 0.75 }}>
                          {skill.tags.map((tag, j) => (
                            <Chip key={`${j}-${tag}`} size="small" variant="outlined" label={tag} />
                          ))}
                        </Stack>
                      )}
                    </Box>
                  ))}
                </Stack>
              )}
            </Box>
          </Stack>
        </Card>
      )}
    </Stack>
  );
}
