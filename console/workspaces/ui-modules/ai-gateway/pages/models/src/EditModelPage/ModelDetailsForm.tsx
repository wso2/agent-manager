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
import { useUnsavedChangesGuard } from "@agent-management-platform/shared-component";
import {
  GatewayManagedNotice,
  PageLayout,
  TextInput,
  useReturnTo,
} from "@agent-management-platform/views";
import type { ModelDocument } from "@agent-management-platform/types";
import { DESCRIPTION_MAX, DISPLAY_NAME_MAX, DISPLAY_NAME_PATTERN } from "../utils/modelForm";
import { GATEWAY_MANAGED_MESSAGES, isGatewayManaged } from "../utils/gatewayManaged";
import { modelPath } from "../utils/paths";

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
  const initialName = model.spec.displayName;
  const initialDescription = model.spec.description ?? "";
  const [displayName, setDisplayName] = useState(initialName);
  const [description, setDescription] = useState(initialDescription);
  const [submitted, setSubmitted] = useState(false);
  const { mutateAsync: updateModel, isPending } = useUpdateModel();
  const isDirty = displayName !== initialName || description !== initialDescription;
  const { allowNavigation } = useUnsavedChangesGuard(isDirty && !isPending);
  const error = gatewayManaged || !submitted ? undefined : nameError(displayName);

  const save = async () => {
    setSubmitted(true);
    if (!gatewayManaged && nameError(displayName)) return;
    const spec = { ...model.spec, description };
    if (!gatewayManaged) spec.displayName = displayName.trim();
    // Without spec.gateways, the placement stays as it is: deployments change on the Deployments
    // tab, and a gateway-created Model runs where its gateway decides.
    delete spec.gateways;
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
          {gatewayManaged && <GatewayManagedNotice message={GATEWAY_MANAGED_MESSAGES.edit} />}
          <Form.Section>
            <Grid container spacing={2}>
              <Grid size={{ xs: 12, xl: 8 }}>
                <TextInput
                  id="model-display-name"
                  label="Name"
                  size="small"
                  placeholder="e.g. Support Router"
                  value={displayName}
                  maxLength={DISPLAY_NAME_MAX}
                  hideCharacterCount={displayName.length < DISPLAY_NAME_MAX - 10}
                  onChange={(e) => setDisplayName(e.target.value)}
                  error={Boolean(error)}
                  helperText={error}
                  disabled={isPending || gatewayManaged}
                />
              </Grid>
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
                  onChange={(e) => setDescription(e.target.value)}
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
