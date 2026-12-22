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

import React from "react";
import {
  PolicyListSection,
  type PolicySelection as GuardrailSelection,
} from "@agent-management-platform/shared-component";
import { Box, Chip, Stack, Typography } from "@wso2/oxygen-ui";

export interface GuardrailsSectionProps {
  canWrite: boolean;
  /** The provider whose guardrail catalog the picker shows. */
  selectedProviderUuid: string | undefined;
  /** The selected environment's guardrails as edited, with their display names. */
  guardrails: GuardrailSelection[];
  handleAddGuardrail: (guardrail: GuardrailSelection) => void;
  handleEditGuardrail: (guardrail: GuardrailSelection) => void;
  handleRemoveGuardrail: (gName: string, gVersion: string) => void;
  /** The guardrails configured on the LLM provider itself, shown read-only. */
  orgGuardrails: { key: string; label: string }[];
}

/** The config's own guardrails for the selected environment, then the provider's. */
export const GuardrailsSection: React.FC<GuardrailsSectionProps> = ({
  canWrite,
  selectedProviderUuid,
  guardrails,
  handleAddGuardrail,
  handleEditGuardrail,
  handleRemoveGuardrail,
  orgGuardrails,
}) => (
  <>
    <PolicyListSection
      providerId={selectedProviderUuid}
      title="Guardrails"
      description="Add safety policies to enforce consistent protections."
      addButtonLabel="Add guardrail"
      drawerAddTitle="Add Guardrail"
      drawerEditTitle="Edit Guardrail"
      drawerAddSubtitle="Choose a guardrail to configure advanced options."
      drawerEditSubtitle="Update the guardrail configuration."
      policyNoun="guardrail"
      loadingLabel="Loading guardrails..."
      searchPlaceholder="Search guardrails"
      catalogErrorLabel="Failed to load guardrails."
      emptySearchTitle="No guardrails match your search"
      emptyCatalogTitle="No guardrails available"
      emptyCatalogDescription="No guardrail policies are available in the catalog."
      policies={guardrails}
      onAdd={handleAddGuardrail}
      onEdit={handleEditGuardrail}
      onRemove={handleRemoveGuardrail}
      readOnly={!canWrite}
    />

    <Box>
      <Typography variant="subtitle2" sx={{ mb: 0.5 }}>
        Provider Guardrails
      </Typography>
      <Typography variant="body2" color="text.secondary" sx={{ mb: 1.5 }}>
        Configured on the LLM provider itself, applied in addition to the guardrails above.
      </Typography>
      {orgGuardrails.length > 0 ? (
        <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
          {orgGuardrails.map((g) => (
            <Chip key={g.key} label={g.label} variant="outlined" />
          ))}
        </Stack>
      ) : (
        <Typography variant="body2" color="text.secondary">
          No org-level guardrails configured.
        </Typography>
      )}
    </Box>
  </>
);
