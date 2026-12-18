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
import { Box, Button, Form, Grid, Stack } from "@wso2/oxygen-ui";
import { useNavigate } from "react-router-dom";
import { useUpdateModel } from "@agent-management-platform/api-client";
import {
  DESCRIPTION_MAX,
  DISPLAY_NAME_MAX,
  DISPLAY_NAME_PATTERN,
  isGatewayManaged,
  ManagedNotice,
  modelPath,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import {
  FormGridSpacer,
  PageLayout,
  TextInput,
  useReturnTo,
} from "@agent-management-platform/views";
import type { ModelDocument } from "@agent-management-platform/types";

export interface ModelDetailsFormProps {
  orgId: string;
  model: ModelDocument;
}

function nameError(name: string): string | undefined {
  const trimmed = name.trim();
  if (!trimmed) return "Enter a name.";
  if (!DISPLAY_NAME_PATTERN.test(trimmed)) {
    return "Use letters, numbers, spaces, hyphens, underscores and dots.";
  }
  return undefined;
}

/**
 * The Edit model page: the name and description, as for an LLM provider. Targets, routing,
 * policies, endpoints and deployments change on the Model's own tabs. A Model a gateway created
 * keeps the gateway's name: only its description changes here.
 */
export function ModelDetailsForm({ orgId, model }: ModelDetailsFormProps) {
  const navigate = useNavigate();
  const returnTo = useReturnTo(modelPath(orgId, model.metadata.name));
  const gatewayManaged = isGatewayManaged(model);
  const serverName = model.spec.displayName;
  const serverDescription = model.spec.description ?? "";
  // undefined until the user edits the field, which shows the latest server value until then (a
  // refetch after someone else's rename shows here). Once edited, the user's value is kept.
  const [editedName, setEditedName] = useState<string>();
  const [editedDescription, setEditedDescription] = useState<string>();
  const displayName = editedName ?? serverName;
  const description = editedDescription ?? serverDescription;
  const [submitted, setSubmitted] = useState(false);
  const { mutateAsync: updateModel, isPending } = useUpdateModel();
  const isDirty = displayName !== serverName || description !== serverDescription;
  // Stays on while a save is pending: a failed save keeps the draft, and leaving must still ask.
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);
  const error = gatewayManaged || !submitted ? undefined : nameError(displayName);

  const save = async () => {
    setSubmitted(true);
    if (!gatewayManaged && nameError(displayName)) return;
    const spec = { ...model.spec, description };
    if (!gatewayManaged) spec.displayName = displayName.trim();
    await updateModel({
      params: { orgName: orgId, modelId: model.metadata.name },
      body: {
        apiVersion: model.apiVersion,
        kind: model.kind,
        metadata: model.metadata,
        spec,
      },
    });
    allowNavigation(() => navigate(returnTo));
  };

  return (
    <PageLayout title="Edit model" avatar={null} backHref={returnTo} backLabel="Back to model">
      <form
        noValidate
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <Stack spacing={3}>
          {gatewayManaged && <ManagedNotice managed={model.status?.managed} />}
          <Form.Section>
            <Grid container spacing={2}>
              <Grid size={{ xs: 12, md: 6, xl: 4 }}>
                <TextInput
                  id="model-display-name"
                  label="Name"
                  size="small"
                  placeholder="e.g. Support Router"
                  value={displayName}
                  maxLength={DISPLAY_NAME_MAX}
                  hideCharacterCount={displayName.length < DISPLAY_NAME_MAX - 10}
                  onChange={(e) => setEditedName(e.target.value)}
                  error={Boolean(error)}
                  helperText={error}
                  disabled={isPending || gatewayManaged}
                />
              </Grid>
              <FormGridSpacer />
              <Grid size={{ xs: 12, xl: 8 }}>
                <TextInput
                  id="model-description"
                  label="Description (optional)"
                  size="small"
                  multiline
                  minRows={2}
                  value={description}
                  maxLength={DESCRIPTION_MAX}
                  hideCharacterCount={description.length < DESCRIPTION_MAX - 100}
                  onChange={(e) => setEditedDescription(e.target.value)}
                  disabled={isPending}
                />
              </Grid>
            </Grid>
          </Form.Section>
          <Box display="flex" justifyContent="flex-start" gap={1}>
            <Button
              variant="outlined"
              onClick={() => allowNavigation(() => navigate(returnTo))}
              disabled={isPending}
            >
              Cancel
            </Button>
            <Button type="submit" variant="contained" disabled={isPending || !isDirty}>
              {isPending ? "Saving..." : "Save"}
            </Button>
          </Box>
        </Stack>
      </form>
    </PageLayout>
  );
}
