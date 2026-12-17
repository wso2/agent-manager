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

import { Link as RouterLink } from "react-router-dom";
import {
  Box,
  Button,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogContentText,
  DialogTitle,
  Link,
  List,
  ListItem,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { useListAllModels } from "@agent-management-platform/api-client";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { joinNames, modelPath } from "@agent-management-platform/shared-component";

/** A delete refused because Models target the provider (409 LLM_PROVIDER_USED_BY_MODELS). */
export interface ProviderUsedByModelsRefusal {
  /** The provider's handle, for GET /models?provider=. */
  providerHandle: string;
  /** The provider's display name, for the title. */
  providerName: string;
  /** The server's message, shown when the Models can't be listed. */
  message?: string;
}

export interface ProviderUsedByModelsDialogProps {
  orgName: string | undefined;
  refusal: ProviderUsedByModelsRefusal | null;
  onClose: () => void;
}

/** Explains a provider delete the API refused because Models target it, naming those Models. */
export function ProviderUsedByModelsDialog({
  orgName,
  refusal,
  onClose,
}: ProviderUsedByModelsDialogProps) {
  const canSeeModels = useFeatureAccess("model_read");
  const { data, isLoading } = useListAllModels(
    { orgName },
    { provider: refusal?.providerHandle },
    { enabled: !!refusal?.providerHandle && canSeeModels },
  );
  const models = canSeeModels ? (data?.list ?? []) : [];
  const names = models.map((m) => m.spec.displayName || m.metadata.name);

  const explanation =
    names.length === 0
      ? refusal?.message ||
        "Models target this provider. Remove it from their targets, or delete those models, then try again."
      : `${names.length === 1 ? "1 model targets" : `${names.length} models target`} it: ${joinNames(names)}. Remove it from their targets, or delete those models, then try again.`;

  return (
    <Dialog open={!!refusal} onClose={onClose} maxWidth="sm" fullWidth>
      <DialogTitle>{refusal ? `Can't delete ${refusal.providerName}` : ""}</DialogTitle>
      <DialogContent>
        <Stack spacing={2}>
          {isLoading && canSeeModels ? (
            <Box sx={{ display: "flex", justifyContent: "center", py: 1 }}>
              <CircularProgress size={24} aria-label="Loading models that use this provider" />
            </Box>
          ) : (
            <DialogContentText>{explanation}</DialogContentText>
          )}
          {models.length > 0 && (
            <List dense disablePadding aria-label="Models that use this provider">
              {models.map((m) => (
                <ListItem key={m.metadata.name} disableGutters>
                  <Stack direction="row" spacing={1} alignItems="baseline">
                    <Link
                      component={RouterLink}
                      to={modelPath(orgName ?? "", m.metadata.name)}
                      underline="hover"
                      onClick={onClose}
                    >
                      {m.spec.displayName || m.metadata.name}
                    </Link>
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
              ))}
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
