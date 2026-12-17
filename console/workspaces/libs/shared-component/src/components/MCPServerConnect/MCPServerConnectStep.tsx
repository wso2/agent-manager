/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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
import { INPUT_LIMITS } from "@agent-management-platform/types";
import { TextInput } from "@agent-management-platform/views";
import {
  Accordion,
  AccordionDetails,
  AccordionSummary,
  Alert,
  Box,
  Button,
  Card,
  CardContent,
  CircularProgress,
  Divider,
  Grid,
  Stack,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { ChevronDown, HelpCircle, Zap } from "@wso2/oxygen-ui-icons-react";
import { UpstreamServerInfo } from "./UpstreamServerInfo";
import type { MCPServerConnection } from "./useMCPServerConnection";

const ADVANCED_SX = {
  borderRadius: "12px",
  overflow: "hidden",
  "&::before": { display: "none" },
  "& .MuiAccordionSummary-root": { minHeight: 48, px: 2 },
  "& .MuiAccordionSummary-content": { my: 1.5 },
};

export interface MCPServerConnectStepProps {
  connection: MCPServerConnection;
  onCancel: () => void;
  /** Offered once the server's info is fetched. */
  onNext: () => void;
}

/**
 * The first step of a page that starts from an MCP server's URL: enter it, with a credential
 * if it needs one, fetch what the server offers and review it.
 */
export function MCPServerConnectStep({ connection, onCancel, onNext }: MCPServerConnectStepProps) {
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const canFetch = Boolean(connection.url.trim()) && !connection.isFetching;

  const connectForm = (
    <Stack spacing={1}>
      <Box>
        <TextInput
          label="MCP server URL"
          placeholder="e.g. https://mcp.example.com/mcp"
          maxLength={INPUT_LIMITS.URL}
          hideCharacterCount
          value={connection.url}
          onChange={(e) => connection.setUrl(e.target.value)}
        />
        <Button
          variant="text"
          size="small"
          startIcon={<Zap size={16} />}
          onClick={() => void connection.fetchSample()}
          disabled={connection.isFetching}
          sx={{ mt: 1 }}
        >
          Try with sample URL
        </Button>
      </Box>
      <Accordion
        variant="outlined"
        disableGutters
        expanded={advancedOpen}
        onChange={(_, open) => setAdvancedOpen(open)}
        sx={ADVANCED_SX}
      >
        <AccordionSummary expandIcon={<ChevronDown size={18} />}>
          <Stack direction="row" spacing={1} alignItems="center">
            <Typography variant="body2" fontWeight={500}>
              Advanced configurations
            </Typography>
            <Tooltip title="Add a header when the server needs a credential to connect.">
              <Box
                component="span"
                aria-label="About advanced configurations"
                sx={{ display: "inline-flex", color: "text.secondary" }}
              >
                <HelpCircle size={16} />
              </Box>
            </Tooltip>
          </Stack>
        </AccordionSummary>
        <AccordionDetails sx={{ px: 2, pt: 0, pb: 2 }}>
          <Divider sx={{ mx: -2, mb: 2 }} />
          <Stack spacing={1.5}>
            <Typography variant="body2" fontWeight={600}>
              Configure authentication header
            </Typography>
            <Grid container spacing={2}>
              <Grid size={{ xs: 12, md: 6, xl: 4 }}>
                <TextInput
                  label="Header"
                  placeholder="e.g. Authorization"
                  maxLength={INPUT_LIMITS.KEY}
                  hideCharacterCount
                  value={connection.authHeader}
                  onChange={(e) => connection.setAuthHeader(e.target.value)}
                />
              </Grid>
              <Grid size={{ xs: 12, md: 6, xl: 8 }}>
                <TextInput
                  label="Value"
                  placeholder="e.g. Bearer <token>"
                  type="password"
                  showPasswordToggle
                  maxLength={INPUT_LIMITS.SECRET}
                  hideCharacterCount
                  value={connection.authValue}
                  onChange={(e) => connection.setAuthValue(e.target.value)}
                />
              </Grid>
            </Grid>
          </Stack>
        </AccordionDetails>
      </Accordion>
      {connection.fetchError && <Alert severity="error">{connection.fetchError}</Alert>}
    </Stack>
  );

  return (
    <Grid container spacing={3} alignItems="flex-start" sx={{ mt: -2 }}>
      <Grid size={{ xs: 12, md: 6, lg: 5 }}>
        <Stack spacing={2.5}>
          <Card variant="outlined">
            <CardContent sx={{ p: 3 }}>{connectForm}</CardContent>
          </Card>
          <Stack direction="row" spacing={1}>
            <Button variant="outlined" onClick={onCancel}>
              Cancel
            </Button>
            {connection.info ? (
              <Button variant="contained" onClick={onNext}>
                Next
              </Button>
            ) : (
              <Button
                variant="contained"
                onClick={() => void connection.fetchInfo()}
                disabled={!canFetch}
                startIcon={connection.isFetching ? <CircularProgress size={16} aria-label="Fetching server info" /> : undefined}
              >
                Fetch server info
              </Button>
            )}
          </Stack>
        </Stack>
      </Grid>
      {connection.info && (
        <Grid size={{ xs: 12, md: 6, lg: 7 }}>
          <UpstreamServerInfo info={connection.info} />
        </Grid>
      )}
    </Grid>
  );
}
