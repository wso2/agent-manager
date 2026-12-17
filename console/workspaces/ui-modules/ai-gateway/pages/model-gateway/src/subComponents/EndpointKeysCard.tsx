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

import { useEffect, useState } from "react";
import {
  Alert,
  AlertTitle,
  Box,
  CircularProgress,
  Button,
  Chip,
  IconButton,
  Link,
  ListingTable,
  Stack,
  TablePagination,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { Key, Lock, Plus, RefreshCw, Trash } from "@wso2/oxygen-ui-icons-react";
import { Link as RouterLink } from "react-router-dom";
import {
  useCreateModelEndpointAPIKey,
  useListModelEndpointAPIKeys,
  useRevokeModelEndpointAPIKey,
  useRotateModelEndpointAPIKey,
} from "@agent-management-platform/api-client";
import {
  agentConfigurePath,
  formatRelativeTime,
  refusalFromError,
  ViewSectionCard,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import { StateNotice, TextInput } from "@agent-management-platform/views";
import type { APIKeyInfo } from "@agent-management-platform/types";
import { GenerateKeyDialog } from "./GenerateKeyDialog";

export interface EndpointKeysCardProps {
  orgId: string;
  /** The endpoint's name (metadata.name). */
  endpointId: string;
}

const capitalize = (value: string) => value.charAt(0).toUpperCase() + value.slice(1);

const formatDate = (value: string | undefined) => {
  if (!value) return "Never";
  const d = new Date(value);
  return Number.isNaN(d.getTime()) ? value : d.toLocaleDateString();
};

/**
 * The endpoint's API keys: clients authenticate at the endpoint they call, so a key calls every
 * model the endpoint serves. Keys issued here can be rotated and revoked; agents' keys are
 * read-only and managed from the agent's model configuration.
 */
export function EndpointKeysCard({ orgId, endpointId }: EndpointKeysCardProps) {
  const { addConfirmation } = useConfirmationDialog();
  const [uncheckable, setUncheckable] = useState(false);
  const params = { orgName: orgId, endpointId };

  const keys = useListModelEndpointAPIKeys(params, { enabled: !uncheckable });
  const { mutateAsync: createKey, isPending: creating } = useCreateModelEndpointAPIKey({
    showError: false,
  });
  const { mutateAsync: rotateKey } = useRotateModelEndpointAPIKey();
  const { mutate: revokeKey } = useRevokeModelEndpointAPIKey();

  const [dialogOpen, setDialogOpen] = useState(false);
  const [dialogKey, setDialogKey] = useState(0);
  const [dialogError, setDialogError] = useState<string>();
  const [shown, setShown] = useState<{ name: string; value: string; verb: string }>();

  const keyList = keys.data?.keys ?? [];
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(5);
  useEffect(() => {
    if (page !== 0 && page * rowsPerPage >= keyList.length) setPage(0);
  }, [keyList.length, page, rowsPerPage]);
  const pagedKeys = keyList.slice(page * rowsPerPage, page * rowsPerPage + rowsPerPage);

  const generate = async ({ name, expiresAt }: { name: string; expiresAt?: string }) => {
    setDialogError(undefined);
    try {
      const res = await createKey({
        params,
        body: { name, displayName: name, ...(expiresAt ? { expiresAt } : {}) },
      });
      setDialogOpen(false);
      setDialogKey((k) => k + 1);
      if (res.apiKey) setShown({ name, value: res.apiKey, verb: "created" });
    } catch (err) {
      const r = refusalFromError(err);
      if (r.code === "ENDPOINT_KEY_UNCHECKABLE") {
        setDialogOpen(false);
        setUncheckable(true);
        return;
      }
      setDialogError(r.message);
    }
  };

  const confirmRotate = (key: APIKeyInfo) =>
    addConfirmation({
      analytics: { entity: "model-endpoint-api-key", action: "rotate" },
      title: `Rotate ${key.name}?`,
      description: "The old key will be revoked and can't be used any more.",
      confirmButtonText: "Rotate",
      onConfirm: () => {
        rotateKey({ params: { ...params, keyName: key.name }, body: {} })
          .then((res) => {
            if (res.apiKey) setShown({ name: key.name, value: res.apiKey, verb: "rotated" });
          })
          .catch(() => undefined);
      },
    });

  const confirmRevoke = (key: APIKeyInfo) =>
    addConfirmation({
      analytics: { entity: "model-endpoint-api-key", action: "revoke" },
      title: `Revoke ${key.name}?`,
      description:
        "Clients that send this key are refused within a few seconds. This can't be undone.",
      confirmButtonText: "Revoke",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash size={16} />,
      onConfirm: () => {
        // The key on show goes only once it is the one revoked, and the revoke succeeded.
        revokeKey(
          { ...params, keyName: key.name },
          { onSuccess: () => setShown((prev) => (prev?.name === key.name ? undefined : prev)) },
        );
      },
    });

  if (uncheckable) {
    return (
      <ViewSectionCard title="API keys">
        <Alert severity="info">
          This endpoint doesn&apos;t check API keys, so a key would authenticate nothing.
        </Alert>
      </ViewSectionCard>
    );
  }

  return (
    <Stack spacing={2}>
      {shown && (
        <Alert
          severity="success"
          onClose={() => setShown(undefined)}
          sx={{ "& .MuiAlert-message": { flexGrow: 1 } }}
        >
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
      <ViewSectionCard
        title="API keys"
        description="Clients send one of these keys as a bearer token to call this endpoint. A key works for every model the endpoint serves."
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
          <Box sx={{ display: "flex", justifyContent: "center", alignItems: "center", minHeight: 120 }}>
            <CircularProgress aria-label="Loading API keys" />
          </Box>
        ) : keys.isError ? (
          <Alert severity="error">
            The endpoint&apos;s API keys could not be loaded. Reload the page.
          </Alert>
        ) : keyList.length === 0 ? (
          <StateNotice
            compact
            icon={Key}
            title="No API keys yet"
            description="Generate a key for a client that calls this endpoint."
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
                {pagedKeys.map((k) => {
                  const project = k.managedBy?.projectName;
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
            {keyList.length > 5 && (
              <TablePagination
                component="div"
                count={keyList.length}
                page={page}
                rowsPerPage={rowsPerPage}
                onPageChange={(_e, newPage) => setPage(newPage)}
                onRowsPerPageChange={(e) => {
                  setRowsPerPage(parseInt(e.target.value, 10));
                  setPage(0);
                }}
                rowsPerPageOptions={[5, 10, 25]}
              />
            )}
          </ListingTable.Container>
        )}
      </ViewSectionCard>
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
