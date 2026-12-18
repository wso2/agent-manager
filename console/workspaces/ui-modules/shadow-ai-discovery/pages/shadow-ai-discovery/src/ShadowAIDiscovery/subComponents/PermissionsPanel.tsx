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

import { useMemo, useState } from "react";
import {
  Accordion,
  AccordionDetails,
  AccordionSummary,
  Box,
  IconButton,
  Link,
  Stack,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import {
  Check,
  ChevronDown,
  Copy,
  ExternalLink,
  Eye,
  KeyRound,
  ShieldCheck,
  Wrench,
} from "@wso2/oxygen-ui-icons-react";
import type { ShadowPermissionSpec, ShadowProviderSpec } from "@agent-management-platform/types";

/** A policy document, pretty-printed, with a copy button. */
export function CopyBlock({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  const pretty = useMemo(() => {
    try {
      return JSON.stringify(JSON.parse(text), null, 2);
    } catch {
      return text;
    }
  }, [text]);
  return (
    <Box
      sx={{
        position: "relative",
        border: 1,
        borderColor: "divider",
        borderRadius: 1,
        bgcolor: "action.hover",
      }}
    >
      <Box
        component="pre"
        sx={{ m: 0, p: 1.5, pr: 5, overflowX: "auto", fontSize: 12, maxHeight: 260 }}
      >
        {pretty}
      </Box>
      <Tooltip title={copied ? "Copied" : "Copy"}>
        <IconButton
          size="small"
          aria-label="Copy policy"
          sx={{ position: "absolute", top: 4, right: 4 }}
          onClick={() =>
            void navigator.clipboard
              ?.writeText(pretty)
              .then(() => setCopied(true))
              .catch(() => setCopied(false))
          }
        >
          {copied ? <Check size={16} /> : <Copy size={16} />}
        </IconButton>
      </Tooltip>
    </Box>
  );
}

function GroupTitle({ icon, children }: { icon: React.ReactNode; children: React.ReactNode }) {
  return (
    <Stack direction="row" spacing={1} alignItems="center" sx={{ mb: 0.75 }}>
      <Box sx={{ color: "text.secondary", display: "flex" }}>{icon}</Box>
      <Typography variant="body2" fontWeight={600}>
        {children}
      </Typography>
    </Stack>
  );
}

/** What Agent Manager reads: a checked list. */
function ReadsList({ items }: { items: string[] }) {
  return (
    <Stack spacing={0.75}>
      {items.map((it) => (
        <Stack key={it} direction="row" spacing={1} alignItems="flex-start">
          <Box sx={{ color: "success.main", display: "flex", mt: "3px" }} aria-hidden>
            <Check size={14} />
          </Box>
          <Typography variant="body2" color="text.secondary">
            {it}
          </Typography>
        </Stack>
      ))}
    </Stack>
  );
}

/** How to set it up: numbered steps. */
function StepsList({ items }: { items: string[] }) {
  return (
    <Stack component="ol" spacing={0.75} sx={{ m: 0, pl: 0, listStyle: "none" }}>
      {items.map((it, i) => (
        <Stack key={it} component="li" direction="row" spacing={1} alignItems="flex-start">
          <Box
            sx={{
              minWidth: 20,
              height: 20,
              borderRadius: "50%",
              bgcolor: "action.selected",
              display: "flex",
              alignItems: "center",
              justifyContent: "center",
              fontSize: 11,
              fontWeight: 600,
              mt: "1px",
            }}
          >
            {i + 1}
          </Box>
          <Typography variant="body2" color="text.secondary">
            {it}
          </Typography>
        </Stack>
      ))}
    </Stack>
  );
}

/**
 * One credential or source: a collapsible section with what is read, how to
 * set it up and the policy.
 */
export function Section({
  p,
  defaultExpanded = true,
}: {
  p: ShadowPermissionSpec;
  defaultExpanded?: boolean;
}) {
  return (
    <Accordion
      defaultExpanded={defaultExpanded}
      disableGutters
      variant="outlined"
      sx={{ "&&": { m: 0, borderRadius: 1 }, "&::before": { display: "none" } }}
    >
      <AccordionSummary expandIcon={<ChevronDown size={18} />} sx={{ px: 2 }}>
        <Stack direction="row" spacing={1.5} alignItems="flex-start" sx={{ minWidth: 0 }}>
          <Box sx={{ color: "primary.main", display: "flex", mt: "2px" }} aria-hidden>
            <KeyRound size={18} />
          </Box>
          <Box sx={{ minWidth: 0 }}>
            <Typography variant="subtitle2">{p.title}</Typography>
            {p.summary && (
              <Typography variant="caption" color="text.secondary" component="p">
                {p.summary}
              </Typography>
            )}
          </Box>
        </Stack>
      </AccordionSummary>
      <AccordionDetails sx={{ px: 2, pb: 2, pt: 0 }}>
        <Stack spacing={2}>
          {p.reads && p.reads.length > 0 && (
            <Box>
              <GroupTitle icon={<Eye size={16} />}>What Agent Manager reads</GroupTitle>
              <ReadsList items={p.reads} />
            </Box>
          )}
          {p.items.length > 0 && (
            <Box>
              <GroupTitle icon={<Wrench size={16} />}>How to set it up</GroupTitle>
              <StepsList items={p.items} />
            </Box>
          )}
          {p.policy && (
            <Box>
              <GroupTitle icon={<ShieldCheck size={16} />}>Least-privilege policy</GroupTitle>
              <CopyBlock text={p.policy} />
            </Box>
          )}
          {p.note && (
            <Typography variant="caption" color="text.secondary" component="p">
              {p.note}
            </Typography>
          )}
        </Stack>
      </AccordionDetails>
    </Accordion>
  );
}

/**
 * A provider's official documentation as worded links that open in a new
 * tab ("GitHub documentation"), without showing the addresses.
 */
export function DocLinks({ spec }: { spec: ShadowProviderSpec }) {
  return (
    <Stack spacing={0.5} sx={{ mt: 0.5 }} alignItems="flex-start">
      {spec.docs.map((d, i) => (
        <Link
          key={d}
          href={d}
          target="_blank"
          rel="noopener noreferrer"
          variant="body2"
          sx={{ display: "inline-flex", alignItems: "center", gap: 0.5 }}
        >
          {spec.displayName} documentation
          {spec.docs.length > 1 ? ` (${i + 1} of ${spec.docs.length})` : ""}
          <ExternalLink size={14} aria-hidden />
        </Link>
      ))}
    </Stack>
  );
}
