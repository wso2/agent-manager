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
  Chip,
  Drawer,
  ListingTable,
  Stack,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import { ChevronDown } from "@wso2/oxygen-ui-icons-react";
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
  /** Tools of the selected endpoint; rules for other tools are kept as they are. */
  tools: string[];
  rules: MCPProxyIssuerTool[];
  onChange: (rules: MCPProxyIssuerTool[]) => void;
  expanded: boolean;
  onExpandedChange: (expanded: boolean) => void;
  disabled: boolean;
}

/** One issuer's tool claim rules, shown as a collapsible panel. */
export function MCPIssuerRulesPanel({
  title,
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
        expanded={expanded}
        onChange={(_, next) => onExpandedChange(next)}
        disableGutters
        variant="outlined"
      >
        <AccordionSummary expandIcon={<ChevronDown size={18} />}>
          <Stack direction="row" spacing={1} alignItems="center">
            <Typography variant="subtitle1" fontWeight={600}>
              {title}
            </Typography>
            <Chip
              label={`Tools with claims: ${visible.length}`}
              size="small"
              variant="outlined"
            />
          </Stack>
        </AccordionSummary>
        <AccordionDetails>
          {expanded && (
            <Stack spacing={2}>
              <Button
                variant="outlined"
                sx={{ alignSelf: "flex-start" }}
                disabled={disabled}
                onClick={() => openClaim()}
              >
                Create claim
              </Button>
              {!!options.length && (
                <Stack spacing={1}>
                  {options.map((option) => (
                    <Stack
                      key={optionKey(option)}
                      direction="row"
                      spacing={1}
                      alignItems="center"
                    >
                      <Typography variant="body2">
                        {option.claim}: {option.value}
                      </Typography>
                      <Button
                        size="small"
                        disabled={disabled}
                        onClick={() => openClaim(option)}
                      >
                        Edit
                      </Button>
                    </Stack>
                  ))}
                </Stack>
              )}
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
