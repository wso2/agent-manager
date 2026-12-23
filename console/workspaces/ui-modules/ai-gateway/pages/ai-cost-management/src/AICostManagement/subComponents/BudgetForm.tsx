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

import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type MouseEvent,
  type ReactNode,
} from "react";
import {
  Accordion,
  AccordionDetails,
  AccordionSummary,
  Alert,
  Autocomplete,
  Box,
  Button,
  Chip,
  CircularProgress,
  Divider,
  Form,
  FormControlLabel,
  IconButton,
  InputAdornment,
  Menu,
  MenuItem,
  Radio,
  RadioGroup,
  Stack,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import {
  ArrowLeft,
  ArrowRight,
  ChevronDown,
  Edit,
  Lock,
  Plus,
  SearchX,
  ServerCrash,
  X,
} from "@wso2/oxygen-ui-icons-react";
import { useLocation, useNavigate, useSearchParams } from "react-router-dom";
import {
  useCreateBudget,
  useGetBudget,
  useListAllBudgets,
  useListEventDestinations,
  useListAllLLMProviders,
  useListLLMProvidersAPIKeys,
  useListOrgAgents,
  useListAllProjects,
  useTokenScopes,
  useUpdateBudget,
} from "@agent-management-platform/api-client";
import { useUnsavedChangesGuard } from "@agent-management-platform/shared-component";
import {
  PageLayout,
  StateNotice,
  TextInput,
} from "@agent-management-platform/views";
import { INPUT_LIMITS } from "@agent-management-platform/types";
import {
  LABEL_PATTERN,
  MAX_LABELS,
  budgetFromForm,
  isGatewayFieldRefusal,
  EMPTY_FORM,
  exemptionKinds,
  expressionPlaceholder,
  MAX_EXPRESSION_LENGTH,
  formFor,
  filtersFor,
  formFromBudget,
  editableFieldErrors,
  withEditableFields,
  handleFor,
  MAX_HANDLE_LENGTH,
  ANY,
  addExpressions,
  isAllValues,
  identityExpression,
  isCelKind,
  newExemption,
  newFilter,
  startFromQuery,
  duplicateNameWarning,
  isBudgetNameTaken,
  MAX_DESCRIPTION,
  limitCharacters,
  isBudgetNotFound,
  sentExemptionRows,
  sentFilterRows,
  storedFilterRows,
  serverFieldError,
  validateBudgetForm,
  type BudgetFormErrors,
  type BudgetFormState,
  type FilterRow,
  type ExemptionRow,
  KIND_LABEL,
  type ScopeKind,
} from "../budgetForm";
import {
  PERIOD_LABELS,
  PERIOD_RESETS,
  allOfKind,
  inSentence,
} from "./budgetLabels";
import {
  FORM_SELECT_SX,
  FORM_TOGGLE_BUTTON_SX,
  TOOLBAR_FIELD_SX,
} from "../controlSizes";
import { FitPageHeader } from "../pageHeaderFit";
import { LoadingBox } from "./LoadingBox";

interface BudgetWizardProps {
  orgName?: string;
  /** Set to edit an existing budget. */
  budgetName?: string;
  /** The page's back link: the Budgets list, or the budget. */
  backHref: string;
  backLabel: string;
  /** After a save: the budget's name. */
  onSaved: (budgetName: string) => void;
}

/** The form's pages, in order. */
/** What "Separate limit per" offers: types set to "All" or CEL; one value cannot be split. */
function splitChoices(filters: FilterRow[]): ScopeKind[] {
  const out: ScopeKind[] = [];
  for (const f of filters) {
    if (!out.includes(f.type) && (isCelKind(f.type) || isAllValues(f))) {
      out.push(f.type);
    }
  }
  return out;
}

const STEPS = [
  { key: "details", label: "Details" },
  { key: "scope", label: "Applies to and limit" },
] as const;

/** The page a field's error belongs to: the name, description and labels on Details; the
 * rest (filters, limit, and the optional exemptions and alerts) on Applies to and limit. */
function stepOfField(field: string): number {
  if (
    field === "displayName" ||
    field === "handle" ||
    field === "description" ||
    field.startsWith("labels")
  )
    return 0;
  return 1;
}

/** What a filter or a split can be, in menu order. */
const FILTER_KINDS: ScopeKind[] = [
  "llmProvider",
  "project",
  "agent",
  "apiKey",
  "team",
  "user",
  "attribute",
];
type Option = { value: string; label: string };

/** A list the form loads (providers, projects, agents, channels), for its menus' states. */
export interface ListState {
  noun: string;
  loading?: boolean;
  failed?: boolean;
  retry?: () => void;
}

/** "Couldn't load …" with a Retry, shown where the list's options would be. */
function LoadFailed({ list }: { list: ListState }) {
  return (
    <Stack direction="row" spacing={1} alignItems="center">
      <Typography variant="body2" color="error.main">
        Couldn&apos;t load {list.noun}.
      </Typography>
      {list.retry && (
        <Button
          size="small"
          variant="text"
          // onMouseDown, so the click lands before the menu closes on blur.
          onMouseDown={(e) => {
            e.preventDefault();
            list.retry?.();
          }}
          // A keyboard press is a click with no mouse button count.
          onClick={(e) => e.detail === 0 && list.retry?.()}
        >
          Retry
        </Button>
      )}
    </Stack>
  );
}

/** A titled section of a step; optional ones say so, locked ones show a lock. */
function Section({
  title,
  description,
  optional,
  locked,
  nested,
  children,
}: {
  title: string;
  /** One line under the title, only where a choice needs it. */
  description?: string;
  optional?: boolean;
  locked?: boolean;
  /** Inside another section: a smaller title. */
  nested?: boolean;
  children: ReactNode;
}) {
  return (
    <Box component="section">
      <Stack direction="row" spacing={1} alignItems="center">
        <Typography variant={nested ? "subtitle2" : "subtitle1"}>
          {title}
          {optional && (
            <Typography component="span" variant="body2" color="text.secondary">
              {" "}
              (optional)
            </Typography>
          )}
        </Typography>
        {locked && (
          <Tooltip title="Fixed once the budget is created.">
            <Box sx={{ display: "flex", color: "text.secondary" }}>
              <Lock size={16} />
            </Box>
          </Tooltip>
        )}
      </Stack>
      {description && !nested && (
        <Typography variant="body2" color="text.secondary" sx={{ mt: 0.25 }}>
          {description}
        </Typography>
      )}
      <Box sx={{ mt: nested ? 1.5 : 2 }}>{children}</Box>
    </Box>
  );
}

/**
 * The optional parts of the form, folded under one heading as the other sections are
 * titled: one line until it is clicked open.
 */
function FoldedSection({
  title,
  expanded,
  onToggle,
  children,
}: {
  title: string;
  expanded: boolean;
  onToggle: () => void;
  children: ReactNode;
}) {
  // In a box, so the page's spacing between sections lands on the box and does not
  // change when the accordion opens. The gap under the divider is 12px, not the page's 32px
  // (`&&` outranks the stack's own spacing rule).
  return (
    <Box sx={{ "&&": { mt: 1.5 } }}>
      <Accordion
        expanded={expanded}
        onChange={onToggle}
        disableGutters
        elevation={0}
        square
        sx={{
          // Plain, like the other sections: no box of its own.
          background: "transparent",
          border: 0,
          borderRadius: 0,
          boxShadow: "none",
          "&:before": { display: "none" },
        }}
      >
        <AccordionSummary
          expandIcon={<ChevronDown size={18} />}
          sx={{
            px: 0,
            minHeight: 0,
            "& .MuiAccordionSummary-content": { my: 0 },
          }}
        >
          <Typography variant="subtitle1">
            {title}
            <Typography component="span" variant="body2" color="text.secondary">
              {" "}
              (optional)
            </Typography>
          </Typography>
        </AccordionSummary>
        <AccordionDetails sx={{ px: 0, pt: 2, pb: 0 }}>
          <Stack spacing={3} divider={<Divider flexItem />}>
            {children}
          </Stack>
        </AccordionDetails>
      </Accordion>
    </Box>
  );
}

/** A pill of choices; one is on. */
export function Segmented<T extends string>({
  value,
  options,
  onChange,
  disabled,
  label,
}: {
  value: T;
  options: { value: T; label: string }[];
  onChange: (v: T) => void;
  disabled?: boolean;
  label: string;
}) {
  return (
    <ToggleButtonGroup
      exclusive
      fullWidth
      size="small"
      value={value}
      onChange={(_, v: T | null) => v && onChange(v)}
      disabled={disabled}
      aria-label={label}
      sx={{
        "& .MuiToggleButton-root": {
          textTransform: "none",
          px: 2,
          ...FORM_TOGGLE_BUTTON_SX,
        },
      }}
    >
      {options.map((o) => (
        <ToggleButton key={o.value} value={o.value}>
          {o.label}
        </ToggleButton>
      ))}
    </ToggleButtonGroup>
  );
}

/** Two or more choices as radio buttons in a row. */
function ChoiceField<T extends string>({
  label,
  value,
  options,
  onChange,
  disabled,
}: {
  label: string;
  value: T;
  options: { value: T; label: string; description?: string }[];
  onChange: (v: T) => void;
  disabled?: boolean;
}) {
  return (
    <Form.ElementWrapper label={label} name={label}>
      <RadioGroup
        value={value}
        onChange={(_, v) => onChange(v as T)}
        aria-label={label}
        // Options sit side by side as boxes; stacked on narrow screens.
        sx={{
          display: "grid",
          gridTemplateColumns: {
            xs: "1fr",
            md: `repeat(${options.length}, 1fr)`,
          },
          gap: 2,
        }}
      >
        {options.map((o) => (
          <FormControlLabel
            key={o.value}
            value={o.value}
            control={<Radio size="small" />}
            disabled={disabled}
            sx={{
              alignItems: o.description ? "flex-start" : "center",
              m: 0,
              p: 1.5,
              pl: 1,
              border: 1,
              borderRadius: 2,
              borderColor: o.value === value ? "primary.main" : "divider",
              bgcolor: "background.paper",
            }}
            label={
              o.description ? (
                <Box sx={{ pt: 0.75 }}>
                  <Typography variant="body2" fontWeight={500}>
                    {o.label}
                  </Typography>
                  <Typography variant="caption" color="text.secondary">
                    {o.description}
                  </Typography>
                </Box>
              ) : (
                <Typography variant="body2" fontWeight={500}>
                  {o.label}
                </Typography>
              )
            }
          />
        ))}
      </RadioGroup>
    </Form.ElementWrapper>
  );
}

/** The colour of the OR and AND words in a filter list; one token so both look the same. */
export const CONNECTOR_COLOR = "primary.main";

/** A small all-caps word between the chips of one row (OR when any matches) or between
 * rows (AND when all must). Both words look the same. */
export function Connector({ word }: { word: "OR" | "AND" }) {
  return (
    <Typography
      component="span"
      variant="caption"
      color={CONNECTOR_COLOR}
      sx={{ fontWeight: 600, fontSize: 12, letterSpacing: "0.02em" }}
    >
      {word}
    </Typography>
  );
}

/**
 * Picks one or more LLM providers, projects, agents or API keys, shown as chips: a
 * request matches the row when it matches any of them. "All" stands alone: picking it
 * clears the specific values, and picking a specific value clears it.
 */
function MultiValuePicker({
  kind,
  values,
  onChange,
  options,
  disabled,
  error,
  list,
  connector,
  label,
}: {
  label: string;
  kind: ScopeKind;
  values: string[];
  onChange: (v: string[]) => void;
  options: Option[];
  disabled?: boolean;
  error?: string;
  list?: ListState;
  /** Show OR between the chips: a request matches any of them. */
  connector?: boolean;
}) {
  const empty =
    kind === "apiKey"
      ? "No API keys yet."
      : kind === "agent"
        ? "No agents yet."
        : kind === "llmProvider"
          ? "No LLM providers yet."
          : "No projects yet. Add one from Projects.";
  // A saved value no longer listed (a deleted API key, or an agent's own key) stays.
  const known = [...options];
  for (const v of values) {
    if (kind === "apiKey" && !known.some((o) => o.value === v)) {
      known.push({ value: v, label: v });
    }
  }
  const selected = values.map(
    (v) => known.find((o) => o.value === v) ?? { value: v, label: v },
  );
  return (
    <Box sx={{ width: "100%" }}>
      <Autocomplete
        multiple
        size="small"
        fullWidth
        disableCloseOnSelect
        filterSelectedOptions
        options={known}
        value={selected}
        onChange={(_, picked) => {
          const next = picked.map((o) => o.value);
          const added = next.find((v) => !values.includes(v));
          onChange(added === ANY ? [ANY] : next.filter((v) => v !== ANY));
        }}
        getOptionLabel={(o) => o.label}
        isOptionEqualToValue={(a, b) => a.value === b.value}
        renderTags={(tags, getTagProps) =>
          tags.map((t, i) => {
            const { key, ...props } = getTagProps({ index: i });
            return (
              <Box
                key={key}
                component="span"
                sx={{ display: "inline-flex", alignItems: "center", gap: 0.75 }}
              >
                {connector && i > 0 && <Connector word="OR" />}
                <Chip size="small" label={t.label} {...props} />
              </Box>
            );
          })
        }
        disabled={disabled}
        loading={list?.loading}
        loadingText={`Loading ${list?.noun ?? "options"}…`}
        noOptionsText={list?.failed ? <LoadFailed list={list} /> : empty}
        renderInput={(params) => (
          <TextField
            {...params}
            placeholder={values.length ? "Add another" : "Choose one or more"}
            error={!!error}
            helperText={error}
            slotProps={{
              htmlInput: { ...params.inputProps, "aria-label": label },
            }}
          />
        )}
      />
      {/* With nothing to offer, the menu says so; with some options it would go unnoticed. */}
      {list?.failed && known.length > 0 && <LoadFailed list={list} />}
    </Box>
  );
}

/**
 * CEL expressions as chips: type one and press Enter. Only the ends are trimmed (an
 * expression has spaces, quotes and brackets). Text typed but not entered is added when
 * the input loses focus, and is reported through `onDraft` so Next and Save can add it
 * before they check the form. Enter never reaches the page.
 */
export function ExpressionChips({
  values,
  onChange,
  placeholder,
  helper,
  error,
  disabled,
  connector,
  draftKey,
  separate,
  onDraft,
  label,
}: {
  values: string[];
  onChange: (v: string[]) => void;
  placeholder: string;
  helper: string;
  error?: string;
  disabled?: boolean;
  /** AND between the chips: every expression must match. */
  connector?: "AND" | "OR";
  draftKey: string;
  /** Each expression is sent on its own (an exemption), not joined with the others. */
  separate?: boolean;
  onDraft: (key: string, text: string) => void;
  /** The input's accessible name. */
  label?: string;
}) {
  const [draft, setDraft] = useState("");
  const [draftError, setDraftError] = useState("");
  const typed = (text: string) => {
    setDraft(text);
    onDraft(draftKey, text);
  };
  // Nothing typed stays pending once the input is gone.
  useEffect(() => () => onDraft(draftKey, ""), [draftKey, onDraft]);
  const commit = (text: string) => {
    const added = addExpressions(values, text, !separate);
    if (added.error) {
      setDraftError(added.error);
      return;
    }
    setDraftError("");
    typed("");
    if (added.values.length !== values.length) onChange(added.values);
  };
  return (
    <Autocomplete
      multiple
      freeSolo
      size="small"
      fullWidth
      options={[] as string[]}
      disabled={disabled}
      value={values}
      inputValue={draft}
      onInputChange={(_, v, reason) => {
        if (reason === "input") {
          typed(v);
          setDraftError("");
        }
      }}
      onChange={(_, next, reason) => {
        if (reason === "createOption") commit(draft);
        else {
          onChange(next as string[]);
          // A refused typed condition keeps its reason: removing another condition may make
          // it fit, or not.
          setDraftError(
            draft.trim()
              ? (addExpressions(next as string[], draft, !separate).error ?? "")
              : "",
          );
        }
      }}
      renderTags={(tags, getTagProps) =>
        tags.map((t, i) => {
          const { key, ...props } = getTagProps({ index: i });
          return (
            <Box
              key={key}
              component="span"
              sx={{
                display: "inline-flex",
                alignItems: "center",
                gap: 0.75,
                maxWidth: "100%",
              }}
            >
              {connector && i > 0 && <Connector word={connector} />}
              <Chip
                size="small"
                label={t}
                {...props}
                sx={{
                  maxWidth: "100%",
                  height: "auto",
                  py: 0.25,
                  "& .MuiChip-label": {
                    whiteSpace: "normal",
                    wordBreak: "break-all",
                    fontFamily: "monospace",
                  },
                }}
              />
            </Box>
          );
        })
      }
      renderInput={(params) => (
        <TextField
          {...params}
          placeholder={
            values.length ? "Add another, then press Enter" : placeholder
          }
          error={!!(draftError || error)}
          helperText={draftError || error || helper}
          slotProps={{
            htmlInput: {
              ...params.inputProps,
              ...(label ? { "aria-label": label } : {}),
              style: { ...params.inputProps.style, fontFamily: "monospace" },
              onKeyDown: (e: React.KeyboardEvent<HTMLInputElement>) => {
                params.inputProps.onKeyDown?.(e);
                // Enter adds the chip here; it must not submit or go to the next step.
                // It is stopped before the autocomplete sees it, so the chip is added here.
                if (e.key === "Enter") {
                  e.preventDefault();
                  e.stopPropagation();
                  if (draft.trim()) commit(draft);
                }
              },
              onBlur: (e: React.FocusEvent<HTMLInputElement>) => {
                params.inputProps.onBlur?.(e);
                if (draft.trim()) commit(draft);
              },
            },
          }}
        />
      )}
    />
  );
}

/** A rounded "+ Kind" button that adds a condition, a warning or a channel. */
function AddChip({
  label,
  onClick,
  disabled,
}: {
  label: string;
  onClick: (e: MouseEvent<HTMLElement>) => void;
  disabled?: boolean;
}) {
  return (
    <Button
      variant="text"
      size="small"
      startIcon={<Plus size={14} />}
      onClick={onClick}
      disabled={disabled}
      sx={{ textTransform: "none", px: 1, ml: -1, typography: "body2" }}
    >
      {label}
    </Button>
  );
}

/**
 * What is typed into a box of chips and not yet accepted, and why it was refused. The form
 * holds it, so it survives a change of step and the form can refuse to go on without it.
 */
export interface ChipDraft {
  text: string;
  error: string;
}
export const NO_DRAFT: ChipDraft = { text: "", error: "" };

/** Warning thresholds: a labelled box of percentages; type one and press Enter. */
export function Thresholds({
  value,
  onChange,
  error,
  draft: { text: draft, error: draftError },
  onDraft,
}: {
  value: number[];
  onChange: (v: number[]) => void;
  error?: string;
  draft: ChipDraft;
  onDraft: (d: ChipDraft) => void;
}) {
  // A whole number, with spaces around it and one % after it at most.
  const percent = (typed: string) => typed.trim().replace(/\s*%$/, "");
  // Each entry is checked as it is added; the reason shows under the box.
  const accept = (entries: string[]) => {
    const next: number[] = [];
    for (const e of entries) {
      const text = percent(String(e));
      const n = Number(text);
      if (!/^\d+$/.test(text) || n < 1 || n > 1000) {
        onDraft({
          text: draft,
          error: "Enter a whole percentage from 1 to 1000.",
        });
        return;
      }
      next.push(n);
    }
    onDraft(NO_DRAFT);
    onChange([...new Set(next)].sort((x, y) => x - y));
  };
  return (
    <Form.ElementWrapper label="Warn at" name="Warn at">
      <Autocomplete
        multiple
        freeSolo
        size="small"
        autoHighlight
        // No preset list (any whole percentage is allowed): while typing, the typed
        // value is offered as "Add 122%".
        options={[] as string[]}
        filterOptions={() => {
          const typed = percent(draft);
          return /^\d+$/.test(typed) && !value.includes(Number(typed))
            ? [typed]
            : [];
        }}
        getOptionLabel={(o) => `${o}%`}
        renderOption={(props, o) => {
          const { key, ...rest } = props as typeof props & { key: string };
          return (
            <li key={key} {...rest}>
              {`Add ${o}%`}
            </li>
          );
        }}
        value={value.map(String)}
        inputValue={draft}
        onInputChange={(_, v, reason) => {
          if (reason === "input") onDraft({ text: v, error: "" });
        }}
        onChange={(_, v) => accept(v as string[])}
        renderTags={(tags, getTagProps) =>
          tags.map((t, i) => {
            const { key, ...props } = getTagProps({ index: i });
            return <Chip key={key} size="small" label={`${t}%`} {...props} />;
          })
        }
        renderInput={(params) => (
          <TextField
            {...params}
            placeholder={value.length ? "" : "e.g. 80"}
            error={!!(draftError || error)}
            helperText={
              draftError || error || "Type a percentage and press Enter."
            }
            slotProps={{
              htmlInput: {
                ...params.inputProps,
                "aria-label": "Warn at",
                // Left without Enter, what was typed is added as Enter would.
                onBlur: (e: React.FocusEvent<HTMLInputElement>) => {
                  params.inputProps.onBlur?.(e);
                  if (draft.trim()) accept([...value.map(String), draft]);
                },
              },
            }}
          />
        )}
      />
    </Form.ElementWrapper>
  );
}

/** Budget labels as chips: type a word and press Enter, as the warning percentages are. */
export function Labels({
  value,
  onChange,
  error,
  draft: { text: draft, error: draftError },
  onDraft,
  disabled,
}: {
  value: string[];
  onChange: (v: string[]) => void;
  error?: string;
  draft: ChipDraft;
  onDraft: (d: ChipDraft) => void;
  disabled?: boolean;
}) {
  // Each label is checked as it is added; the reason shows under the box.
  const accept = (entries: string[]) => {
    const next: string[] = [];
    for (const e of entries) {
      const word = String(e).trim();
      if (!LABEL_PATTERN.test(word)) {
        onDraft({
          text: draft,
          error: "Use one word: letters, digits, '.', '_' or '-'.",
        });
        return;
      }
      if (!next.includes(word)) next.push(word);
    }
    if (next.length > MAX_LABELS) {
      onDraft({ text: draft, error: `Add at most ${MAX_LABELS} labels.` });
      return;
    }
    onDraft(NO_DRAFT);
    onChange(next);
  };
  return (
    <Form.ElementWrapper label="Labels (optional)" name="Labels">
      <Autocomplete
        multiple
        freeSolo
        size="small"
        autoHighlight
        disabled={disabled}
        // Any word is allowed: while typing, the typed word is offered as "Add finance".
        options={[] as string[]}
        filterOptions={() => (draft && !value.includes(draft) ? [draft] : [])}
        renderOption={(props, o) => {
          const { key, ...rest } = props as typeof props & { key: string };
          return (
            <li key={key} {...rest}>
              {`Add ${o}`}
            </li>
          );
        }}
        value={value}
        inputValue={draft}
        onInputChange={(_, v, reason) => {
          if (reason === "input")
            onDraft({ text: v.replace(/\s/g, ""), error: "" });
        }}
        onChange={(_, v) => accept(v as string[])}
        renderTags={(tags, getTagProps) =>
          tags.map((t, i) => {
            const { key, ...props } = getTagProps({ index: i });
            return <Chip key={key} size="small" label={t} {...props} />;
          })
        }
        renderInput={(params) => (
          <TextField
            {...params}
            placeholder={value.length ? "" : "e.g. finance"}
            error={!!(draftError || error)}
            helperText={draftError || error || "Type a label and press Enter."}
            slotProps={{
              htmlInput: {
                ...params.inputProps,
                "aria-label": "Labels",
                onBlur: (e: React.FocusEvent<HTMLInputElement>) => {
                  params.inputProps.onBlur?.(e);
                  if (draft.trim()) accept([...value, draft]);
                },
              },
            }}
          />
        )}
      />
    </Form.ElementWrapper>
  );
}

/** A destination a budget can warn: it is stored by its handle and shown by its name. */
export interface ChannelOption {
  handle: string;
  name: string;
}

/** The organization's event destinations, picked in a labelled box. */
export function Channels({
  value,
  onChange,
  options,
  error,
  list,
}: {
  value: string[];
  onChange: (v: string[]) => void;
  options: ChannelOption[];
  error?: string;
  list?: ListState;
}) {
  // A channel the list does not have, such as one the caller cannot view, shows its handle.
  const names = new Map(options.map((o) => [o.handle, o.name]));
  const labelOf = (handle: string) => names.get(handle) ?? handle;
  const { enforced, resolved, scopes } = useTokenScopes();
  // Adding a channel needs events:read, which the service enforces; channels the budget
  // already has can still be kept or removed.
  const canAdd = !enforced || !resolved || scopes.has("acp:events:read");
  const denied = "Needs permission to view notification channels.";
  return (
    <Form.ElementWrapper
      label="Notification channels"
      name="Notification channels"
    >
      <Autocomplete
        multiple
        size="small"
        options={canAdd ? options.map((o) => o.handle) : []}
        getOptionLabel={labelOf}
        value={value}
        onChange={(_, v) => onChange(v)}
        loading={list?.loading}
        loadingText="Loading notification channels…"
        noOptionsText={
          !canAdd ? (
            denied
          ) : list?.failed ? (
            <LoadFailed list={list} />
          ) : options.length ? (
            "Every channel is added"
          ) : (
            "No event destinations yet"
          )
        }
        renderTags={(tags, getTagProps) =>
          tags.map((t, i) => {
            const { key, ...props } = getTagProps({ index: i });
            return (
              <Chip key={key} size="small" label={labelOf(t)} {...props} />
            );
          })
        }
        renderInput={(params) => (
          <TextField
            {...params}
            placeholder={value.length ? "" : "Choose channels"}
            error={!!error}
            helperText={error}
            slotProps={{
              htmlInput: {
                ...params.inputProps,
                "aria-label": "Notification channels",
              },
            }}
          />
        )}
      />
      {!canAdd && (
        <Alert severity="warning" sx={{ mt: 1 }}>
          {denied}
        </Alert>
      )}
    </Form.ElementWrapper>
  );
}

/**
 * Create or edit a budget, one step at a time, as the console's other wizards do (the
 * evaluation Monitor wizard): a page with a back link, Previous and Next under the
 * content.
 */
export function BudgetWizard({
  orgName,
  budgetName,
  backHref,
  backLabel,
  onSaved,
}: BudgetWizardProps) {
  const navigate = useNavigate();
  const editing = !!budgetName;
  const existing = useGetBudget({ orgName, budgetName });
  // A budget created on a gateway: only its display name, description and warnings change here.
  const managed = editing && !!existing.data?.status?.managed;
  const budgets = useListAllBudgets({ orgName });
  const providers = useListAllLLMProviders({ orgName });
  const projects = useListAllProjects({ orgName });
  const orgAgents = useListOrgAgents({ orgName });
  const destinations = useListEventDestinations(orgName);
  const create = useCreateBudget();
  const update = useUpdateBudget();

  // "Advanced create" on an entity's page opens this form with the entity filled in.
  // Those values are where the form starts, not changes, so they don't make it dirty.
  // A quick form's "Advanced create" also passes what was typed there (a draft): the form
  // starts from it, and it counts as changes, as it is not saved yet.
  const [searchParams] = useSearchParams();
  const location = useLocation();
  const [start] = useState(() =>
    editing ? EMPTY_FORM : formFor(startFromQuery(searchParams)),
  );
  const [draft] = useState(
    () =>
      (!editing &&
        (location.state as { draft?: BudgetFormState } | null)?.draft) ||
      undefined,
  );
  const [form, setFormState] = useState<BudgetFormState>(draft ?? start);
  // Edits made after Create or Save is pressed are not in the request, and would be lost when
  // it succeeds: the form takes none until the request fails.
  const savingRef = useRef(false);
  const setForm: typeof setFormState = (change) => {
    if (!savingRef.current) setFormState(change);
  };
  // Text typed into the Labels or Warn at box and refused stays there with its reason; nothing
  // goes on without it, as with a refused expression.
  const [labelsDraft, setLabelsDraftState] = useState(NO_DRAFT);
  const [thresholdsDraft, setThresholdsDraftState] = useState(NO_DRAFT);
  // Like the form, the boxes take no text once Create or Save is pressed.
  const setLabelsDraft = (d: ChipDraft) => {
    if (!savingRef.current) setLabelsDraftState(d);
  };
  const setThresholdsDraft = (d: ChipDraft) => {
    if (!savingRef.current) setThresholdsDraftState(d);
  };
  // Handles the server refused as taken, left out of the next try even while the list is stale.
  const [refusedHandles, setRefusedHandles] = useState<string[]>([]);
  const [initial, setInitial] = useState<BudgetFormState>(start);
  // Text typed into an expression box and not yet entered is a change too.
  const [hasDrafts, setHasDrafts] = useState(false);
  // A refetch (the window gaining focus, spend moving, another person's change) replaces the
  // form only while nothing in it has been changed here.
  useEffect(() => {
    if (!existing.data) return;
    const loaded = formFromBudget(existing.data);
    if (!hasDrafts && JSON.stringify(form) === JSON.stringify(initial)) {
      setForm(loaded);
      setInitial(loaded);
    } else if (existing.data.status?.managed) {
      // Each read shows a gateway budget's other fields, the gateway's; the edits made here stay.
      setForm((f) => withEditableFields(loaded, f));
      setInitial((i) => withEditableFields(loaded, i));
    }
    // Fresh data only: typing must not run this again.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [existing.data]);

  // API keys of the providers the budget covers: the one filtered on, or all of them.
  const providerFilter = (
    form.filters.find((f) => f.type === "llmProvider")?.values ?? []
  ).filter((v) => v !== ANY);
  const scopedProviders = (providers.data?.providers ?? []).filter(
    (p) => !providerFilter.length || providerFilter.includes(p.id),
  );
  const providerKeys = useListLLMProvidersAPIKeys(
    orgName,
    scopedProviders.map((p) => p.uuid),
  );

  // The pages: an edit can open any of them; a new budget goes forward with Next.
  const [step, setStep] = useState(0);
  // Pages whose errors are shown: those Next or Save has checked.
  const [checked, setChecked] = useState<Set<number>>(new Set());

  // Text left in a chip box, refused or not, is unsaved input too.
  const isDirty =
    hasDrafts ||
    labelsDraft.text !== "" ||
    thresholdsDraft.text !== "" ||
    JSON.stringify(form) !== JSON.stringify(initial);
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);
  // A check that failed brings the first field in error into view and focuses it.
  const [failedChecks, setFailedChecks] = useState(0);
  useEffect(() => {
    if (!failedChecks) return;
    const first = document.querySelector<HTMLElement>('[aria-invalid="true"]');
    first?.scrollIntoView({ behavior: "smooth", block: "center" });
    first?.focus({ preventScroll: true });
  }, [failedChecks, step]);
  // A failed save's message sits next to the field the server named, until the next change.
  const [serverErrors, setServerErrors] = useState<BudgetFormErrors>({});
  // A gateway budget read again after a refused Save: no Save until it is back.
  const [reloading, setReloading] = useState(false);
  // Another budget with this name is a notice under the field, not a reason to stop.
  const duplicateName = duplicateNameWarning(
    form.displayName,
    budgets.data?.budgets ?? [],
    budgetName,
  );
  // A gateway budget is checked only on the fields edited here: the rest are sent as read.
  const errorsFor = (f: BudgetFormState): BudgetFormErrors =>
    managed ? editableFieldErrors(validateBudgetForm(f)) : validateBudgetForm(f);
  const allErrors = errorsFor(form);
  const errors: BudgetFormErrors = {
    ...Object.fromEntries(
      Object.entries(allErrors).filter(([k]) => checked.has(stepOfField(k))),
    ),
    ...serverErrors,
  };
  // Alerts and exemptions start folded when creating, open if they already hold a value
  // (a draft from the quick form), and open by themselves when they have an error.
  const [extrasOpen, setExtrasOpen] = useState(
    form.exemptions.length > 0 ||
      form.thresholds.length > 0 ||
      form.channels.length > 0,
  );
  const extrasExpanded =
    extrasOpen ||
    Object.keys(errors).some(
      (k) =>
        k.startsWith("exemptions") || k === "thresholds" || k === "channels",
    );
  const patch = (changes: Partial<BudgetFormState>) => {
    setServerErrors({});
    setForm((f) => ({ ...f, ...changes }));
  };
  const set = <K extends keyof BudgetFormState>(
    key: K,
    value: BudgetFormState[K],
  ) => patch({ [key]: value } as Partial<BudgetFormState>);
  // Changing what the filters count clears the exemptions; a row that counts the same traffic
  // (all LLM providers, or nothing entered yet) keeps them.
  // The limit is split by one of the filters; it goes back to one shared limit when
  // that filter is removed or picks one value.
  const setFilters = (filters: FilterRow[]) => {
    const keepsSplit =
      !!form.splitBy && splitChoices(filters).includes(form.splitBy);
    const sameScope =
      (keepsSplit || !form.splitBy) &&
      JSON.stringify(filtersFor(filters)) ===
        JSON.stringify(filtersFor(form.filters));
    patch({
      filters,
      ...(sameScope ? {} : { exemptions: [] }),
      ...(keepsSplit ? {} : { splitBy: "", splitExpression: "" }),
    });
  };
  const setSplit = (splitBy: ScopeKind | "") =>
    patch({
      splitBy,
      splitExpression: splitBy ? identityExpression(splitBy) : "",
      exemptions: [],
    });

  const providerOptions: Option[] = (providers.data?.providers ?? []).map(
    (p) => ({ value: p.id, label: p.name }),
  );
  // API keys by the name gateways see, shown as "Mock OpenAI / team-alpha-key"
  // (owner first, as agents are shown "Project / Agent"). A budget counts a key by its
  // name, so providers whose keys share a name share one option.
  const keysByName = new Map<string, { owners: string[]; shown: string }>();
  for (const { providerId, key } of providerKeys.keys) {
    const known = keysByName.get(key.name) ?? {
      owners: [],
      shown: key.displayName || key.name,
    };
    known.owners.push(
      scopedProviders.find((p) => p.uuid === providerId)?.name ??
        "LLM provider",
    );
    keysByName.set(key.name, known);
  }
  const apiKeyOptions: Option[] = [...keysByName].map(
    ([value, { owners, shown }]) => ({
      value,
      label: `${owners.join(", ")} / ${shown}`,
    }),
  );
  const apiKeyList: ListState = {
    noun: "API keys",
    loading: providerKeys.isLoading,
    failed: providerKeys.failed,
    retry: providerKeys.retry,
  };
  const projectOptions: Option[] = (projects.data?.list ?? []).map((p) => ({
    value: p.metadata.name,
    label: p.spec.displayName || p.metadata.name,
  }));
  // Agents keyed project/agent: names are unique only within a project.
  const agentOptions: Option[] = (orgAgents.data?.agents ?? []).map((a) => ({
    value: `${a.projectName}/${a.name}`,
    label: `${a.projectDisplayName || a.projectName} / ${a.displayName || a.name}`,
  }));
  const channelOptions: ChannelOption[] = (
    destinations.data?.destinations ?? []
  ).map((d) => ({ handle: d.handle, name: d.name }));
  const providerList: ListState = {
    noun: "LLM providers",
    loading: providers.isLoading,
    failed: !!providers.error,
    retry: () => void providers.refetch(),
  };
  const projectList: ListState = {
    noun: "projects",
    loading: projects.isLoading,
    failed: !!projects.error,
    retry: () => void projects.refetch(),
  };
  const agentList: ListState = {
    noun: "agents",
    loading: orgAgents.isLoading,
    failed: !!orgAgents.error,
    retry: () => void orgAgents.refetch(),
  };
  const channelList: ListState = {
    noun: "notification channels",
    loading: destinations.isLoading,
    failed: !!destinations.error,
    retry: () => void destinations.refetch(),
  };
  const allowedExemptionKinds = exemptionKinds();
  const taken = useMemo(
    () => [
      ...(budgets.data?.budgets ?? []).map((b) => b.metadata.name),
      ...refusedHandles,
    ],
    [budgets.data, refusedHandles],
  );
  const handle = handleFor(form.displayName, taken);
  // A new budget's handle follows its name until the user types one.
  const [handleUnlocked, setHandleUnlocked] = useState(false);
  const handleEditable =
    !editing && (handleUnlocked || form.handle !== undefined);

  const updateFilter = (i: number, change: Partial<FilterRow>) =>
    setFilters(form.filters.map((f, j) => (j === i ? { ...f, ...change } : f)));
  // A type another filter already has: each type has one row, except custom attributes.
  const filterTypeTaken = (i: number, k: ScopeKind) =>
    k !== "attribute" && form.filters.some((f, j) => j !== i && f.type === k);
  // The type a new filter starts with: the first one still free.
  const firstFreeKind = FILTER_KINDS.find((k) => !filterTypeTaken(-1, k));
  const updateExemption = (i: number, change: Partial<ExemptionRow>) =>
    set(
      "exemptions",
      form.exemptions.map((e, j) => (j === i ? { ...e, ...change } : e)),
    );
  // Each exemption type has one row, holding all its values or expressions.
  const exemptionTypeTaken = (i: number, k: ExemptionRow["type"]) =>
    form.exemptions.some((e, j) => j !== i && e.type === k);
  const addableExemptionKinds = allowedExemptionKinds.filter(
    (k) => !exemptionTypeTaken(-1, k),
  );
  const [exemptionMenu, setExemptionMenu] = useState<HTMLElement | null>(null);
  // "All LLM providers", "All projects", ...: the type without one value, first in the
  // list.
  const anyOption = (kind: ScopeKind): Option[] =>
    isCelKind(kind)
      ? []
      : [
          {
            value: ANY,
            label: allOfKind(KIND_LABEL[kind]),
          },
        ];
  // Text typed into an expression box and not yet entered, by box. Next and Save add it
  // before they check the form, so it is never lost.
  const drafts = useRef(new Map<string, string>());
  // An identity for each filter and exemption row, as React key and in the key of its typed
  // text, so removing a row neither clears nor hands on the text of the others.
  const rowIds = useRef({ f: [] as string[], e: [] as string[] });
  const lastRowId = useRef(0);
  const idsFor = (kind: "f" | "e", count: number) => {
    const ids = rowIds.current[kind];
    while (ids.length < count) ids.push(`r${++lastRowId.current}`);
    ids.length = count;
    return ids;
  };
  const [flushes, setFlushes] = useState(0);
  const setDraftText = useCallback((key: string, text: string) => {
    if (text) drafts.current.set(key, text);
    else drafts.current.delete(key);
    setHasDrafts(drafts.current.size > 0);
  }, []);
  const commitDrafts = (): BudgetFormState | null => {
    let refused = false;
    const fold = <R extends { type: ScopeKind; values: string[] }>(
      rows: R[],
      prefix: "f" | "e",
    ) => {
      const ids = idsFor(prefix, rows.length);
      return rows.map((r, i) => {
        const text = drafts.current.get(`${prefix}${ids[i]}`);
        if (!text || !isCelKind(r.type)) return r;
        const added = addExpressions(r.values, text, prefix === "f");
        if (added.error) refused = true;
        return added.error ? r : { ...r, values: added.values };
      });
    };
    const filters = fold(form.filters, "f");
    const exemptions = fold(form.exemptions, "e");
    const changed =
      JSON.stringify([filters, exemptions]) !==
      JSON.stringify([form.filters, form.exemptions]);
    if (drafts.current.size === 0) return form;
    // A refused expression stays in its box with the reason; nothing goes on without it.
    if (refused) {
      setFailedChecks((n) => n + 1);
      return null;
    }
    drafts.current.clear();
    setHasDrafts(false);
    setFlushes((n) => n + 1);
    if (!changed) return form;
    setForm((f) => ({ ...f, filters, exemptions }));
    return { ...form, filters, exemptions };
  };

  const check = (pages: number[], f: BudgetFormState = form) => {
    setChecked((c) => new Set([...c, ...pages]));
    const found = errorsFor(f);
    const errorsOnPage = (n: number) =>
      Object.keys(found).filter((k) => stepOfField(k) === n);
    const failing = pages.filter((n) => errorsOnPage(n).length > 0);
    if (failing.length) {
      setStep(failing[0]);
      setFailedChecks((n) => n + 1);
    }
    return failing.length === 0;
  };
  const goTo = (n: number) => {
    setStep(n);
    window.scrollTo({ top: 0, behavior: "smooth" });
  };
  const blockedByDraft = () => {
    const field = labelsDraft.error
      ? "labels"
      : thresholdsDraft.error
        ? "thresholds"
        : "";
    if (!field) return false;
    setStep(stepOfField(field));
    setFailedChecks((n) => n + 1);
    return true;
  };
  const next = () => {
    if (blockedByDraft()) return;
    const current = commitDrafts();
    if (current && check([step], current)) goTo(step + 1);
  };
  // Typed expressions leave with their step: add them first, and stay while one is refused.
  const previous = () => {
    if (commitDrafts()) goTo(step - 1);
  };

  const onSaveError = (err: unknown, sent: BudgetFormState, name: string) => {
    savingRef.current = false;
    // A gateway changed the budget since it was read: read it again, so the next
    // Save sends the gateway's fields as they are now.
    if (managed && isGatewayFieldRefusal(err)) {
      setReloading(true);
      void existing.refetch().then((result) => {
        setReloading(false);
        setServerErrors({
          form: result.isError
            ? "This budget changed on its gateway since you opened it, and reading it again failed. Reload the page, then save again."
            : "This budget changed on its gateway since you opened it. It has been reloaded; save again.",
        });
        setFailedChecks((n) => n + 1);
      });
      return;
    }
    const { field, message } = serverFieldError(
      err,
      existing.data
        ? storedFilterRows(existing.data)
        : sentFilterRows(sent.filters),
      sentExemptionRows(sent.exemptions),
    );
    setServerErrors({ [isBudgetNameTaken(err) ? "handle" : field]: message });
    // A name taken since the list was read: read it again, so the next try gets a free handle.
    if (isBudgetNameTaken(err)) {
      void budgets.refetch();
      setRefusedHandles((h) => [...h, name]);
    }
    setStep(stepOfField(field));
    setFailedChecks((n) => n + 1);
  };

  const save = () => {
    if (blockedByDraft()) return;
    const current = commitDrafts();
    if (
      !current ||
      !check(
        STEPS.map((_, i) => i),
        current,
      )
    )
      return;
    const body = budgetFromForm(current, {
      name: current.handle || handle,
      existing: existing.data,
    });
    const done = (name: string) => allowNavigation(() => onSaved(name));
    savingRef.current = true;
    if (editing) {
      update.mutate(
        { params: { orgName, budgetName }, body },
        {
          onSuccess: () => done(body.metadata.name),
          onError: (err) => onSaveError(err, current, body.metadata.name),
        },
      );
    } else {
      create.mutate(
        { params: { orgName }, body },
        {
          onSuccess: (b) => done(b.metadata.name),
          onError: (err) => onSaveError(err, current, body.metadata.name),
        },
      );
    }
  };

  // The add-condition menu's anchor.

  const title = editing
    ? `Edit ${initial.displayName || budgetName}`
    : "Create budget";
  const saving = create.isPending || update.isPending || reloading;
  // The page, as the console's other wizards: a back link, the step in the description.
  const shell = (body: ReactNode, actions?: ReactNode) => (
    <FitPageHeader>
      <PageLayout
        title={title}
        description={
          actions && !editing
            ? `Step ${step + 1} of ${STEPS.length} · ${STEPS[step].label}`
            : undefined
        }
        disableIcon
        backHref={backHref}
        backLabel={backLabel}
      >
        <Stack spacing={3} sx={{ maxWidth: 960 }}>
          {body}
          {actions}
        </Stack>
      </PageLayout>
    </FitPageHeader>
  );
  // A failed refresh keeps the form that is open; a budget that is gone does not.
  if (
    editing &&
    existing.error &&
    (!existing.data || isBudgetNotFound(existing.error))
  ) {
    const notFound = isBudgetNotFound(existing.error);
    return shell(
      notFound ? (
        <StateNotice
          icon={SearchX}
          title={`There is no budget named ${budgetName}`}
          description="It may have been deleted, or the link is wrong."
        />
      ) : (
        <StateNotice
          icon={ServerCrash}
          tone="error"
          title="Couldn't load the budget"
          description="The server didn't answer. Try again in a moment."
          actions={
            <Button variant="outlined" onClick={() => void existing.refetch()}>
              Retry
            </Button>
          }
        />
      ),
    );
  }
  if (editing && existing.isLoading) {
    return shell(<LoadingBox label="Loading budget" height={320} />);
  }

  // One row per filter: its type, then the one it matches (or a CEL expression).
  const filterIds = idsFor("f", form.filters.length);
  const exemptionIds = idsFor("e", form.exemptions.length);
  const filterRows = form.filters.map((f, i) => (
    <Stack
      key={`${filterIds[i]}-${flushes}`}
      direction={{ xs: "column", md: "row" }}
      spacing={1.5}
      alignItems={{ md: "flex-start" }}
    >
      <Box sx={{ width: { md: 220 }, flexShrink: 0 }}>
        <TextInput
          select
          size="small"
          fullWidth
          value={f.type}
          disabled={editing}
          aria-label={`Filter ${i + 1} type`}
          sx={TOOLBAR_FIELD_SX}
          onChange={(ev) =>
            setFilters(
              form.filters.map((x, j) =>
                j === i ? newFilter(ev.target.value as ScopeKind) : x,
              ),
            )
          }
        >
          {FILTER_KINDS.map((k) => (
            <MenuItem
              key={k}
              value={k}
              disabled={k !== f.type && filterTypeTaken(i, k)}
            >
              {KIND_LABEL[k]}
            </MenuItem>
          ))}
        </TextInput>
      </Box>
      <Box sx={{ flex: 1, minWidth: 0 }}>
        {isCelKind(f.type) ? (
          <ExpressionChips
            connector="OR"
            values={f.values}
            onChange={(values) => updateFilter(i, { values })}
            placeholder={expressionPlaceholder(f.type)}
            helper="Type a CEL expression and press Enter to add it. Add more; a request counts if it matches any."
            error={errors[`filters.${i}`]}
            disabled={editing}
            draftKey={`f${filterIds[i]}`}
            label={`Filter ${i + 1} expressions`}
            onDraft={setDraftText}
          />
        ) : (
          <MultiValuePicker
            connector
            label={`Filter ${i + 1} values`}
            kind={f.type}
            values={f.values}
            onChange={(values) => updateFilter(i, { values })}
            options={[
              ...anyOption(f.type),
              ...(f.type === "llmProvider"
                ? providerOptions
                : f.type === "agent"
                  ? agentOptions
                  : f.type === "apiKey"
                    ? apiKeyOptions
                    : projectOptions),
            ]}
            list={
              f.type === "llmProvider"
                ? providerList
                : f.type === "agent"
                  ? agentList
                  : f.type === "apiKey"
                    ? apiKeyList
                    : projectList
            }
            disabled={editing}
            error={errors[`filters.${i}`]}
          />
        )}
      </Box>
      {!editing && (
        <IconButton
          aria-label={`Remove filter ${i + 1}`}
          onClick={() => {
            // A form being saved takes no edit, so the ids stay with their rows.
            if (savingRef.current) return;
            // The row's id goes with it, so its typed text does not pass to the next row.
            rowIds.current.f.splice(i, 1);
            setFilters(form.filters.filter((_, j) => j !== i));
          }}
          sx={{ alignSelf: { xs: "flex-end", md: "flex-start" } }}
        >
          <X size={16} />
        </IconButton>
      )}
    </Stack>
  ));

  const fieldWidth = {};

  const details = (
    <Section title="General details">
      <Stack spacing={3} sx={fieldWidth}>
        {/* Name and its handle on one line. */}
        <Stack
          direction={{ xs: "column", md: "row" }}
          spacing={2}
          alignItems={{ md: "flex-start" }}
        >
          <Box sx={{ flex: 1 }}>
            <TextInput
              label="Name"
              size="small"
              fullWidth
              value={form.displayName}
              onChange={(e) => set("displayName", e.target.value)}
              placeholder="e.g. Payments on OpenAI"
              error={!!errors.displayName}
              helperText={errors.displayName ?? duplicateName}
              sx={
                !errors.displayName && duplicateName
                  ? { "& .MuiFormHelperText-root": { color: "warning.main" } }
                  : undefined
              }
              maxLength={INPUT_LIMITS.NAME}
              hideCharacterCount
            />
          </Box>
          <Box sx={{ flex: 1 }}>
            <TextInput
              label={editing ? "Handle" : "Handle (Optional)"}
              size="small"
              fullWidth
              value={
                editing
                  ? budgetName
                  : (form.handle ?? (form.displayName.trim() ? handle : ""))
              }
              onChange={(e) =>
                set(
                  "handle",
                  e.target.value.toLowerCase().replace(/[^a-z0-9-]/g, "-"),
                )
              }
              placeholder="e.g. payments-on-openai"
              error={!!errors.handle}
              helperText={
                errors.handle ??
                (editing
                  ? "Cannot be changed."
                  : "Generated from the name. Cannot be changed later.")
              }
              maxLength={MAX_HANDLE_LENGTH}
              hideCharacterCount
              disabled={editing}
              slotProps={{
                htmlInput: { readOnly: !editing && !handleEditable },
                input: {
                  endAdornment: !editing && !handleEditable && (
                    <InputAdornment position="end">
                      <IconButton
                        size="small"
                        aria-label="Edit handle"
                        onClick={() => setHandleUnlocked(true)}
                      >
                        <Edit size={16} />
                      </IconButton>
                    </InputAdornment>
                  ),
                },
              }}
            />
          </Box>
        </Stack>
        <TextInput
          label="Description (optional)"
          fullWidth
          multiline
          minRows={3}
          value={form.description}
          onChange={(e) =>
            set("description", limitCharacters(e.target.value, MAX_DESCRIPTION))
          }
          placeholder="e.g. Payments team's OpenAI spend"
          error={!!errors.description}
          helperText={errors.description}
        />
        <Labels
          value={form.labels}
          onChange={(labels) => set("labels", labels)}
          error={errors.labels}
          draft={labelsDraft}
          onDraft={setLabelsDraft}
          disabled={managed}
        />
      </Stack>
    </Section>
  );

  const appliesTo = (
    <Section
      title="Applies to"
      description="What this budget counts."
      locked={editing}
    >
      {errors.filters && (
        <Alert severity="error" sx={{ mb: 2 }}>
          {errors.filters}
        </Alert>
      )}
      <Stack spacing={1.5}>
        {filterRows.length ? (
          filterRows.map((row, i) => (
            <Box key={filterIds[i]}>
              {i > 0 && (
                <Box sx={{ mb: 1.5 }}>
                  <Connector word="AND" />
                </Box>
              )}
              {row}
            </Box>
          ))
        ) : (
          <Typography variant="body2" color="text.secondary">
            All LLM usage in the organization.
          </Typography>
        )}
      </Stack>
      {!editing && (
        <Box sx={{ mt: 2 }}>
          <AddChip
            label="Add filter"
            disabled={!firstFreeKind}
            onClick={() =>
              firstFreeKind &&
              setFilters([...form.filters, newFilter(firstFreeKind)])
            }
          />
        </Box>
      )}
    </Section>
  );

  const exemptions = (
    <Section
      title="Exemptions"
      description="Traffic this budget skips."
      optional={editing}
      nested={!editing}
    >
      {errors.exemptions && (
        <Alert severity="error" sx={{ mb: 2 }}>
          {errors.exemptions}
        </Alert>
      )}
      <Stack spacing={1.5}>
        {/* One line per exemption, as the Applies to filters: type, value, remove. */}
        {form.exemptions.map((e, i) => (
          <Stack
            key={`${exemptionIds[i]}-${flushes}`}
            direction={{ xs: "column", md: "row" }}
            spacing={1.5}
            alignItems={{ md: "flex-start" }}
          >
            <Box sx={{ width: { md: 220 }, flexShrink: 0 }}>
              <TextInput
                select
                size="small"
                fullWidth
                value={e.type}
                aria-label={`Exemption ${i + 1} type`}
                disabled={managed}
                sx={TOOLBAR_FIELD_SX}
                onChange={(ev) =>
                  updateExemption(
                    i,
                    newExemption(ev.target.value as ExemptionRow["type"]),
                  )
                }
              >
                {[
                  ...new Set([
                    e.type,
                    ...allowedExemptionKinds.filter(
                      (k) => !exemptionTypeTaken(i, k),
                    ),
                  ]),
                ].map((k) => (
                  <MenuItem key={k} value={k}>
                    {KIND_LABEL[k]}
                  </MenuItem>
                ))}
              </TextInput>
            </Box>
            <Box sx={{ flex: 1, minWidth: 0 }}>
              {isCelKind(e.type) ? (
                <ExpressionChips
                  values={e.values}
                  onChange={(values) => updateExemption(i, { values })}
                  placeholder={expressionPlaceholder(e.type)}
                  helper="Type a CEL expression and press Enter to add it. Add more; a request is skipped if it matches any."
                  error={errors[`exemptions.${i}`]}
                  draftKey={`e${exemptionIds[i]}`}
                  separate
                  label={`Exemption ${i + 1} expressions`}
                  disabled={managed}
                  onDraft={setDraftText}
                />
              ) : (
                <MultiValuePicker
                  label={`Exemption ${i + 1} values`}
                  kind={e.type}
                  values={e.values}
                  onChange={(values) => updateExemption(i, { values })}
                  options={
                    e.type === "llmProvider"
                      ? providerOptions
                      : e.type === "agent"
                        ? agentOptions
                        : e.type === "apiKey"
                          ? apiKeyOptions
                          : projectOptions
                  }
                  list={
                    e.type === "llmProvider"
                      ? providerList
                      : e.type === "agent"
                        ? agentList
                        : e.type === "apiKey"
                          ? apiKeyList
                          : projectList
                  }
                  error={errors[`exemptions.${i}`]}
                  disabled={managed}
                />
              )}
            </Box>
            <IconButton
              aria-label={`Remove exemption ${i + 1}`}
              disabled={managed}
              onClick={() => {
                if (savingRef.current) return;
                rowIds.current.e.splice(i, 1);
                set(
                  "exemptions",
                  form.exemptions.filter((_, j) => j !== i),
                );
              }}
              sx={{ alignSelf: { xs: "flex-end", md: "flex-start" } }}
            >
              <X size={16} />
            </IconButton>
          </Stack>
        ))}
        <Box>
          <AddChip
            label="Add exemption"
            disabled={managed || !addableExemptionKinds.length}
            onClick={(ev) => setExemptionMenu(ev.currentTarget)}
          />
          <Menu
            anchorEl={exemptionMenu}
            open={!!exemptionMenu}
            onClose={() => setExemptionMenu(null)}
          >
            {addableExemptionKinds.map((k) => (
              <MenuItem
                key={k}
                onClick={() => {
                  setExemptionMenu(null);
                  set("exemptions", [...form.exemptions, newExemption(k)]);
                }}
              >
                {KIND_LABEL[k]}
              </MenuItem>
            ))}
          </Menu>
        </Box>
      </Stack>
    </Section>
  );

  // The split's own error; Team, User and custom attribute show theirs on the expression.
  const splitPickError =
    form.splitBy && !isCelKind(form.splitBy) ? errors.splitBy : undefined;
  const spendingLimit = (
    <Section title="Limit" description="How the amount is shared.">
      <Stack spacing={3} sx={fieldWidth}>
        {/* The split and, for Team, User or a custom attribute, its expression on one line. */}
        <Stack
          direction={{ xs: "column", md: "row" }}
          spacing={2}
          alignItems={{ md: "flex-start" }}
        >
          <Box sx={{ flex: 1, minWidth: 0 }}>
            <TextInput
              label="Separate limit per"
              select
              size="small"
              fullWidth
              sx={FORM_SELECT_SX}
              value={form.splitBy || "none"}
              disabled={editing}
              onChange={(e) =>
                setSplit(
                  e.target.value === "none"
                    ? ""
                    : (e.target.value as ScopeKind),
                )
              }
              error={!!splitPickError}
              helperText={
                splitPickError ||
                (form.splitBy
                  ? `Each ${inSentence(KIND_LABEL[form.splitBy])} gets its own ${Number(form.amount) > 0 ? `$${Number(form.amount).toFixed(2)} ` : ""}limit.`
                  : "All matching usage shares one limit.")
              }
            >
              <MenuItem value="none">None (one shared limit)</MenuItem>
              {splitChoices(form.filters).map((k) => (
                <MenuItem key={k} value={k}>
                  {KIND_LABEL[k]}
                </MenuItem>
              ))}
            </TextInput>
          </Box>
          {form.splitBy && isCelKind(form.splitBy) && (
            <Box sx={{ flex: 1, minWidth: 0 }}>
              <TextInput
                label="Identity expression"
                size="small"
                fullWidth
                value={form.splitExpression}
                disabled={editing}
                onChange={(e) => set("splitExpression", e.target.value)}
                placeholder='e.g. request.Headers["x-cost-center"]'
                error={!!errors.splitBy}
                helperText={
                  errors.splitBy ??
                  `CEL value that identifies each ${inSentence(KIND_LABEL[form.splitBy])}.`
                }
                maxLength={MAX_EXPRESSION_LENGTH}
                hideCharacterCount
                sx={{ "& input": { fontFamily: "monospace" } }}
              />
            </Box>
          )}
        </Stack>
        {/* Amount and its reset period on one line. */}
        <Stack
          direction={{ xs: "column", md: "row" }}
          spacing={2}
          alignItems={{ md: "flex-start" }}
        >
          <Box sx={{ flex: 1 }}>
            <TextInput
              label="Amount"
              size="small"
              fullWidth
              value={form.amount}
              disabled={managed}
              onChange={(e) => set("amount", e.target.value)}
              placeholder="e.g. 1000"
              error={!!errors.amount}
              helperText={errors.amount}
              inputMode="decimal"
              slotProps={{
                input: {
                  startAdornment: (
                    <InputAdornment position="start">$</InputAdornment>
                  ),
                  endAdornment: (
                    <InputAdornment position="end">USD</InputAdornment>
                  ),
                },
              }}
            />
          </Box>
          <Box sx={{ flex: 1 }}>
            <Form.ElementWrapper label="Reset period" name="Reset period">
              <Segmented
                label="Reset period"
                value={form.period}
                disabled={editing}
                onChange={(v) => set("period", v)}
                options={(["day", "week", "month"] as const).map((p) => ({
                  value: p,
                  label: PERIOD_LABELS[p],
                }))}
              />
              <Typography
                variant="caption"
                color="text.secondary"
                component="div"
                data-testid="period-reset"
                sx={{ mt: 1 }}
              >
                {PERIOD_RESETS[form.period]}
                {editing && " Fixed once created."}
              </Typography>
            </Form.ElementWrapper>
          </Box>
        </Stack>
        <ChoiceField
          label="Enforcement"
          value={form.action}
          disabled={managed}
          onChange={(v) => set("action", v)}
          options={[
            {
              value: "block",
              label: "Block requests",
              description: "Requests are refused at the limit.",
            },
            {
              value: "allow",
              label: "Allow requests",
              description: "Only warns.",
            },
          ]}
        />
        {form.action === "block" && (
          <TextInput
            label="Block at"
            size="small"
            fullWidth
            value={form.blockAt}
            disabled={managed}
            onChange={(e) => set("blockAt", e.target.value)}
            placeholder="e.g. 100"
            error={!!errors.blockAt}
            helperText={
              errors.blockAt ?? "Refuse requests at this % of the amount."
            }
            inputMode="numeric"
            slotProps={{
              input: {
                endAdornment: <InputAdornment position="end">%</InputAdornment>,
              },
            }}
          />
        )}
      </Stack>
    </Section>
  );

  const alerts = (
    <Section
      title="Alerts"
      description="Notify at these % of the limit."
      optional={editing}
      nested={!editing}
    >
      <Stack spacing={2} sx={fieldWidth}>
        <Thresholds
          value={form.thresholds}
          onChange={(v) => set("thresholds", v)}
          error={errors.thresholds}
          draft={thresholdsDraft}
          onDraft={setThresholdsDraft}
        />
        <Channels
          value={form.channels}
          onChange={(v) => set("channels", v)}
          options={channelOptions}
          list={channelList}
          error={errors.channels}
        />
      </Stack>
    </Section>
  );

  // Details (with labels), then what the budget covers and its limit, then the optional
  // alerts and exemptions, folded together until opened when creating.
  const pages = [
    details,
    <Stack key="scope" spacing={4} divider={<Divider flexItem />}>
      {appliesTo}
      {spendingLimit}
      {editing ? (
        <Stack spacing={4} divider={<Divider flexItem />}>
          {alerts}
          {exemptions}
        </Stack>
      ) : (
        <FoldedSection
          title="Alerts and exemptions"
          expanded={extrasExpanded}
          onToggle={() => setExtrasOpen((o) => !o)}
        >
          {alerts}
          {exemptions}
        </FoldedSection>
      )}
    </Stack>,
  ];
  const last = step === STEPS.length - 1;

  // Edit shows every section on one page; create walks through them one step at a time.
  return shell(
    <Stack spacing={editing ? 5 : 3}>
      {managed && (
        <Alert severity="info">
          Managed by the gateway. Only the display name, description and
          warnings can be changed here; change the rest on the gateway.
        </Alert>
      )}
      {editing
        ? pages.map((page, i) => <Box key={i}>{page}</Box>)
        : pages[step]}
      {errors.form && <Alert severity="error">{errors.form}</Alert>}
    </Stack>,
    editing ? (
      <Stack direction="row" gap={2}>
        <Button
          variant="contained"
          color="primary"
          onClick={save}
          disabled={saving}
          startIcon={saving ? <CircularProgress size={16} color="inherit" /> : undefined}
        >
          Save changes
        </Button>
        <Button
          variant="outlined"
          color="primary"
          onClick={() => allowNavigation(() => navigate(backHref))}
          disabled={saving}
        >
          Cancel
        </Button>
      </Stack>
    ) : (
      <Stack direction="row" gap={2}>
        {step > 0 && (
          <Button
            variant="outlined"
            color="primary"
            startIcon={<ArrowLeft size={20} />}
            onClick={previous}
            disabled={saving}
          >
            Previous
          </Button>
        )}
        {!last && (
          <Button
            variant="contained"
            color="primary"
            endIcon={<ArrowRight size={20} />}
            onClick={next}
            disabled={saving}
          >
            Next
          </Button>
        )}
        {last && (
          <Button
            variant="contained"
            color="primary"
            onClick={save}
            disabled={saving}
            startIcon={saving ? <CircularProgress size={16} color="inherit" /> : undefined}
          >
            Create budget
          </Button>
        )}
      </Stack>
    ),
  );
}
