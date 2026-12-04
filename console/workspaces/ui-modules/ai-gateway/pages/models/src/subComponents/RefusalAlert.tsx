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

import type { ReactNode } from "react";
import { Alert, AlertTitle, Box, Link, Stack, Typography } from "@wso2/oxygen-ui";
import { Link as RouterLink, useParams } from "react-router-dom";
import type { EndpointModelIssue } from "@agent-management-platform/types";
import type { Refusal } from "../utils/refusals";
import { modelPath } from "../utils/paths";
import { AffectedAgentsList } from "./AffectedAgentsList";

export interface EndpointModelsListProps {
  models: EndpointModelIssue[];
  /** Display names by Model name, when the page has them. */
  displayNames?: Record<string, string>;
}

/** Models an endpoint change concerns, each linking to its page, with the server's why. */
export function EndpointModelsList({ models, displayNames = {} }: EndpointModelsListProps) {
  const { orgId = "" } = useParams<{ orgId: string }>();
  return (
    <Box component="ul" sx={{ m: 0, pl: 2.5 }}>
      {models.map((m) => (
        <Box component="li" key={m.model} sx={{ py: 0.25 }}>
          <Typography variant="body2" component="span">
            <Link component={RouterLink} to={modelPath(orgId, m.model)}>
              {displayNames[m.model] ?? m.model}
            </Link>
            {displayNames[m.model] ? ` · ${m.model}` : ""}
          </Typography>
          {m.reason && (
            <Typography variant="caption" color="text.secondary" component="div">
              {m.reason}
            </Typography>
          )}
        </Box>
      ))}
    </Box>
  );
}

export interface RefusalAlertProps {
  refusal: Refusal;
  /** e.g. "Can't delete Support Router", or refusalTitle(code, fallback). */
  title: string;
  /** Replaces the server's message as the lead sentence. */
  lead?: ReactNode;
  /** A closing hint under the list. */
  footer?: ReactNode;
  displayNames?: Record<string, string>;
  onClose?: () => void;
}

/** A refused change: the server's message, then the agents or Models in the way. */
export function RefusalAlert({
  refusal,
  title,
  lead,
  footer,
  displayNames,
  onClose,
}: RefusalAlertProps) {
  return (
    <Alert severity="error" onClose={onClose} sx={{ "& .MuiAlert-message": { width: "100%" } }}>
      <AlertTitle>{title}</AlertTitle>
      <Stack spacing={1}>
        <Typography variant="body2">{lead ?? refusal.message}</Typography>
        {refusal.kind === "bindings" && <AffectedAgentsList bindings={refusal.bindings} />}
        {refusal.kind === "models" && (
          <EndpointModelsList models={refusal.models} displayNames={displayNames} />
        )}
        {footer && <Typography variant="body2">{footer}</Typography>}
      </Stack>
    </Alert>
  );
}
