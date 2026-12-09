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
  Alert,
  AlertTitle,
  Box,
  Button,
  Chip,
  IconButton,
  Link,
  ListingTable,
  Skeleton,
  Stack,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { Key, Lock, Plus, RefreshCw, ShieldOff, Trash } from "@wso2/oxygen-ui-icons-react";
import { Link as RouterLink } from "react-router-dom";
import {
  useCreateModelAPIKey,
  useListModelAPIKeys,
  useListModelConsumers,
  useRevokeModelAPIKey,
  useRotateModelAPIKey,
} from "@agent-management-platform/api-client";
import {
  formatRelativeTime,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import { StateNotice, TextInput } from "@agent-management-platform/views";
import type { APIKeyInfo, ModelDocument } from "@agent-management-platform/types";
import { useEndpoints } from "../../hooks/useModelsData";
import { keysNotNeeded } from "../../utils/apiKeys";
import { refusalFromError } from "../../utils/refusals";
import { agentConfigurePath, endpointsPath } from "../../utils/paths";
import { SectionCard } from "../../subComponents/SectionCard";
import { GenerateKeyDialog } from "./GenerateKeyDialog";

export interface ModelKeysTabProps {
  orgId: string;
  model: ModelDocument;
}

const capitalize = (value: string) => value.charAt(0).toUpperCase() + value.slice(1);

const formatDate = (value: string | undefined) => {
  if (!value) return "Never";
  const d = new Date(value);
  return Number.isNaN(d.getTime()) ? value : d.toLocaleDateString();
};

/** The Model's API keys: issued here (rotate, revoke) and issued to agents (read-only). */
export function ModelKeysTab({ orgId, model }: ModelKeysTabProps) {
  const modelId = model.metadata.name;
  const { addConfirmation } = useConfirmationDialog();
  const { byName, isLoading: endpointsLoading } = useEndpoints(orgId);
  const endpointNames = model.spec.endpoints?.length ? model.spec.endpoints : ["openai"];
  const [uncheckable, setUncheckable] = useState(false);
  const notNeeded = uncheckable || (!endpointsLoading && keysNotNeeded(endpointNames, byName));

  const keys = useListModelAPIKeys({ orgName: orgId, modelId }, { enabled: !notNeeded });
  const consumers = useListModelConsumers({ orgName: orgId, modelId });
  const { mutateAsync: createKey, isPending: creating } = useCreateModelAPIKey({
    showError: false,
  });
  const { mutateAsync: rotateKey } = useRotateModelAPIKey();
  const { mutate: revokeKey } = useRevokeModelAPIKey();

  const [dialogOpen, setDialogOpen] = useState(false);
  const [dialogKey, setDialogKey] = useState(0);
  const [dialogError, setDialogError] = useState<string>();
  const [shown, setShown] = useState<{ name: string; value: string; verb: string }>();

  const keyList = keys.data?.keys ?? [];
  const projectOf = (k: APIKeyInfo) =>
    consumers.data?.consumers.find(
      (c) =>
        c.consumerName === k.managedBy?.agentName &&
        c.configurationName === k.managedBy?.configurationName,
    )?.projectName;

  const generate = async ({ name, expiresAt }: { name: string; expiresAt?: string }) => {
    setDialogError(undefined);
    try {
      const res = await createKey({
        params: { orgName: orgId, modelId },
        body: { name, displayName: name, ...(expiresAt ? { expiresAt } : {}) },
      });
      setDialogOpen(false);
      setDialogKey((k) => k + 1);
      if (res.apiKey) setShown({ name, value: res.apiKey, verb: "created" });
    } catch (err) {
      const r = refusalFromError(err);
      if (r.code === "MODEL_KEY_UNCHECKABLE") {
        setDialogOpen(false);
        setUncheckable(true);
        return;
      }
      setDialogError(r.message);
    }
  };

  const confirmRotate = (key: APIKeyInfo) =>
    addConfirmation({
      analytics: { entity: "model-api-key", action: "rotate" },
      title: `Rotate ${key.name}?`,
      description: "The old key will be revoked and can't be used any more.",
      confirmButtonText: "Rotate",
      onConfirm: () => {
        rotateKey({ params: { orgName: orgId, modelId, keyName: key.name }, body: {} })
          .then((res) => {
            if (res.apiKey) setShown({ name: key.name, value: res.apiKey, verb: "rotated" });
          })
          .catch(() => undefined);
      },
    });

  const confirmRevoke = (key: APIKeyInfo) =>
    addConfirmation({
      analytics: { entity: "model-api-key", action: "revoke" },
      title: `Revoke ${key.name}?`,
      description: "Clients that send this key are refused within a few seconds. This can't be undone.",
      confirmButtonText: "Revoke",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash size={16} />,
      onConfirm: () => revokeKey({ orgName: orgId, modelId, keyName: key.name }),
    });

  if (notNeeded) {
    return (
      <StateNotice
        contained
        icon={ShieldOff}
        title="API keys aren't needed for this model"
        description="Every endpoint this model is served on has API keys turned off, so anyone who can reach the gateway can call it. Turn API keys on for an endpoint to issue keys here."
        actions={
          <Button variant="outlined" component={RouterLink} to={endpointsPath(orgId)}>
            Go to endpoints
          </Button>
        }
      />
    );
  }

  return (
    <Stack spacing={2}>
      {shown && (
        <Alert severity="success" onClose={() => setShown(undefined)} sx={{ "& .MuiAlert-message": { flexGrow: 1 } }}>
          <AlertTitle>{`API key ${shown.name} ${shown.verb}`}</AlertTitle>
          <Typography variant="body2" sx={{ mb: 1 }}>
            Copy it now. You won&apos;t be able to see it again. It works on the gateway within a
            few seconds.
          </Typography>
          <TextInput
            size="small"
            value={shown.value}
            copyable
            copyTooltipText="Copy API key"
            slotProps={{ input: { readOnly: true }, htmlInput: { "aria-label": "New API key" } }}
          />
        </Alert>
      )}
      <SectionCard
        title="API keys"
        description={`Apps send one of these keys to call ${model.spec.modelName}. A key works only for this model. Endpoints with API keys turned off don't ask for one.`}
        action={
          <Button
            variant="contained"
            startIcon={<Plus size={16} />}
            onClick={() => {
              setDialogError(undefined);
              setDialogOpen(true);
            }}
            sx={{ flexShrink: 0 }}
          >
            Generate API key
          </Button>
        }
      >
        {keys.isLoading ? (
          <Skeleton variant="rounded" height={120} />
        ) : keys.isError ? (
          <Alert severity="error">The model&apos;s API keys could not be loaded. Reload the page.</Alert>
        ) : keyList.length === 0 ? (
          <StateNotice
            compact
            icon={Key}
            title="No API keys yet"
            description="Generate a key for a client that calls this model."
          />
        ) : (
          <ListingTable.Container>
            <ListingTable>
              <ListingTable.Head>
                <ListingTable.Row>
                  <ListingTable.Cell>Name</ListingTable.Cell>
                  <ListingTable.Cell>Key</ListingTable.Cell>
                  <ListingTable.Cell>Status</ListingTable.Cell>
                  <ListingTable.Cell>Expires</ListingTable.Cell>
                  <ListingTable.Cell>Created</ListingTable.Cell>
                  <ListingTable.Cell align="right">Actions</ListingTable.Cell>
                </ListingTable.Row>
              </ListingTable.Head>
              <ListingTable.Body>
                {keyList.map((k) => {
                  const project = projectOf(k);
                  return (
                    <ListingTable.Row key={k.name}>
                      <ListingTable.Cell>
                        <Typography variant="body2" sx={{ overflowWrap: "anywhere" }}>
                          {k.name}
                        </Typography>
                        {k.managedBy && (
                          <Typography variant="caption" color="text.secondary" component="div">
                            {"Agent "}
                            {project ? (
                              <Link
                                component={RouterLink}
                                to={agentConfigurePath(orgId, project, k.managedBy.agentName)}
                              >
                                {k.managedBy.agentName}
                              </Link>
                            ) : (
                              k.managedBy.agentName
                            )}
                            {` · ${k.managedBy.configurationName}`}
                          </Typography>
                        )}
                      </ListingTable.Cell>
                      <ListingTable.Cell>
                        <Typography variant="body2" component="code">
                          {k.maskedApiKey}
                        </Typography>
                      </ListingTable.Cell>
                      <ListingTable.Cell>
                        <Chip
                          label={capitalize(k.status)}
                          size="small"
                          variant="outlined"
                          color={k.status === "active" ? "success" : "default"}
                        />
                      </ListingTable.Cell>
                      <ListingTable.Cell>{formatDate(k.expiresAt)}</ListingTable.Cell>
                      <ListingTable.Cell>{formatRelativeTime(k.createdAt)}</ListingTable.Cell>
                      <ListingTable.Cell align="right">
                        {k.managedBy ? (
                          <Tooltip title="Managed from the agent's model configuration">
                            <Box
                              component="span"
                              tabIndex={0}
                              aria-label={`${k.name} is managed from the agent's model configuration`}
                              sx={{ display: "inline-flex", p: 0.75, color: "text.secondary" }}
                            >
                              <Lock size={16} />
                            </Box>
                          </Tooltip>
                        ) : (
                          <Stack direction="row" spacing={0.5} justifyContent="flex-end">
                            <Tooltip title="Rotate">
                              <IconButton
                                size="small"
                                aria-label={`Rotate ${k.name}`}
                                onClick={() => confirmRotate(k)}
                              >
                                <RefreshCw size={16} />
                              </IconButton>
                            </Tooltip>
                            <Tooltip title="Revoke">
                              <IconButton
                                size="small"
                                aria-label={`Revoke ${k.name}`}
                                onClick={() => confirmRevoke(k)}
                              >
                                <Trash size={16} />
                              </IconButton>
                            </Tooltip>
                          </Stack>
                        )}
                      </ListingTable.Cell>
                    </ListingTable.Row>
                  );
                })}
              </ListingTable.Body>
            </ListingTable>
          </ListingTable.Container>
        )}
      </SectionCard>
      <GenerateKeyDialog
        key={dialogKey}
        open={dialogOpen}
        keys={keyList}
        isPending={creating}
        error={dialogError}
        onCancel={() => setDialogOpen(false)}
        onGenerate={(input) => void generate(input)}
      />
    </Stack>
  );
}
