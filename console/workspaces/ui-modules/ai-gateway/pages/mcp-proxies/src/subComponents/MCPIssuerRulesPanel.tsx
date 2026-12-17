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
  Accordion,
  AccordionDetails,
  AccordionSummary,
  Alert,
  Autocomplete,
  Box,
  Button,
  Checkbox,
  Chip,
  Drawer,
  FormControlLabel,
  IconButton,
  ListingTable,
  Stack,
  TextField,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { ChevronDown, Edit, Plus } from "@wso2/oxygen-ui-icons-react";
import { TextInput, useFormValidation } from "@agent-management-platform/views";
import { mcpIssuerSpecSchema } from "@agent-management-platform/shared-component";
import type { MCPProxyIssuerTool } from "@agent-management-platform/types";

type ClaimOption = { claim: string; value: string };
const optionKey = (o: ClaimOption) => JSON.stringify([o.claim, o.value]);
const grouped = (pairs: ClaimOption[]) => {
  const byKey = new Map<string, string[]>();
  for (const o of pairs)
    byKey.set(o.claim, [...(byKey.get(o.claim) ?? []), o.value]);
  return [...byKey].map(([claim, values]) => ({
    claim,
    values: [...new Set(values)],
  }));
};

export interface MCPIssuerRulesPanelProps {
  title: string;
  /** Whether the proxy accepts tokens from this issuer; claims are shown only when it does. */
  selected: boolean;
  onSelectedChange: (selected: boolean) => void;
  /** Tools of the selected endpoint; rules for other tools are kept as they are. */
  tools: string[];
  rules: MCPProxyIssuerTool[];
  onChange: (rules: MCPProxyIssuerTool[]) => void;
  expanded: boolean;
  onExpandedChange: (expanded: boolean) => void;
  disabled: boolean;
}

