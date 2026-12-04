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
  Box,
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Form,
  IconButton,
  ListingTable,
  MenuItem,
  Stack,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { Edit, Plus, Trash } from "@wso2/oxygen-ui-icons-react";
import { TextInput } from "@agent-management-platform/views";
import type {
  ModelEndpointInboundFormat,
  ModelEndpointTransformer,
} from "@agent-management-platform/types";
import {
  DEFAULT_TRANSFORMER_VERSION,
  isDefaultTransformerSet,
  templateLabel,
} from "../../utils/endpointForm";

export interface TransformersSectionProps {
  format: ModelEndpointInboundFormat;
  transformers: ModelEndpointTransformer[];
  errors: Partial<Record<string, string>>;
  disabled?: boolean;
  onChange: (next: ModelEndpointTransformer[]) => void;
  onReset: () => void;
}

interface Draft {
  kind: "template" | "provider";
  value: string;
  type: string;
  version: string;
}

const toDraft = (t?: ModelEndpointTransformer): Draft => ({
  kind: t?.provider ? "provider" : "template",
  value: t?.provider ?? t?.template ?? "",
  type: t?.type ?? "",
  version: t?.version ?? DEFAULT_TRANSFORMER_VERSION,
});

/** Converters from the endpoint's format to a provider's: the defaults, plus any added. */
export function TransformersSection({
  format,
  transformers,
  errors,
  disabled = false,
  onChange,
  onReset,
}: TransformersSectionProps) {
  const [editing, setEditing] = useState<{ index: number; draft: Draft }>();
  const isDefault = isDefaultTransformerSet(format, transformers);

  const save = () => {
    if (!editing) return;
    const { draft, index } = editing;
    const prev = transformers[index];
    const next: ModelEndpointTransformer = {
      ...(draft.kind === "provider" ? { provider: draft.value.trim() } : { template: draft.value.trim() }),
      type: draft.type.trim(),
      ...(draft.type.trim() !== "none" && draft.version.trim() ? { version: draft.version.trim() } : {}),
      // Params can't be edited here; keep the ones the entry had.
      ...(prev?.params ? { params: prev.params } : {}),
    };
    onChange(
      index < transformers.length
        ? transformers.map((t, i) => (i === index ? next : t))
        : [...transformers, next],
    );
    setEditing(undefined);
  };

  const draftValid =
    editing && editing.draft.value.trim() && editing.draft.type.trim() &&
    (editing.draft.type.trim() === "none" || editing.draft.version.trim());

  return (
    <Form.Section>
      <Form.Header>Provider transformers</Form.Header>
      <Typography variant="body2" color="text.secondary">
        Convert requests from this endpoint&apos;s format to a provider&apos;s, and responses
        back. A provider is matched by name first, then by template.
        {format === "openai" ? " OpenAI providers need none on an OpenAI endpoint." : ""}
      </Typography>
      <Stack spacing={1.5} sx={{ mt: 1 }}>
        {transformers.length === 0 ? (
          <Typography variant="body2" color="text.secondary">
            No transformers: only providers that speak this format can serve its models.
          </Typography>
        ) : (
          <ListingTable.Container>
            <ListingTable>
              <ListingTable.Head>
                <ListingTable.Row>
                  <ListingTable.Cell>Applies to</ListingTable.Cell>
                  <ListingTable.Cell>Transformer</ListingTable.Cell>
                  <ListingTable.Cell>Version</ListingTable.Cell>
                  <ListingTable.Cell align="right">Actions</ListingTable.Cell>
                </ListingTable.Row>
              </ListingTable.Head>
              <ListingTable.Body>
                {transformers.map((t, i) => {
                  const target = t.provider
                    ? `${t.provider} · provider`
                    : `${templateLabel(t.template ?? "")} · template`;
                  return (
                    <ListingTable.Row key={`${t.provider ?? ""}|${t.template ?? ""}|${i}`}>
                      <ListingTable.Cell>
                        {target}
                        {errors[`transformers.${i}`] && (
                          <Typography variant="caption" color="error" component="div">
                            {errors[`transformers.${i}`]}
                          </Typography>
                        )}
                      </ListingTable.Cell>
                      <ListingTable.Cell>
                        <Typography variant="body2" component="code">
                          {t.type}
                        </Typography>
                      </ListingTable.Cell>
                      <ListingTable.Cell>{t.version ?? "—"}</ListingTable.Cell>
                      <ListingTable.Cell align="right">
                        <Stack direction="row" spacing={0.5} justifyContent="flex-end">
                          <Tooltip title="Edit">
                            <IconButton
                              size="small"
                              aria-label={`Edit ${t.provider ?? t.template} transformer`}
                              onClick={() => setEditing({ index: i, draft: toDraft(t) })}
                              disabled={disabled}
                            >
                              <Edit size={16} />
                            </IconButton>
                          </Tooltip>
                          <Tooltip title="Remove">
                            <IconButton
                              size="small"
                              aria-label={`Remove ${t.provider ?? t.template} transformer`}
                              onClick={() => onChange(transformers.filter((_, j) => j !== i))}
                              disabled={disabled}
                            >
                              <Trash size={16} />
                            </IconButton>
                          </Tooltip>
                        </Stack>
                      </ListingTable.Cell>
                    </ListingTable.Row>
                  );
                })}
              </ListingTable.Body>
            </ListingTable>
          </ListingTable.Container>
        )}
        <Box display="flex" gap={1} flexWrap="wrap">
          <Button
            variant="outlined"
            startIcon={<Plus size={16} />}
            onClick={() => setEditing({ index: transformers.length, draft: toDraft() })}
            disabled={disabled}
          >
            Add transformer
          </Button>
          {format === "openai" && !isDefault && (
            <Button variant="text" onClick={onReset} disabled={disabled}>
              Reset to default transformers
            </Button>
          )}
        </Box>
      </Stack>

      <Dialog
        open={Boolean(editing)}
        onClose={() => setEditing(undefined)}
        aria-labelledby="transformer-title"
        maxWidth="sm"
        fullWidth
      >
        <DialogTitle id="transformer-title">
          {editing && editing.index < transformers.length ? "Edit transformer" : "Add transformer"}
        </DialogTitle>
        <DialogContent>
          {editing && (
            <Stack spacing={2} sx={{ pt: 1 }}>
              <TextInput
                select
                id="transformer-kind"
                label="Applies to"
                size="small"
                slotProps={{ select: { SelectDisplayProps: { "aria-label": "Applies to" } } }}
                value={editing.draft.kind}
                onChange={(e) =>
                  setEditing({
                    ...editing,
                    draft: { ...editing.draft, kind: e.target.value as Draft["kind"] },
                  })
                }
              >
                <MenuItem value="template">Providers of a template</MenuItem>
                <MenuItem value="provider">One LLM provider</MenuItem>
              </TextInput>
              <TextInput
                id="transformer-value"
                label={editing.draft.kind === "provider" ? "LLM provider" : "Template"}
                size="small"
                placeholder={editing.draft.kind === "provider" ? "e.g. anthropic-prod" : "e.g. anthropic"}
                value={editing.draft.value}
                onChange={(e) =>
                  setEditing({ ...editing, draft: { ...editing.draft, value: e.target.value } })
                }
              />
              <TextInput
                id="transformer-type"
                label="Transformer"
                size="small"
                placeholder="e.g. openai-to-anthropic-transformer"
                helperText="The transformer policy, or none for a provider that needs no conversion."
                value={editing.draft.type}
                onChange={(e) =>
                  setEditing({ ...editing, draft: { ...editing.draft, type: e.target.value } })
                }
              />
              <TextInput
                id="transformer-version"
                label="Version"
                size="small"
                placeholder="e.g. v0"
                disabled={editing.draft.type.trim() === "none"}
                value={editing.draft.version}
                onChange={(e) =>
                  setEditing({ ...editing, draft: { ...editing.draft, version: e.target.value } })
                }
              />
            </Stack>
          )}
        </DialogContent>
        <DialogActions sx={{ justifyContent: "flex-start", px: 3, pb: 2 }}>
          <Button variant="outlined" onClick={() => setEditing(undefined)}>
            Cancel
          </Button>
          <Button variant="contained" onClick={save} disabled={!draftValid}>
            Save
          </Button>
        </DialogActions>
      </Dialog>
    </Form.Section>
  );
}
