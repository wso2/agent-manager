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

import { generatePath, Link as RouterLink } from "react-router-dom";
import {
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogContentText,
  DialogTitle,
  Link,
  List,
  ListItem,
  Skeleton,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { useListModels } from "@agent-management-platform/api-client";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { useModelsPageAvailable } from "../../hooks/useModelsPageAvailable";
import { joinNames } from "../../utils/modelUsage";

export type ProviderRefusalAction = "delete" | "undeploy";

/** A PROVIDER_USED_BY_MODELS refusal to explain: what was refused, on which provider. */
export interface ProviderUsedByModelsRefusal {
  action: ProviderRefusalAction;
  /** Provider handle (metadata.name), for GET /models?provider=. */
  providerHandle: string;
  /** Provider display name, for the title. */
  providerName: string;
  /** The server's message, shown when the Models can't be listed. */
  message?: string;
}

export interface ProviderUsedByModelsDialogProps {
  orgName: string | undefined;
  refusal: ProviderUsedByModelsRefusal | null;
  onClose: () => void;
}

/**
 * Explains a delete or undeploy the API refused because Models target the
 * provider (409 PROVIDER_USED_BY_MODELS), naming those Models.
 */
export function ProviderUsedByModelsDialog({
  orgName,
  refusal,
  onClose,
}: ProviderUsedByModelsDialogProps) {
  const canSeeModels = useModelsPageAvailable();
  const { data, isLoading } = useListModels(
    { orgName },
    { provider: refusal?.providerHandle, limit: 100 },
    { enabled: !!refusal?.providerHandle },
  );
  const models = data?.list ?? [];
  const names = models.map((m) => m.spec.displayName || m.metadata.name);

  const title = refusal
    ? refusal.action === "delete"
      ? `Can't delete ${refusal.providerName}`
      : `Can't undeploy ${refusal.providerName}`
    : "";

  let explanation: string;
  if (!refusal) {
    explanation = "";
  } else if (names.length === 0) {
    explanation =
      refusal.message ||
      (refusal.action === "delete"
        ? "Models target this provider. Remove it from their targets, or delete those models, then try again."
        : "Models deployed on that gateway use this provider. Undeploy those models first, or change their targets.");
  } else if (refusal.action === "delete") {
    explanation = `${names.length === 1 ? "1 model targets" : `${names.length} models target`} it: ${joinNames(names)}. Remove it from their targets, or delete those models, then try again.`;
  } else {
    explanation = `Models deployed there use it: ${joinNames(names)}. Undeploy those models first, or change their targets.`;
  }

  return (
    <Dialog open={!!refusal} onClose={onClose} maxWidth="sm" fullWidth>
      <DialogTitle>{title}</DialogTitle>
      <DialogContent>
        <Stack spacing={2}>
          {isLoading ? (
            <Skeleton variant="text" />
          ) : (
            <DialogContentText>{explanation}</DialogContentText>
          )}
          {models.length > 0 && (
            <List dense disablePadding aria-label="Models that use this provider">
              {models.map((m) => {
                const label = m.spec.displayName || m.metadata.name;
                return (
                  <ListItem key={m.metadata.name} disableGutters>
                    <Stack direction="row" spacing={1} alignItems="baseline">
                      {canSeeModels ? (
                        <Link
                          component={RouterLink}
                          to={generatePath(
                            absoluteRouteMap.children.org.children.models.children.view.path,
                            { orgId: orgName ?? "", modelId: m.metadata.name },
                          )}
                          underline="hover"
                          onClick={onClose}
                        >
                          {label}
                        </Link>
                      ) : (
                        <Typography variant="body2">{label}</Typography>
                      )}
                      <Typography
                        component="code"
                        variant="caption"
                        color="text.secondary"
                        sx={{ fontFamily: "monospace" }}
                      >
                        {m.spec.modelName}
                      </Typography>
                    </Stack>
                  </ListItem>
                );
              })}
            </List>
          )}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button variant="contained" onClick={onClose}>
          Close
        </Button>
      </DialogActions>
    </Dialog>
  );
}

export default ProviderUsedByModelsDialog;
