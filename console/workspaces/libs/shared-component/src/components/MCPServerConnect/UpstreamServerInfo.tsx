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

import type { MCPServerInfoFetchResponse } from "@agent-management-platform/types";
import {
  Accordion,
  AccordionDetails,
  AccordionSummary,
  Box,
  Card,
  CardContent,
  Chip,
  Divider,
  Stack,
  Typography,
  type Theme,
} from "@wso2/oxygen-ui";
import { ChevronDown } from "@wso2/oxygen-ui-icons-react";

type Capability = Record<string, unknown>;

const text = (value: unknown) =>
  typeof value === "string" && value.trim() ? value.trim() : undefined;

const nameOf = (item: Capability, fallback: string) =>
  text(item.name) ?? text(item.title) ?? text(item.uri) ?? fallback;

const OVERLINE_SX = { color: "text.secondary", letterSpacing: "0.08em", lineHeight: 1.5 };

const accordionSx = (radius: string) => ({
  borderRadius: radius,
  overflow: "hidden",
  "&::before": { display: "none" },
  "& > .MuiAccordionSummary-root": { minHeight: 48, px: 2, bgcolor: "transparent" },
  "& > .MuiAccordionSummary-root .MuiAccordionSummary-content": { my: 1.25 },
});

const ITEM_SX = (theme: Theme) => ({
  ...accordionSx("12px"),
  bgcolor: `rgba(${theme.vars?.palette.primary.mainChannel} / 0.08)`,
  borderColor: `rgba(${theme.vars?.palette.primary.mainChannel} / 0.35)`,
});

function CapabilitySection({ title, items }: { title: string; items: Capability[] }) {
  return (
    <Accordion variant="outlined" disableGutters sx={accordionSx("12px")}>
      <AccordionSummary expandIcon={<ChevronDown size={18} />}>
        <Stack direction="row" spacing={1.5} alignItems="center">
          <Typography variant="body2" fontWeight={600}>
            {title}
          </Typography>
          <Chip label={`Total: ${items.length}`} size="small" color="primary" variant="outlined" />
        </Stack>
      </AccordionSummary>
      <AccordionDetails sx={{ px: 2, pt: 1, pb: 2 }}>
        {items.length === 0 ? (
          <Typography variant="body2" color="text.secondary">
            The server reported no {title.toLowerCase()}.
          </Typography>
        ) : (
          <Stack spacing={1.5}>
            {items.map((item, index) => {
              const name = nameOf(item, `${title.slice(0, -1)} ${index + 1}`);
              const key = `${name}-${index}`;
              return (
                <Accordion
                  key={key}
                  variant="outlined"
                  disableGutters
                  sx={ITEM_SX}
                >
                  <AccordionSummary expandIcon={<ChevronDown size={16} />}>
                    <Typography variant="body1" fontWeight={600} sx={{ wordBreak: "break-word" }}>
                      {name}
                    </Typography>
                  </AccordionSummary>
                  <AccordionDetails sx={{ px: 2, pt: 0, pb: 1.5 }}>
                    <Divider sx={{ mx: -2, mb: 1.5 }} />
                    <Typography variant="body2" color="text.secondary">
                      {text(item.description) ?? text(item.uri) ?? "No description."}
                    </Typography>
                  </AccordionDetails>
                </Accordion>
              );
            })}
          </Stack>
        )}
      </AccordionDetails>
    </Accordion>
  );
}

/** A fetched MCP server's name, version, MCP versions and capabilities. */
export function UpstreamServerInfo({ info }: { info: MCPServerInfoFetchResponse }) {
  const name = text(info.serverInfo?.name);
  const version = text(info.serverInfo?.version);
  // MCP versions are dates, so a string sort orders them.
  const versions = [...(info.supportedVersions ?? [])].sort().reverse();

  return (
    <Card variant="outlined" sx={{ height: "100%" }}>
      <CardContent sx={{ p: 3 }}>
        <Stack spacing={2}>
          <Typography variant="overline" sx={OVERLINE_SX}>
            Upstream server info
          </Typography>
          <Box
            sx={(theme) => ({
              p: 2.5,
              borderRadius: "12px",
              border: 1,
              borderColor: "primary.main",
              bgcolor: `rgba(${theme.vars?.palette.primary.mainChannel} / 0.06)`,
            })}
          >
            <Stack spacing={1.5}>
              <Stack direction="row" spacing={1.5} alignItems="center" flexWrap="wrap" useFlexGap>
                <Typography variant="subtitle1" fontWeight={600} sx={{ wordBreak: "break-word" }}>
                  {name ?? "Unnamed server"}
                </Typography>
                {version && (
                  <Chip label={version.startsWith("v") ? version : `v${version}`} size="small" variant="outlined" />
                )}
              </Stack>
              {versions.length > 0 && (
                <Stack spacing={1}>
                  <Typography variant="body2" color="text.secondary">
                    Supported MCP versions
                  </Typography>
                  <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
                    {versions.map((v, i) => (
                      <Chip
                        key={v}
                        label={i === 0 ? `${v} · Latest` : v}
                        size="small"
                        color={i === 0 ? "primary" : "default"}
                        variant="outlined"
                      />
                    ))}
                  </Stack>
                </Stack>
              )}
            </Stack>
          </Box>
          <Typography variant="overline" sx={{ ...OVERLINE_SX, pt: 1 }}>
            Capabilities
          </Typography>
          <CapabilityAccordions {...info} />
        </Stack>
      </CardContent>
    </Card>
  );
}

export function CapabilityAccordions({
  tools = [],
  resources = [],
  prompts = [],
}: {
  tools?: Capability[];
  resources?: Capability[];
  prompts?: Capability[];
}) {
  return (
    <Stack spacing={1.5}>
      <CapabilitySection title="Tools" items={tools} />
      <CapabilitySection title="Resources" items={resources} />
      <CapabilitySection title="Prompts" items={prompts} />
    </Stack>
  );
}
