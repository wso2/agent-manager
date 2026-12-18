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

import { useState, useEffect, useRef } from "react";
import { Box, Typography, Button, CircularProgress } from "@wso2/oxygen-ui";
import { KeyRound } from "@wso2/oxygen-ui-icons-react";
import { CommandBlock, StepNumberBadge, useConfirmationDialog } from "@agent-management-platform/shared-component";
import {
  TokenExpirySelector,
  DEFAULT_TOKEN_EXPIRY,
  useIsUIModuleInstalled,
} from "@agent-management-platform/views";
import {
  extractServerErrorMessage,
  isSpanKeyNoAnswer,
  useSpanKey,
} from "@agent-management-platform/api-client";
import { useFeatureAccess } from "@agent-management-platform/feature-management";

interface TokenGenerationStepProps {
  stepNumber: number;
  orgName: string;
  projName: string;
  agentName: string;
  environment?: string;
  onTokenGenerated?: (token: string) => void;
  // When true, mint a token once automatically on first open (right after agent creation).
  // Subsequent opens require an explicit Generate click.
  autoGenerate?: boolean;
}

export const TokenGenerationStep = ({
  stepNumber,
  orgName,
  projName,
  agentName,
  environment,
  onTokenGenerated,
  autoGenerate = false,
}: TokenGenerationStepProps) => {
  const [duration, setDuration] = useState<string>(DEFAULT_TOKEN_EXPIRY);
  const [enabled, setEnabled] = useState(false);
  const autoGenFired = useRef(false);
  const { addConfirmation } = useConfirmationDialog();
  const canManageTokens = useFeatureAccess("agent_token_manage");
  // The key is the agent's span key, which the observability module's data plane signs: asked
  // for only once the module is known to be on.
  const observability = useIsUIModuleInstalled("ai-observability");
  const observabilityOff = observability === false;

  // Session-scoped guard so a reopen never silently re-mints (#1140). Scoped per
  // (org, project, agent, environment).
  const sessionKey = `amp-token-generated:${orgName}:${projName}:${agentName}:${environment ?? ""}`;

  const { data, isFetching, error, refetch } = useSpanKey(
    { agentName, projName, orgName },
    { expires_in: duration },
    enabled && observability === true,
    environment,
  );
  const token = data?.token ?? null;

  useEffect(() => {
    if (data?.token) onTokenGenerated?.(data.token);
  }, [data?.token, onTokenGenerated]);

  // Mints once: setEnabled(true) triggers the first fetch; a later regenerate uses refetch().
  const generate = () => {
    try {
      sessionStorage.setItem(sessionKey, "1");
    } catch {
      // sessionStorage may be unavailable (private mode); the query still works.
    }
    if (enabled) {
      refetch();
    } else {
      setEnabled(true);
    }
  };

  // Auto-generate exactly once on first open after creation.
  useEffect(() => {
    if (!autoGenerate || !canManageTokens || autoGenFired.current) return;
    let alreadyGenerated = false;
    try {
      alreadyGenerated = sessionStorage.getItem(sessionKey) === "1";
    } catch {
      alreadyGenerated = false;
    }
    if (!alreadyGenerated) {
      autoGenFired.current = true;
      generate();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [autoGenerate, canManageTokens, sessionKey]);

  const handleGenerateClick = () => {
    let alreadyGenerated = false;
    try {
      alreadyGenerated = sessionStorage.getItem(sessionKey) === "1";
    } catch {
      alreadyGenerated = false;
    }
    // Confirm whenever a token was already minted this session (in-state token or session flag).
    if (token || alreadyGenerated) {
      // Regenerating: confirm first, since a new token must be reconfigured wherever it is used.
      addConfirmation({
        analytics: { entity: "agent-api-key", action: "regenerate" },
        title: "Regenerate API key?",
        description:
          "A new API key will be generated. Previously configured keys remain valid until they expire.",
        confirmButtonText: "Regenerate",
        onConfirm: generate,
      });
      return;
    }
    generate();
  };

  const displayToken = token || "ey***";

  if (observabilityOff) {
    return (
      <Box display="flex" gap={1} flexDirection="column">
        <Box display="flex" alignItems="center" gap={1}>
          <StepNumberBadge stepNumber={stepNumber} />
          <Typography variant="body1">Generate API Key</Typography>
        </Box>
        <Typography variant="body2" color="textSecondary">
          Observability is off, so agents need no API key for traces.
        </Typography>
      </Box>
    );
  }

  return (
    <Box display="flex" gap={1} flexDirection="column">
      <Box display="flex" alignItems="center" gap={1} justifyContent="space-between">
        <Box display="flex" alignItems="center" gap={1}>
          <StepNumberBadge stepNumber={stepNumber} />
          <Typography variant="body1">Generate API Key</Typography>
        </Box>

        <Box display="flex" gap={1} alignItems="center">
          <Typography variant="body2" color="textSecondary">
            Token Duration
          </Typography>
          <TokenExpirySelector value={duration} onChange={setDuration} disabled={isFetching} />

          {canManageTokens && (
            <Button
              variant="text"
              onClick={handleGenerateClick}
              disabled={isFetching}
              startIcon={isFetching ? <CircularProgress size={16} /> : <KeyRound size={16} />}
              size="small"
            >
              {isFetching ? "Generating..." : token ? "Regenerate" : "Generate"}
            </Button>
          )}
        </Box>
      </Box>

      <Box display="flex" flexDirection="column" gap={1}>
        {error ? (
          <Box display="flex" alignItems="center" gap={1}>
            <Typography variant="body2" color="error">
              {isSpanKeyNoAnswer(error)
                ? "The observability data plane didn't answer. Check that observability-controller is running, then try again."
                : (extractServerErrorMessage(error) ?? "Failed to generate the API key. Please try again.")}
            </Typography>
            {canManageTokens && (
              <Button variant="text" size="small" onClick={generate} disabled={isFetching}>
                Try again
              </Button>
            )}
          </Box>
        ) : null}

        <CommandBlock
          display={displayToken}
          copyLabel="API key"
          language="text"
          analyticsId="api-key"
        />

        <Typography variant="body2" color="textSecondary">
          {token
            ? "Token generated successfully. Copy it now as you won't be able to see it again."
            : "Generate an API key for this agent."}
        </Typography>
      </Box>
    </Box>
  );
};