/** One issuer: its selection checkbox and, once selected, its tool claim rules. */
export function MCPIssuerRulesPanel({
  title,
  selected,
  onSelectedChange,
  tools,
  rules,
  onChange,
  expanded,
  onExpandedChange,
  disabled,
}: MCPIssuerRulesPanelProps) {
  const [drawer, setDrawer] = useState(false),
    [claim, setClaim] = useState("scope"),
    [value, setValue] = useState(""),
    [selectedTools, setSelectedTools] = useState<string[]>([]),
    [editing, setEditing] = useState<ClaimOption | null>(null);
  const { errors, validateForm, clearErrors } =
    useFormValidation(mcpIssuerSpecSchema);
  const visible = rules.filter((t) => tools.includes(t.name));
  const getToolOptions = (name: string) =>
    (rules.find((t) => t.name === name)?.claims ?? []).flatMap((c) =>
      c.values.map((v) => ({ claim: c.claim, value: v })),
    );
  const options = [
    ...new Map(
      tools.flatMap(getToolOptions).map((o) => [optionKey(o), o] as const),
    ).values(),
  ];
  // Rewrites the selected endpoint's tools from per-tool pairs, keeping rules of other tools.
  const write = (pairsFor: (name: string) => ClaimOption[]) =>
    onChange([
      ...rules.filter((t) => !tools.includes(t.name)),
      ...tools.flatMap((name) => {
        const claims = grouped(pairsFor(name));
        return claims.length ? [{ name, claims }] : [];
      }),
    ]);
  const openClaim = (pair?: ClaimOption) => {
    setEditing(pair ?? null);
    setClaim(pair?.claim ?? "scope");
    setValue(pair?.value ?? "");
    setSelectedTools(
      pair
        ? tools.filter((name) =>
            getToolOptions(name).some((o) => optionKey(o) === optionKey(pair)),
          )
        : [],
    );
    clearErrors();
    setDrawer(true);
  };
  const saveClaim = () => {
    const pair = { claim: claim.trim(), value: value.trim() };
    if (
      !validateForm({
        tools: [
          {
            name: tools[0] ?? "tool",
            claims: [{ claim: pair.claim, values: [pair.value] }],
          },
        ],
      }) ||
      !selectedTools.length
    )
      return;
    const oldKey = editing && optionKey(editing);
    const newKey = optionKey(pair);
    write((name) => {
      const pairs = getToolOptions(name).filter((o) => optionKey(o) !== oldKey);
      if (
        selectedTools.includes(name) &&
        !pairs.some((o) => optionKey(o) === newKey)
      )
        pairs.push(pair);
      return pairs;
    });
    setDrawer(false);
  };
  return (
    <>
      <Accordion
        expanded={selected && expanded}
        onChange={(_, next) => selected && onExpandedChange(next)}
        disableGutters
        variant="outlined"
      >
        <AccordionSummary
          expandIcon={selected ? <ChevronDown size={18} /> : undefined}
          sx={{ cursor: selected ? "pointer" : "default" }}
        >
          <Stack direction="row" spacing={1} alignItems="center">
            <FormControlLabel
              label={title}
              // Ticking the issuer must not also open or close its panel.
              onClick={(e) => e.stopPropagation()}
              onFocus={(e) => e.stopPropagation()}
              control={
                <Checkbox
                  checked={selected}
                  disabled={disabled}
                  onChange={(_, checked) => onSelectedChange(checked)}
                />
              }
            />
            {selected && (
              <Chip
                label={`Tools with claims: ${visible.length}`}
                size="small"
                variant="outlined"
              />
            )}
          </Stack>
        </AccordionSummary>
        <AccordionDetails sx={{ pt: 0 }}>
          {selected && expanded && (
            <Stack spacing={1.5}>
              <Stack
                direction="row"
                spacing={1}
                alignItems="center"
                justifyContent="space-between"
              >
                <Stack
                  direction="row"
                  spacing={1}
                  alignItems="center"
                  flexWrap="wrap"
                  useFlexGap
                >
                  {options.length ? (
                    options.map((option) => (
                      <Stack
                        key={optionKey(option)}
                        direction="row"
                        alignItems="center"
                      >
                        <Typography variant="body2">
                          {option.claim}: {option.value}
                        </Typography>
                        <Tooltip title="Edit claim">
                          <span>
                            <IconButton
                              size="small"
                              aria-label={`Edit ${option.claim}: ${option.value}`}
                              disabled={disabled}
                              onClick={() => openClaim(option)}
                            >
                              <Edit size={14} />
                            </IconButton>
                          </span>
                        </Tooltip>
                      </Stack>
                    ))
                  ) : (
                    <Typography variant="body2" color="text.secondary">
                      No claims yet. Tools without claims accept any valid token
                      from this issuer.
                    </Typography>
                  )}
                </Stack>
                <Button
                  size="small"
                  variant="outlined"
                  startIcon={<Plus size={16} />}
                  sx={{ flexShrink: 0 }}
                  disabled={disabled}
                  onClick={() => openClaim()}
                >
                  Create claim
                </Button>
              </Stack>
              <ListingTable.Container>
                <ListingTable density="compact">
                  <ListingTable.Head>
                    <ListingTable.Row>
                      <ListingTable.Cell>Tool</ListingTable.Cell>
                      <ListingTable.Cell>Claims</ListingTable.Cell>
                    </ListingTable.Row>
                  </ListingTable.Head>
                  <ListingTable.Body>
                    {tools.map((name) => (
                      <ListingTable.Row key={name}>
                        <ListingTable.Cell>{name}</ListingTable.Cell>
                        <ListingTable.Cell>
                          <Autocomplete
                            multiple
                            size="small"
                            disableCloseOnSelect
                            disabled={disabled}
                            options={options}
                            value={getToolOptions(name)}
                            getOptionLabel={(o) => `${o.claim}: ${o.value}`}
                            isOptionEqualToValue={(a, b) =>
                              optionKey(a) === optionKey(b)
                            }
                            onChange={(_, pairs) =>
                              write((tool) =>
                                tool === name ? pairs : getToolOptions(tool),
                              )
                            }
                            renderInput={(inputParams) => (
                              <TextField
                                {...inputParams}
                                placeholder="Assign claims..."
                                inputProps={{
                                  ...inputParams.inputProps,
                                  "aria-label": `Claims for ${name}`,
                                }}
                              />
                            )}
                          />
                        </ListingTable.Cell>
                      </ListingTable.Row>
                    ))}
                  </ListingTable.Body>
                </ListingTable>
              </ListingTable.Container>
              {!tools.length && <Typography>No tools available.</Typography>}
            </Stack>
          )}
        </AccordionDetails>
      </Accordion>
      <Drawer anchor="right" open={drawer} onClose={() => setDrawer(false)}>
        <Box sx={{ p: 3, width: { xs: "100vw", sm: 420 } }}>
          <Stack spacing={2}>
            <Typography variant="h5">
              {editing ? "Edit claim" : "Create claim"}
            </Typography>
            <Typography variant="body2" color="text.secondary">
              Applies to tokens from {title}.
            </Typography>
            <TextInput
              label="Claim key"
              placeholder="e.g. scope"
              value={claim}
              maxLength={128}
              hideCharacterCount
              onChange={(e) => setClaim(e.target.value)}
              disabled={disabled}
            />
            <TextInput
              label="Value"
              placeholder="e.g. ledger:read"
              value={value}
              onChange={(e) => setValue(e.target.value)}
              disabled={disabled}
            />
            <Autocomplete
              multiple
              disablePortal
              size="small"
              options={tools}
              value={selectedTools}
              onChange={(_, names) => setSelectedTools(names)}
              renderInput={(inputParams) => (
                <TextField
                  {...inputParams}
                  label="Tools"
                  placeholder="Select tools"
                />
              )}
              disabled={disabled}
            />
            {!selectedTools.length && (
              <Typography variant="body2" color="text.secondary">
                Select at least one tool.
              </Typography>
            )}
            {errors.tools && <Alert severity="error">{errors.tools}</Alert>}
            <Stack direction="row" spacing={1}>
              <Button variant="outlined" onClick={() => setDrawer(false)}>
                Cancel
              </Button>
              <Button
                variant="contained"
                disabled={disabled || !selectedTools.length}
                onClick={saveClaim}
              >
                {editing ? "Save claim" : "Create claim"}
              </Button>
            </Stack>
          </Stack>
        </Box>
      </Drawer>
    </>
  );
}
