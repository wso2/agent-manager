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

import { Chip, Stack, Typography } from "@wso2/oxygen-ui";

type Capability = Record<string, unknown>;

const nameOf = (item: Capability) =>
  typeof item.name === "string" ? item.name : typeof item.uri === "string" ? item.uri : "";
const descriptionOf = (item: Capability) =>
  typeof item.description === "string" ? item.description : undefined;

function Section({ title, items }: { title: string; items: Capability[] }) {
  if (items.length === 0) return null;
  return (
    <Stack spacing={1}>
      <Stack direction="row" spacing={1} alignItems="center">
        <Typography variant="subtitle2">{title}</Typography>
        <Chip label={items.length} size="small" variant="outlined" />
      </Stack>
      {items.map((item, index) => (
        <Stack key={`${nameOf(item)}-${index}`} spacing={0.25}>
          <Typography variant="body2" sx={{ fontFamily: "monospace" }}>
            {nameOf(item)}
          </Typography>
          {descriptionOf(item) && (
            <Typography variant="caption" color="text.secondary">
              {descriptionOf(item)}
            </Typography>
          )}
        </Stack>
      ))}
    </Stack>
  );
}

/** What an MCP server offers: its tools, prompts and resources. */
export function MCPServerCapabilities({
  tools = [],
  prompts = [],
  resources = [],
}: {
  tools?: Capability[];
  prompts?: Capability[];
  resources?: Capability[];
}) {
  if (tools.length + prompts.length + resources.length === 0) {
    return (
      <Typography variant="body2" color="text.secondary">
        The server reported no tools, prompts or resources.
      </Typography>
    );
  }
  return (
    <Stack spacing={2}>
      <Section title="Tools" items={tools} />
      <Section title="Prompts" items={prompts} />
      <Section title="Resources" items={resources} />
    </Stack>
  );
}
