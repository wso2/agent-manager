/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import { useEffect, useId, useMemo, useRef, useState } from "react";
import {
  Alert,
  Box,
  Button,
  Checkbox,
  Chip,
  FormControlLabel,
  Grid,
  IconButton,
  Link,
  Skeleton,
  Stack,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import {
  ChevronDown,
  ChevronRight,
  ExternalLink,
  Plus,
  Trash2,
} from "@wso2/oxygen-ui-icons-react";
import {
  generatePath,
  useLocation,
  useNavigate,
  useParams,
  useSearchParams,
} from "react-router-dom";
import { PageLayout, TextInput, useReturnTo } from "@agent-management-platform/views";
import {
  useCreateShadowConnection,
  useCreateShadowRunnerScan,
  useShadowConnection,
  useShadowProviders,
  useTestShadowConnectionDraft,
  useUpdateShadowConnection,
  useUploadShadowInventory,
} from "@agent-management-platform/api-client";
import { useUnsavedChangesGuard } from "@agent-management-platform/shared-component";
import {
  absoluteRouteMap,
  globalConfig,
  INPUT_LIMITS,
  type ShadowConnectionResponse,
  type ShadowConnectionTest,
  type ShadowEndpointSpec,
  type ShadowFieldSpec,
  type ShadowInventoryUploadResponse,
  type ShadowProvider,
  type ShadowProviderSpec,
  type ShadowRunnerScanResponse,
  type ShadowSettingValue,
} from "@agent-management-platform/types";
import { ProviderLogoTile } from "../providerLogos";
import { CUSTOM_PLATFORM } from "../shadowUi";
import { PlatformPicker } from "./PlatformPicker";
import {
  credentialChoiceError,
  endpointOriginsChanged,
  evaluateCapabilities,
  hasValue,
  optionActive,
} from "../capabilities";
import { AnalyzeSection } from "./AnalyzeSection";
import { ConnectionTestDialog } from "./ConnectionTestDialog";
import { SourceScanGuide } from "./SourceScanGuide";
import { ScanCommandPanel } from "./ScanCommandPanel";
import type { ScanCommandInput } from "../scanCommand";
import {
  InventoryFilePanel,
  inventoryUploadErrorMessage,
  useInventoryFile,
} from "./InventoryFilePanel";

type KeyMapRow = { id: string; key: string };

export interface ConnectionDraft {
  name: string;
  provider: ShadowProvider | "";
  endpoints: Record<string, string>;
  values: Record<string, string | boolean>;
  keyMaps: Record<string, KeyMapRow[]>;
  /** Stored optional secrets to remove on save. */
  removed: string[];
}

/** The form's initial state: defaults for a new connection, or the stored settings. */
export function initialDraft(
  spec: ShadowProviderSpec | undefined,
  existing: ShadowConnectionResponse | undefined,
): ConnectionDraft {
  const draft: ConnectionDraft = {
    name: existing?.name ?? "",
    provider: (existing?.provider ?? spec?.provider ?? "") as ShadowProvider | "",
    endpoints: {},
    values: {},
    keyMaps: {},
    removed: [],
  };
  if (!spec) return draft;
  for (const e of spec.endpoints) {
    draft.endpoints[e.key] = existing?.endpoints?.[e.key] ?? e.default;
  }
  // URLs set for one region ("<endpoint>@<region>").
  for (const [k, v] of Object.entries(existing?.endpoints ?? {})) {
    const base = k.split("@")[0];
    if (k.includes("@") && spec.endpoints.some((e) => e.key === base)) draft.endpoints[k] = v;
  }
  for (const f of spec.fields) {
    const stored = existing?.settings?.[f.key];
    switch (f.kind) {
      case "checkbox":
        draft.values[f.key] = typeof stored === "boolean" ? stored : (f.defaultBool ?? false);
        break;
      case "list":
        draft.values[f.key] = Array.isArray(stored) ? (stored as string[]).join("\n") : "";
        break;
      case "key_map": {
        const ids = existing?.settings?.[`${f.key}Ids`];
        draft.keyMaps[f.key] = Array.isArray(ids)
          ? (ids as string[]).map((id) => ({ id, key: "" }))
          : [];
        break;
      }
      case "secret":
      case "textarea":
        draft.values[f.key] = "";
        break;
      default:
        draft.values[f.key] = typeof stored === "string" ? stored : "";
    }
  }
  return draft;
}

/** The request settings from the draft; empty secrets are omitted (kept on update). */
export function toSettings(
  spec: ShadowProviderSpec,
  draft: ConnectionDraft,
): Record<string, ShadowSettingValue> {
  const out: Record<string, ShadowSettingValue> = {};
  for (const f of spec.fields) {
    const v = draft.values[f.key];
    switch (f.kind) {
      case "checkbox":
        out[f.key] = v === true;
        break;
      case "list":
        out[f.key] = String(v ?? "")
          .split(/[\n,]/)
          .map((s) => s.trim())
          .filter(Boolean);
        break;
      case "key_map": {
        const rows = draft.keyMaps[f.key] ?? [];
        const m: Record<string, string> = {};
        for (const r of rows) {
          if (r.id.trim()) m[r.id.trim()] = r.key.trim();
        }
        out[f.key] = m;
        break;
      }
      case "secret":
      case "textarea":
        if (String(v ?? "").trim()) out[f.key] = String(v).trim();
        break;
      default:
        out[f.key] = String(v ?? "").trim();
    }
  }
  return out;
}

/**
 * The field an endpoint is shown under: a service checkbox (a field in a
 * section) or a text field such as the role to assume. Other endpoints are
 * shown in the Endpoints section.
 */
export function endpointHost(
  spec: ShadowProviderSpec,
  e: ShadowEndpointSpec,
): ShadowFieldSpec | undefined {
  if (!e.option || e.option.startsWith("!")) return undefined;
  const f = spec.fields.find((x) => x.key === e.option);
  if (!f) return undefined;
  return f.kind !== "checkbox" || f.section || f.advanced ? f : undefined;
}

/** Whether any advanced field holds a value (typed, or a stored secret). */
export function advancedInUse(
  spec: ShadowProviderSpec,
  draft: ConnectionDraft,
  existing: ShadowConnectionResponse | undefined,
): boolean {
  const fieldSet = spec.fields
    .filter((f) => f.advanced && f.kind !== "checkbox")
    .some(
      (f) =>
        String(draft.values[f.key] ?? "").trim() !== "" ||
        (f.kind === "secret" && !!existing?.secretHints?.[f.key]),
    );
  const checkboxChanged = spec.fields.some(
    (f) =>
      f.advanced && f.kind === "checkbox" && (draft.values[f.key] === true) !== !!f.defaultBool,
  );
  const endpointChanged = spec.endpoints.some(
    (e) => e.advanced && (draft.endpoints[e.key] ?? e.default).trim() !== e.default,
  );
  return fieldSet || checkboxChanged || endpointChanged;
}

/**
 * Whether an endpoint is shown: one tied to an option shows only when the
 * option holds something (a ticked service, or a role to assume for STS).
 */
export function endpointVisible(
  spec: ShadowProviderSpec,
  draft: ConnectionDraft,
  existing: ShadowConnectionResponse | undefined,
  option: string | undefined,
): boolean {
  if (!option) return true;
  if (option.startsWith("!")) return !hasValue(spec, draft, existing, option.slice(1));
  return hasValue(spec, draft, existing, option);
}

/**
 * Whether a field is shown: a field tied to a checkbox shows while it is
 * ticked, or with "!key" while it is not.
 */
export function fieldVisible(f: ShadowFieldSpec, draft: ConnectionDraft): boolean {
  return optionActive(f.option, draft.values);
}

/**
 * Whether saving the draft moves an endpoint of a stored connection to another
 * host. The service then discards the stored credential, since it is sent to
 * the endpoints, so it must be entered again. Source hosts and uploaded
 * inventories hold no credential.
 */
export function endpointHostChanged(
  spec: ShadowProviderSpec,
  draft: ConnectionDraft,
  existing: ShadowConnectionResponse | undefined,
): boolean {
  if (!existing || spec.sourceHost || spec.fileUpload) return false;
  // As the service merges them: an empty URL keeps the stored one, and an
  // empty region URL goes back to the template.
  const after: Record<string, string> = { ...(existing.endpoints ?? {}) };
  for (const [k, v] of Object.entries(endpointsToSave(spec, draft))) {
    if (v !== "" || k.includes("@")) after[k] = v;
  }
  return endpointOriginsChanged(spec, existing.endpoints, after);
}

/**
 * The stored connection as the credential checks see it: without its stored
 * secrets once an endpoint host changed, since they are not kept.
 */
export function credentialBasis(
  spec: ShadowProviderSpec,
  draft: ConnectionDraft,
  existing: ShadowConnectionResponse | undefined,
): ShadowConnectionResponse | undefined {
  if (!existing || !endpointHostChanged(spec, draft, existing)) return existing;
  return { ...existing, secretHints: {} };
}

/** Client checks that mirror the service's; the service has the final say. */
export function validateDraft(
  spec: ShadowProviderSpec,
  draft: ConnectionDraft,
  stored: ShadowConnectionResponse | undefined,
): Record<string, string> {
  const errors: Record<string, string> = {};
  // Stored secrets count only while every endpoint keeps its host.
  const existing = credentialBasis(spec, draft, stored);
  if (!draft.name.trim()) errors.name = "Name is required";
  if (draft.name.trim().length > 100) errors.name = "Name must be at most 100 characters";
  for (const f of spec.fields) {
    if (!f.required || !fieldVisible(f, draft)) continue;
    const v = draft.values[f.key];
    if (f.kind === "secret") {
      if (!String(v ?? "").trim() && !existing?.secretHints?.[f.key])
        errors[f.key] = `${f.label} is required`;
    } else if (f.kind === "list") {
      if (!String(v ?? "").trim()) errors[f.key] = `${f.label} needs at least one value`;
    } else if (f.kind === "text" && !String(v ?? "").trim()) {
      errors[f.key] = `${f.label} is required`;
    }
  }
  for (const f of spec.fields) {
    if (f.kind !== "key_map" || !fieldVisible(f, draft)) continue;
    for (const r of draft.keyMaps[f.key] ?? []) {
      const id = r.id.trim();
      if (!id && r.key.trim()) errors[f.key] = `Enter the ID for each key in ${f.label}`;
      else if (id && !r.key.trim() && !existing?.secretHints?.[`${f.key}.${id}`])
        errors[f.key] = `Enter the key for ${id}`;
    }
    if (f.required && !errors[f.key] && !hasValue(spec, draft, existing, f.key))
      errors[f.key] = `${f.label} needs at least one ID and key`;
  }
  const choice = credentialChoiceError(spec, draft, existing);
  if (choice) errors.credentialChoice = choice;
  const checkURL = (key: string, v: string) => {
    if (!/^https?:\/\/[^\s/?#]+/.test(v)) errors[key] = "Enter an http(s) URL";
    else if (/[?#]/.test(v)) errors[key] = "Remove the query or fragment";
    else if (/[{}]/.test(v) && key.includes("@")) errors[key] = "Enter the URL for this region";
  };
  for (const e of spec.endpoints) {
    if (!endpointVisible(spec, draft, stored, e.option)) continue;
    const regions = endpointRegions(spec, e, draft);
    if (regions) {
      for (const r of regions)
        checkURL(`endpoint:${e.key}@${r}`, regionURL(e, draft, r).value.trim());
      continue;
    }
    checkURL(`endpoint:${e.key}`, (draft.endpoints[e.key] ?? "").trim());
  }
  return errors;
}

/** The items of a list field's draft value (one per line). */
export function listItems(value: string | boolean | undefined): string[] {
  return String(value ?? "")
    .split(/[\n,]/)
    .map((x) => x.trim())
    .filter(Boolean);
}

/**
 * A list as chips: type a value and press Enter (or a comma) to add it, and
 * remove one with its cross. The value is kept one item per line.
 */
function ChipListInput({
  label,
  placeholder,
  help,
  error,
  value,
  onChange,
  disabled,
}: {
  label: string;
  placeholder?: string;
  help?: string;
  error?: string;
  value: string;
  onChange: (v: string) => void;
  /** Locked form: chips cannot be removed, not even from the keyboard. */
  disabled?: boolean;
}) {
  const [text, setText] = useState("");
  const items = listItems(value);
  const add = (raw: string) => {
    const next = [...items];
    for (const part of raw.split(/[\n,]/)) {
      const t = part.trim();
      if (t && !next.includes(t)) next.push(t);
    }
    onChange(next.join("\n"));
    setText("");
  };
  return (
    <Box>
      <TextInput
        label={label}
        placeholder={
          placeholder ? `${placeholder}, then press Enter` : "Type a value, then press Enter"
        }
        value={text}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e: React.KeyboardEvent) => {
          if ((e.key === "Enter" || e.key === ",") && text.trim()) {
            e.preventDefault();
            add(text);
          } else if (e.key === "Backspace" && !text && items.length > 0) {
            onChange(items.slice(0, -1).join("\n"));
          }
        }}
        onBlur={() => {
          if (text.trim()) add(text);
        }}
        error={!!error}
        helperText={error ?? help}
      />
      {items.length > 0 && (
        <Stack direction="row" spacing={1} useFlexGap flexWrap="wrap" sx={{ mt: 1 }}>
          {items.map((it) => (
            <Chip
              key={it}
              label={it}
              size="small"
              onDelete={
                disabled ? undefined : () => onChange(items.filter((x) => x !== it).join("\n"))
              }
              aria-label={it}
            />
          ))}
        </Stack>
      )}
    </Box>
  );
}

/**
 * The values an endpoint is used for (one URL each): fixed values, or the
 * items of the list field that fills its placeholder (Regions, Locations).
 * undefined for an endpoint with a single URL.
 */
export function endpointRegions(
  spec: ShadowProviderSpec,
  e: ShadowEndpointSpec,
  draft: ConnectionDraft,
): string[] | undefined {
  if (e.placeholders.length !== 1) return undefined;
  if (e.fillValues && e.fillValues.length > 0) return e.fillValues;
  if (!e.fillFrom || !spec.fields.some((f) => f.key === e.fillFrom)) return undefined;
  const exclude = e.fillExclude ?? [];
  return listItems(draft.values[e.fillFrom]).filter((v) => !exclude.includes(v));
}

/**
 * The endpoints sent on save: every template, and the URL of each region the
 * form still lists (the service drops those equal to the official URL).
 */
export function endpointsToSave(
  spec: ShadowProviderSpec,
  draft: ConnectionDraft,
): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(draft.endpoints)) {
    if (!k.includes("@")) out[k] = v.trim();
  }
  for (const e of spec.endpoints) {
    for (const r of endpointRegions(spec, e, draft) ?? []) {
      const set = draft.endpoints[`${e.key}@${r}`];
      if (set !== undefined) out[`${e.key}@${r}`] = set.trim();
    }
  }
  return out;
}

/** An endpoint template with its placeholder filled in. */
export function fillRegion(template: string, region: string, placeholder = "region"): string {
  return template.split(`{${placeholder}}`).join(region).replace(/\/+$/, "");
}

/** The URL of one region: the one the user set, or the template filled in. */
export function regionURL(
  e: ShadowEndpointSpec,
  draft: ConnectionDraft,
  region: string,
): { value: string; official: string } {
  const official = fillRegion(draft.endpoints[e.key] || e.default, region, e.placeholders[0]);
  const set = draft.endpoints[`${e.key}@${region}`];
  return { value: set ?? official, official };
}

/**
 * The docs page section that says where to find a field's value: the docs site
 * of this version and the field's docs path. Undefined without either.
 */
export function fieldDocsUrl(field: ShadowFieldSpec): string | undefined {
  const site = globalConfig.docsUrl?.trim().replace(/\/+$/, "");
  if (!site || !field.docsPath) return undefined;
  return `${site}${field.docsPath}`;
}

/**
 * A link under a field to the docs page section about where to find its value
 * and the permissions it needs, which links the platform's own pages. Nothing
 * for a field without one, or when no docs site is configured.
 */
export function FieldHelpLink({ field }: { field: ShadowFieldSpec }) {
  const href = fieldDocsUrl(field);
  if (!href) return null;
  return (
    <Link
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      variant="caption"
      aria-label={`Where do I find this? ${field.label} (opens in a new tab)`}
      sx={{ display: "inline-flex", alignItems: "center", gap: 0.5, mt: 0.5 }}
    >
      Where do I find this?
      <ExternalLink size={12} aria-hidden />
    </Link>
  );
}

/** The API URL of github.com, the only GitHub a source scans. */
const GITHUB_API_URL = "https://api.github.com";

/**
 * Whether a GitHub source was saved with a self-hosted server's API URL. The
 * github.com URL, stored as the default by earlier versions, is not one.
 */
export function isSelfHostedGitHub(c: ShadowConnectionResponse | undefined): boolean {
  if (c?.provider !== "github") return false;
  const api = (c.endpoints?.api ?? "").trim().replace(/\/+$/, "");
  return api !== "" && api.toLowerCase() !== GITHUB_API_URL;
}

function FieldInput({
  field,
  draft,
  setDraft,
  error,
  storedHint,
  hostChanged,
  inChoice,
  disabled,
}: {
  field: ShadowFieldSpec;
  draft: ConnectionDraft;
  setDraft: (d: ConnectionDraft) => void;
  error?: string;
  storedHint?: string;
  /** An endpoint host changed, so the stored credential must be entered again. */
  hostChanged?: boolean;
  /** The field is one of the provider's "one of these credentials". */
  inChoice?: boolean;
  /** The form is locked. */
  disabled?: boolean;
}) {
  const setValue = (v: string | boolean) =>
    setDraft({ ...draft, values: { ...draft.values, [field.key]: v } });
  // A recommended field or one of a credential choice is not plain optional.
  const optional = field.required || field.recommended || inChoice ? "" : " (optional)";
  const recommendedChip = field.recommended ? (
    <Chip size="small" color="primary" variant="outlined" label="Recommended" sx={{ ml: 1 }} />
  ) : null;
  if (field.kind === "checkbox") {
    return (
      <Box>
        <FormControlLabel
          control={
            <Checkbox
              checked={draft.values[field.key] === true}
              onChange={(e) => setValue(e.target.checked)}
            />
          }
          label={field.label}
        />
        {field.help && (
          <Typography variant="caption" color="text.secondary" component="p" sx={{ ml: 4 }}>
            {field.help}
          </Typography>
        )}
      </Box>
    );
  }
  if (field.kind === "key_map") {
    const rows = draft.keyMaps[field.key] ?? [];
    const setRows = (next: KeyMapRow[]) =>
      setDraft({ ...draft, keyMaps: { ...draft.keyMaps, [field.key]: next } });
    const keyPlaceholder = (r: KeyMapRow) => {
      if (!r.id || r.key) return "Key";
      return hostChanged
        ? "The endpoint host changed: enter the key again"
        : "Stored — leave empty to keep";
    };
    return (
      <Box>
        <Typography variant="body2" fontWeight={500}>
          {`${field.label}${optional}`}
          {recommendedChip}
        </Typography>
        {field.help && (
          <Typography variant="caption" color="text.secondary" component="p" sx={{ mb: 1 }}>
            {field.help}
          </Typography>
        )}
        {error && (
          <Typography variant="caption" color="error" component="p" sx={{ mb: 1 }}>
            {error}
          </Typography>
        )}
        <Stack spacing={1}>
          {rows.map((r, i) => (
            <Stack key={i} direction="row" spacing={1} alignItems="flex-start">
              <Box sx={{ flex: 1 }}>
                <TextInput
                  slotProps={{ htmlInput: { "aria-label": `${field.label} ID ${i + 1}` } }}
                  placeholder={field.placeholder}
                  value={r.id}
                  size="small"
                  maxLength={INPUT_LIMITS.SHORT_TEXT}
                  hideCharacterCount
                  onChange={(e) =>
                    setRows(rows.map((x, j) => (j === i ? { ...x, id: e.target.value } : x)))
                  }
                />
              </Box>
              <Box sx={{ flex: 2 }}>
                <TextInput
                  slotProps={{ htmlInput: { "aria-label": `${field.label} key ${i + 1}` } }}
                  type="password"
                  autoComplete="off"
                  placeholder={keyPlaceholder(r)}
                  value={r.key}
                  size="small"
                  onChange={(e) =>
                    setRows(rows.map((x, j) => (j === i ? { ...x, key: e.target.value } : x)))
                  }
                />
              </Box>
              <Tooltip title="Remove">
                <IconButton
                  aria-label={`Remove ${field.label} ${i + 1}`}
                  onClick={() => setRows(rows.filter((_, j) => j !== i))}
                >
                  <Trash2 size={16} />
                </IconButton>
              </Tooltip>
            </Stack>
          ))}
          <Box>
            <Button
              size="small"
              variant="text"
              startIcon={<Plus size={14} />}
              onClick={() => setRows([...rows, { id: "", key: "" }])}
            >
              Add
            </Button>
          </Box>
        </Stack>
      </Box>
    );
  }
  if (field.kind === "list") {
    return (
      <ChipListInput
        label={`${field.label}${optional}`}
        placeholder={field.placeholder}
        help={field.help}
        error={error}
        value={String(draft.values[field.key] ?? "")}
        onChange={setValue}
        disabled={disabled}
      />
    );
  }
  const isSecret = field.kind === "secret";
  const multiline = field.key === "serviceAccountJson";
  // A stored optional secret can be removed (for example the AWS session
  // token).
  const canRemove = isSecret && !!storedHint && !field.required;
  const removed = draft.removed.includes(field.key);
  const setRemoved = (on: boolean) =>
    setDraft({
      ...draft,
      values: on ? { ...draft.values, [field.key]: "" } : draft.values,
      removed: on
        ? [...draft.removed.filter((k) => k !== field.key), field.key]
        : draft.removed.filter((k) => k !== field.key),
    });
  const input = (
    <TextInput
      label={`${field.label}${optional}`}
      placeholder={
        removed
          ? "Removed when you save"
          : isSecret && storedHint
            ? hostChanged
              ? `Stored (${storedHint}). The endpoint host changed: enter it again.`
              : `Stored (${storedHint}). Leave empty to keep it.`
            : field.placeholder
      }
      type={isSecret && !multiline ? "password" : "text"}
      autoComplete="off"
      multiline={multiline}
      minRows={multiline ? 3 : undefined}
      value={String(draft.values[field.key] ?? "")}
      onChange={(e) => setValue(e.target.value)}
      disabled={removed}
      error={!!error}
      helperText={
        error ?? (removed ? `The stored ${field.label} is removed when you save.` : field.help)
      }
    />
  );
  if (!recommendedChip && !canRemove) return input;
  return (
    <Box>
      {recommendedChip && (
        <Box sx={{ mb: 1 }}>
          <Typography variant="body2" fontWeight={500} component="span">
            {field.label}
          </Typography>
          {recommendedChip}
        </Box>
      )}
      {input}
      {canRemove && (
        <Button
          size="small"
          variant="text"
          color={removed ? "primary" : "error"}
          sx={{ mt: 0.5 }}
          onClick={() => setRemoved(!removed)}
        >
          {removed ? `Keep the stored ${field.label}` : `Remove the stored ${field.label}`}
        </Button>
      )}
    </Box>
  );
}

/**
 * One endpoint's base URL, prefilled with the official one; a changed value
 * says it is not the official endpoint (the credential is sent to it).
 */
function EndpointInput({
  endpoint: e,
  draft,
  setDraft,
  error,
  regions,
  errors,
  spec,
}: {
  endpoint: ShadowEndpointSpec;
  draft: ConnectionDraft;
  setDraft: (d: ConnectionDraft) => void;
  error: string | undefined;
  /** Set for a per-value endpoint: one URL per region or location. */
  regions?: string[];
  errors?: Record<string, string>;
  spec?: ShadowProviderSpec;
}) {
  if (regions && regions.length > 0) {
    return (
      <Box>
        <Typography variant="body2" fontWeight={500} sx={{ mb: 1 }}>
          {e.label}
        </Typography>
        <Stack spacing={1}>
          {regions.map((r) => {
            const { value, official } = regionURL(e, draft, r);
            const err = errors?.[`endpoint:${e.key}@${r}`];
            return (
              <Stack key={r} direction="row" spacing={1} alignItems="flex-start">
                <Chip label={r} size="small" sx={{ mt: 1, minWidth: 96 }} />
                <Box sx={{ flex: 1 }}>
                  <TextInput
                    size="small"
                    slotProps={{ htmlInput: { "aria-label": `${e.label} (${r})` } }}
                    value={value}
                    onChange={(ev) =>
                      setDraft({
                        ...draft,
                        endpoints: { ...draft.endpoints, [`${e.key}@${r}`]: ev.target.value },
                      })
                    }
                    error={!!err}
                    helperText={
                      err ??
                      (value.trim().replace(/\/+$/, "") !== official
                        ? `Not the official endpoint (${official}).`
                        : undefined)
                    }
                  />
                </Box>
              </Stack>
            );
          })}
        </Stack>
      </Box>
    );
  }
  const value = draft.endpoints[e.key] ?? "";
  const custom = value.trim() !== e.default;
  return (
    <TextInput
      label={e.label}
      placeholder={e.default}
      value={value}
      onChange={(ev) =>
        setDraft({ ...draft, endpoints: { ...draft.endpoints, [e.key]: ev.target.value } })
      }
      error={!!error}
      helperText={
        error ??
        (custom
          ? `Not the official endpoint (${e.default}).`
          : regions
            ? `{${e.placeholders[0]}} is filled in for each ${
                spec?.fields.find((f) => f.key === e.fillFrom)?.label.toLowerCase() ?? "value"
              } you add; then you can change the URL of each one.`
            : e.help)
      }
    />
  );
}

/** Create (connections/new) or edit (connections/:connectionId/edit) a provider connection. */
export function ConnectionEditor({
  orgName,
  listPath,
}: {
  orgName: string | undefined;
  listPath: string;
}) {
  const { connectionId } = useParams<{ connectionId?: string }>();
  const navigate = useNavigate();
  const location = useLocation();
  const [searchParams] = useSearchParams();
  const returnTo = useReturnTo(`${listPath}?tab=platforms`);
  const providers = useShadowProviders(orgName);
  const existing = useShadowConnection(orgName, connectionId);
  const create = useCreateShadowConnection(orgName);
  const update = useUpdateShadowConnection(orgName, connectionId);
  const runner = useCreateShadowRunnerScan(orgName);
  const inventoryUpload = useUploadShadowInventory(orgName);
  const draftTest = useTestShadowConnectionDraft(orgName);
  const isEdit = !!connectionId;
  const [draft, setDraft] = useState<ConnectionDraft | null>(null);
  const [initial, setInitial] = useState<string>("");
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [serverError, setServerError] = useState<string | null>(null);
  // null until the user toggles Advanced configuration.
  const [advancedOpen, setAdvancedOpen] = useState<boolean | null>(null);
  // GitHub: the scan command options, the saved platform
  // (the form is then locked) and the command issued for it. The command
  // holds a scan token, so it lives only in this state.
  const [aiReview, setAiReview] = useState(false);
  const [directUpload, setDirectUpload] = useState(false);
  const [savedId, setSavedId] = useState<string | null>(null);
  const [issued, setIssued] = useState<ShadowRunnerScanResponse | null>(null);
  // What was saved: the issued command is built from it, not from the form.
  const [savedInput, setSavedInput] = useState<ScanCommandInput | null>(null);
  const [scanError, setScanError] = useState<string | null>(null);
  // Bring your own inventory: the file to upload once the source is saved, and what it gave.
  const inventoryFile = useInventoryFile();
  const [uploaded, setUploaded] = useState<ShadowInventoryUploadResponse | null>(null);
  const [uploadError, setUploadError] = useState<string | null>(null);
  // An AI platform: the result of testing the form's values before saving them.
  // The result of testing the form, with the name it was tested under.
  const [testResult, setTestResult] = useState<{
    name: string;
    result: ShadowConnectionTest;
  } | null>(null);
  const [testError, setTestError] = useState<string | null>(null);
  // Creating: the chosen source is in the URL (?source=), so browser Back, the back link and
  // Cancel return to the picker. No or an unknown source shows the picker.
  const chosen = isEdit
    ? undefined
    : providers.data?.providers.find((p) => p.provider === searchParams.get("source"));
  const chosenKey = chosen?.provider ?? "";
  // The source the form's state below was set up for ("" for the picker), and a count that
  // goes up with each fresh form, so a late reply can tell it belongs to an earlier one.
  const [form, setForm] = useState<{ key: string; gen: number } | null>(null);
  const formGen = form?.gen ?? 0;

  // A new source (or back to the picker) starts afresh. Set while rendering, not in an effect,
  // so the form never shows the previous source's state. Choosing is not an unsaved change:
  // initial is the fresh draft. The issued scan token is dropped with the rest.
  if (!isEdit && providers.data && form?.key !== chosenKey) {
    const d = initialDraft(chosen, undefined);
    if (chosen) {
      d.name =
        chosen.provider === CUSTOM_PLATFORM
          ? "My agent inventory"
          : `${chosen.displayName} connector`;
    }
    setForm({ key: chosenKey, gen: formGen + 1 });
    setDraft(d);
    setInitial(JSON.stringify(d));
    setErrors({});
    setServerError(null);
    setAdvancedOpen(null);
    setAiReview(false);
    setDirectUpload(false);
    setSavedId(null);
    setIssued(null);
    setSavedInput(null);
    setScanError(null);
    inventoryFile.reset();
    setUploaded(null);
    setUploadError(null);
    setTestResult(null);
    setTestError(null);
  }

  // The form shown now. A save, scan command or upload that finishes after the user went back
  // to the picker belongs to an earlier form: it must not lock, or show a command on, this one.
  const shownGen = useRef(formGen);
  useEffect(() => {
    shownGen.current = formGen;
  }, [formGen]);
  const stillShown = (gen: number) => shownGen.current === gen;
  // A test of an earlier form must not keep this one busy ("Testing…").
  const resetDraftTest = draftTest.reset;
  useEffect(() => {
    resetDraftTest();
  }, [formGen, resetDraftTest]);

  const spec = useMemo(
    () =>
      providers.data?.providers.find(
        (p) => p.provider === (draft?.provider || existing.data?.provider),
      ),
    [providers.data, draft?.provider, existing.data?.provider],
  );

  // Once an endpoint host changes, the stored credential is not kept.
  const hostChanged = useMemo(
    () => !!spec && !!draft && endpointHostChanged(spec, draft, existing.data),
    [spec, draft, existing.data],
  );

  // What the scan can analyze with the form as it is now.
  const statuses = useMemo(
    () =>
      spec && draft
        ? evaluateCapabilities(spec, draft, credentialBasis(spec, draft, existing.data))
        : [],
    [spec, draft, existing.data],
  );

  useEffect(() => {
    // Creating is set up from the URL above.
    if (!isEdit || draft || !providers.data) return;
    if (isEdit && !existing.data) return;
    const s = isEdit
      ? providers.data.providers.find((p) => p.provider === existing.data?.provider)
      : undefined;
    const d = initialDraft(s, existing.data);
    setDraft(d);
    setInitial(JSON.stringify(d));
  }, [draft, providers.data, existing.data, isEdit]);

  // Advanced configuration opens by itself while one of its fields holds a
  // value or has an error, until the user toggles it.
  const showAdvanced =
    advancedOpen ??
    (!!spec &&
      !!draft &&
      (advancedInUse(spec, draft, existing.data) ||
        spec.fields.some((f) => f.advanced && !!errors[f.key]) ||
        spec.endpoints.some((e) => e.advanced && !!errors[`endpoint:${e.key}`])));

  const isDirty = !!draft && JSON.stringify(draft) !== initial;
  // A GitHub source saved with a self-hosted server, from before they were removed: saving
  // it, even unchanged, stores it without the server, so it can be scanned on github.com.
  const selfHosted = !!spec?.sourceHost && isSelfHostedGitHub(existing.data);
  // A chosen inventory file not uploaded yet is an unsaved change too.
  const { allowNavigation } = useUnsavedChangesGuard(
    isDirty || (!!inventoryFile.file && !uploaded),
  );
  const saving = create.isPending || update.isPending;
  const testing = draftTest.isPending;
  // Only an AI platform holds a credential to test.
  const canTest = !!spec && !spec.sourceHost && !spec.fileUpload;
  const signalNames = useMemo(
    () => new Map((providers.data?.signals ?? []).map((d) => [d.code, d.name])),
    [providers.data],
  );
  const uploading = inventoryUpload.isPending;
  const testHintId = useId();
  const testHint = isEdit
    ? "Check the values on this form, including unsaved changes, before you save them."
    : "Check the credential and endpoints before you add the source. Nothing is saved.";
  // Also while a test runs, so its result is for the values on the form.
  const locked = !!savedId || saving || testing;

  // Keeps location.state so useReturnTo still knows where the user came from, and marks the
  // form as opened from the picker.
  const choose = (p: ShadowProviderSpec) =>
    navigate(`${location.pathname}?source=${encodeURIComponent(p.provider)}`, {
      state: { ...(location.state as object | null), fromPicker: true },
    });
  // Cancel discards the form: editing returns to where the user came from, creating to the
  // picker. Opened from the picker, it steps back to it, so browser Back from the picker
  // then leaves rather than reopening the form.
  const cancel = () =>
    allowNavigation(() => {
      if (isEdit) navigate(returnTo);
      else if ((location.state as { fromPicker?: boolean } | null)?.fromPicker) navigate(-1);
      else navigate(location.pathname, { state: location.state });
    });

  // Issues the scan command of the saved platform; Try again repeats only this.
  const issueCommand = (id: string) => {
    const gen = formGen;
    setScanError(null);
    runner.mutate(
      { connectionId: id, aiReview, directUpload },
      {
        onSuccess: (r) => {
          // The response holds a token: keep it only in this page's state, and only for the
          // form it was issued for.
          if (stillShown(gen)) setIssued(r);
          runner.reset();
        },
        onError: (e) =>
          stillShown(gen) &&
          setScanError(
            (e as { message?: string })?.message ??
              "The connector is saved, but the scan command could not be generated.",
          ),
      },
    );
  };

  // Uploads the chosen inventory file to the saved source; Upload repeats only this.
  const uploadInventory = (id: string) => {
    const file = inventoryFile.file;
    if (!file) return;
    const gen = formGen;
    setUploadError(null);
    inventoryUpload.mutate(
      { connectionId: id, file },
      {
        onSuccess: (r) => {
          if (stillShown(gen)) setUploaded(r);
          inventoryUpload.reset();
        },
        onError: (e) =>
          stillShown(gen) &&
          setUploadError(`The source is saved. ${inventoryUploadErrorMessage(e)}`),
      },
    );
  };

  // Tests the form's values without saving them. Editing, an empty secret uses the
  // stored one, unless an endpoint host changed.
  const testConnection = () => {
    if (!draft || !spec) return;
    const found = validateDraft(spec, draft, existing.data);
    setErrors(found);
    if (Object.keys(found).length > 0) return;
    setTestError(null);
    const gen = formGen;
    const testedName = draft.name.trim();
    draftTest.mutate(
      {
        ...(isEdit && connectionId ? { connectionId } : {}),
        name: testedName,
        provider: spec.provider,
        endpoints: endpointsToSave(spec, draft),
        settings: toSettings(spec, draft),
        ...(isEdit && draft.removed.length > 0 ? { removeSecrets: draft.removed } : {}),
      },
      {
        onSuccess: (r) => stillShown(gen) && setTestResult({ name: testedName, result: r }),
        onError: (e) =>
          stillShown(gen) &&
          setTestError(
            (e as { message?: string })?.message ??
              "The connection could not be tested. Check the values and try again.",
          ),
      },
    );
  };

  const save = () => {
    if (!draft || !spec) return;
    const found = validateDraft(spec, draft, existing.data);
    setErrors(found);
    if (Object.keys(found).length > 0) return;
    setServerError(null);
    const body = {
      name: draft.name.trim(),
      provider: spec.provider,
      endpoints: endpointsToSave(spec, draft),
      settings: toSettings(spec, draft),
      ...(isEdit && draft.removed.length > 0 ? { removeSecrets: draft.removed } : {}),
    };
    const gen = formGen;
    const onSuccess = () => allowNavigation(() => navigate(returnTo));
    const onError = (e: unknown) =>
      stillShown(gen) &&
      setServerError(
        (e as { message?: string })?.message ??
          "The connector could not be saved. Check the values and try again.",
      );
    if (spec.fileUpload && inventoryFile.file) {
      // Saved: lock the form, then upload the file to it.
      const onSaved = (id: string) => {
        if (!stillShown(gen)) return;
        setInitial(JSON.stringify(draft));
        setSavedId(id);
        uploadInventory(id);
      };
      if (!connectionId) create.mutate(body, { onSuccess: (c) => onSaved(c.id), onError });
      else if (!isDirty) onSaved(connectionId);
      else update.mutate(body, { onSuccess: () => onSaved(connectionId), onError });
      return;
    }
    if (spec.sourceHost) {
      // Saved: lock the form, then issue the scan command for it.
      const onSaved = (id: string) => {
        if (!stillShown(gen)) return;
        setInitial(JSON.stringify(draft));
        setSavedInput({ settings: body.settings, endpoints: body.endpoints });
        setSavedId(id);
        issueCommand(id);
      };
      if (!connectionId) create.mutate(body, { onSuccess: (c) => onSaved(c.id), onError });
      else if (!isDirty && !selfHosted) onSaved(connectionId);
      else update.mutate(body, { onSuccess: () => onSaved(connectionId), onError });
      return;
    }
    if (isEdit) update.mutate(body, { onSuccess, onError });
    else create.mutate(body, { onSuccess, onError });
  };

  const title = isEdit ? `Edit ${existing.data?.name ?? "connector"}` : "Add a source";
  // The create form's back link returns to the picker; through the unsaved-changes guard.
  const back = chosen
    ? { backHref: location.pathname, backState: location.state, backLabel: "Back to Add a source" }
    : { backHref: returnTo, backLabel: "Back to Shadow Agent Discovery" };

  if (providers.isLoading || (isEdit && existing.isLoading) || !draft) {
    return (
      <PageLayout title={title} disableIcon {...back}>
        <Skeleton variant="rounded" height={320} />
      </PageLayout>
    );
  }

  return (
    <PageLayout title={title} disableIcon {...back}>
      {!spec ? (
        <PlatformPicker providers={providers.data?.providers ?? []} onChoose={choose} />
      ) : spec.fileUpload ? (
        <Stack spacing={2.5}>
          <Stack direction="row" spacing={1.5} alignItems="center">
            <ProviderLogoTile provider={spec.provider} size={36} />
            <Typography variant="subtitle1">{spec.displayName}</Typography>
          </Stack>
          {spec.setupSteps && spec.setupSteps.length > 0 && (
            <Stack component="ol" spacing={0.5} sx={{ m: 0, pl: 2.5 }}>
              {spec.setupSteps.map((step) => (
                <Typography key={step} component="li" variant="body2" color="text.secondary">
                  {step}
                </Typography>
              ))}
            </Stack>
          )}
          <Grid container>
            <Grid size={{ xs: 12, md: 6, xl: 4 }}>
              <TextInput
                label="Name"
                placeholder="e.g. HR agent inventory"
                value={draft.name}
                maxLength={INPUT_LIMITS.NAME}
                hideCharacterCount
                disabled={locked}
                onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                error={!!errors.name}
                helperText={errors.name}
              />
            </Grid>
          </Grid>
          <InventoryFilePanel
            orgName={orgName}
            fields={spec.inventoryFields ?? []}
            state={inventoryFile}
            result={uploaded}
            error={uploadError}
            disabled={saving || uploading || !!uploaded}
          />
          {serverError && <Alert severity="error">{serverError}</Alert>}
          <Stack direction="row" spacing={1.5} justifyContent="flex-start">
            {savedId && uploaded ? (
              <Button variant="contained" onClick={() => allowNavigation(() => navigate(returnTo))}>
                Done
              </Button>
            ) : savedId ? (
              <>
                <Button
                  variant="contained"
                  onClick={() => uploadInventory(savedId)}
                  disabled={!inventoryFile.file || uploading}
                >
                  {uploading ? "Uploading…" : "Upload"}
                </Button>
                <Button
                  variant="outlined"
                  onClick={() => allowNavigation(() => navigate(returnTo))}
                  disabled={uploading}
                >
                  Done
                </Button>
              </>
            ) : (
              <>
                <Button variant="contained" onClick={save} disabled={saving}>
                  {inventoryFile.file
                    ? isEdit
                      ? "Save and upload"
                      : "Add source and upload"
                    : isEdit
                      ? "Save"
                      : "Add source"}
                </Button>
                {/* Not while saving: leaving then would save the source but never
                    upload the chosen file. */}
                <Button variant="outlined" disabled={saving} onClick={cancel}>
                  Cancel
                </Button>
              </>
            )}
          </Stack>
        </Stack>
      ) : (
        <Grid container spacing={3}>
          {/* One field per row. An agent platform's form spans the page; a source host keeps
              its scan command panel beside the form. */}
          <Grid size={{ xs: 12, lg: spec.sourceHost ? 7 : 12 }}>
            <Stack spacing={2.5}>
              <Stack direction="row" spacing={1.5} alignItems="center">
                <ProviderLogoTile provider={spec.provider} size={36} />
                <Typography variant="subtitle1">{spec.displayName}</Typography>
                {spec.sourceHost && <SourceScanGuide spec={spec} />}
              </Stack>
              <AnalyzeSection
                providerName={spec.displayName}
                statuses={statuses}
                notListed={spec.notListed}
                sourceHost={!!spec.sourceHost}
              />
              {/* Locked while saving, and once a source host is saved. */}
              <Box
                component="fieldset"
                disabled={locked}
                sx={{
                  border: 0,
                  p: 0,
                  m: 0,
                  minWidth: 0,
                  ...(locked && { pointerEvents: "none", opacity: 0.7 }),
                }}
              >
                <Stack spacing={2.5}>
                  <TextInput
                    label="Name"
                    placeholder={
                      spec.sourceHost
                        ? `e.g. ${spec.displayName} my-org`
                        : "e.g. OpenAI production"
                    }
                    value={draft.name}
                    maxLength={INPUT_LIMITS.NAME}
                    hideCharacterCount
                    onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                    error={!!errors.name}
                    helperText={errors.name}
                  />
                  {(() => {
                    const visible = spec.fields.filter((f) => fieldVisible(f, draft));
                    const endpointsUnder = (f: ShadowFieldSpec) =>
                      spec.endpoints.filter(
                        (e) =>
                          endpointHost(spec, e)?.key === f.key &&
                          endpointVisible(spec, draft, existing.data, e.option),
                      );
                    const renderField = (f: ShadowFieldSpec) => {
                      const under = endpointsUnder(f);
                      return (
                        <Box key={f.key}>
                          <FieldInput
                            field={f}
                            draft={draft}
                            setDraft={setDraft}
                            error={errors[f.key]}
                            storedHint={existing.data?.secretHints?.[f.key]}
                            hostChanged={hostChanged}
                            inChoice={spec.credentialChoice?.fields.includes(f.key)}
                            disabled={locked}
                          />
                          <FieldHelpLink field={f} />
                          {under.length > 0 && (
                            <Stack spacing={2} sx={{ pl: f.kind === "checkbox" ? 4 : 0, mt: 1.5 }}>
                              {under.map((e) => (
                                <EndpointInput
                                  key={e.key}
                                  endpoint={e}
                                  draft={draft}
                                  setDraft={setDraft}
                                  error={errors[`endpoint:${e.key}`]}
                                  regions={endpointRegions(spec, e, draft)}
                                  errors={errors}
                                  spec={spec}
                                />
                              ))}
                            </Stack>
                          )}
                        </Box>
                      );
                    };
                    const advanced = visible.filter((f) => f.advanced);
                    const advancedEndpoints = spec.endpoints.filter(
                      (e) =>
                        e.advanced &&
                        !endpointHost(spec, e) &&
                        endpointVisible(spec, draft, existing.data, e.option),
                    );
                    const advancedBlock = (
                      <Box
                        key="advanced"
                        sx={{ border: 1, borderColor: "divider", borderRadius: 1 }}
                      >
                        <Button
                          variant="text"
                          onClick={() => setAdvancedOpen(!showAdvanced)}
                          startIcon={
                            showAdvanced ? <ChevronDown size={16} /> : <ChevronRight size={16} />
                          }
                          aria-expanded={showAdvanced}
                          sx={{ m: 0.5 }}
                        >
                          Advanced configuration
                        </Button>
                        {showAdvanced && (
                          <Stack spacing={2.5} sx={{ px: 2, pb: 2 }}>
                            {advanced.map(renderField)}
                            {advancedEndpoints.map((e) => (
                              <EndpointInput
                                key={e.key}
                                endpoint={e}
                                draft={draft}
                                setDraft={setDraft}
                                error={errors[`endpoint:${e.key}`]}
                                regions={endpointRegions(spec, e, draft)}
                                errors={errors}
                                spec={spec}
                              />
                            ))}
                          </Stack>
                        )}
                      </Box>
                    );
                    const out: React.ReactNode[] = [];
                    let lastSection: string | undefined;
                    let placed = false;
                    for (const f of visible) {
                      if (f.advanced) {
                        if (!placed) out.push(advancedBlock);
                        placed = true;
                        continue;
                      }
                      if (f.section && f.section !== lastSection) {
                        out.push(
                          <Typography key={`section:${f.section}`} variant="subtitle1">
                            {f.section}
                          </Typography>,
                        );
                      }
                      lastSection = f.section;
                      out.push(renderField(f));
                    }
                    if (!placed && advancedEndpoints.length > 0) out.push(advancedBlock);
                    return out;
                  })()}
                  {errors.credentialChoice && (
                    <Alert severity="error">{errors.credentialChoice}</Alert>
                  )}

                  {spec.endpoints.some(
                    (e) =>
                      !endpointHost(spec, e) &&
                      !e.advanced &&
                      endpointVisible(spec, draft, existing.data, e.option),
                  ) && (
                    <Box>
                      <Typography variant="subtitle1">Endpoints</Typography>
                      <Typography variant="body2" color="text.secondary" sx={{ mb: 1.5 }}>
                        The official endpoints are filled in. Change one only to reach the
                        platform through a host you trust: the credential is sent to it.
                        Placeholders such as {"{region}"} are filled in for each region or location
                        you scan.
                      </Typography>
                      <Stack spacing={2}>
                        {spec.endpoints
                          .filter(
                            (e) =>
                              !endpointHost(spec, e) &&
                              !e.advanced &&
                              endpointVisible(spec, draft, existing.data, e.option),
                          )
                          .map((e) => (
                            <EndpointInput
                              key={e.key}
                              endpoint={e}
                              draft={draft}
                              setDraft={setDraft}
                              error={errors[`endpoint:${e.key}`]}
                              regions={endpointRegions(spec, e, draft)}
                              errors={errors}
                              spec={spec}
                            />
                          ))}
                      </Stack>
                    </Box>
                  )}
                </Stack>
              </Box>

              {selfHosted && !savedId && (
                <Alert severity="info">
                  This source was saved with a self-hosted GitHub server, which is no longer
                  supported. Save it to scan the organization on github.com instead.
                </Alert>
              )}
              {serverError && <Alert severity="error">{serverError}</Alert>}
              {canTest && testError && (
                <Alert severity="error" onClose={() => setTestError(null)}>
                  {testError}
                </Alert>
              )}
              <Stack direction="row" spacing={1.5} justifyContent="flex-start">
                {savedId ? (
                  <Button
                    variant="contained"
                    onClick={() => allowNavigation(() => navigate(returnTo))}
                    disabled={runner.isPending}
                  >
                    Done
                  </Button>
                ) : (
                  <>
                    <Button variant="contained" onClick={save} disabled={saving || testing}>
                      {spec.sourceHost
                        ? isEdit
                          ? "Save and get command"
                          : "Add source and get command"
                        : isEdit
                          ? "Save"
                          : "Add source"}
                    </Button>
                    {canTest && (
                      <Tooltip title={testHint}>
                        <span>
                          <Button
                            variant="outlined"
                            onClick={testConnection}
                            disabled={saving || testing}
                            aria-describedby={testHintId}
                          >
                            {testing ? "Testing…" : "Test connection"}
                          </Button>
                          {/* The tooltip's text, for screen readers. */}
                          <Box component="span" id={testHintId} sx={{ display: "none" }}>
                            {testHint}
                          </Box>
                        </span>
                      </Tooltip>
                    )}
                    {/* Not while saving, like the inventory form. */}
                    <Button variant="outlined" disabled={saving} onClick={cancel}>
                      Cancel
                    </Button>
                  </>
                )}
              </Stack>
            </Stack>
          </Grid>
          {canTest && (
            <ConnectionTestDialog
              name={testResult?.name || undefined}
              result={testResult?.result}
              signalNames={signalNames}
              onClose={() => setTestResult(null)}
            />
          )}
          {spec.sourceHost && (
            <Grid size={{ xs: 12, lg: 5 }}>
              <ScanCommandPanel
                draft={
                  savedInput ?? {
                    settings: toSettings(spec, draft),
                    endpoints: endpointsToSave(spec, draft),
                  }
                }
                aiReview={aiReview}
                directUpload={directUpload}
                onChange={(next) => {
                  setAiReview(next.aiReview);
                  setDirectUpload(next.directUpload);
                }}
                issued={issued}
                disabled={saving || runner.isPending}
                error={scanError}
                onRetry={savedId ? () => issueCommand(savedId) : undefined}
              />
            </Grid>
          )}
        </Grid>
      )}
    </PageLayout>
  );
}

/** Builds the edit route of a platform connection. */
export function editConnectionPath(orgId: string, connectionId: string): string {
  return generatePath(
    absoluteRouteMap.children.org.children.shadowAgentDiscovery.children.editConnection.path,
    { orgId, connectionId },
  );
}

export default ConnectionEditor;
