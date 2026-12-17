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

import { useMemo, useRef, useState } from "react";
import {
  Alert,
  Box,
  Button,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Divider,
  Form,
  IconButton,
  InputAdornment,
  Link,
  MenuItem,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { ExternalLink, X } from "@wso2/oxygen-ui-icons-react";
import { Link as RouterLink, useLocation, useNavigate } from "react-router-dom";
import { useUnsavedChangesGuard } from "@agent-management-platform/shared-component";
import {
  useCreateBudget,
  useListAllBudgets,
  useListEventDestinations,
} from "@agent-management-platform/api-client";
import { returnToState, TextInput } from "@agent-management-platform/views";
import { INPUT_LIMITS } from "@agent-management-platform/types";
import {
  budgetFromForm,
  duplicateNameWarning,
  formFor,
  handleFor,
  isBudgetNameTaken,
  serverFieldError,
  startQuery,
  validateBudgetForm,
  type BudgetFormState,
  type BudgetStart,
} from "../AICostManagement/budgetForm";
import {
  Channels,
  NO_DRAFT,
  type ChannelOption,
  type ChipDraft,
  Segmented,
  Thresholds,
} from "../AICostManagement/subComponents/BudgetForm";
import { PERIOD_LABELS } from "../AICostManagement/subComponents/budgetLabels";
import { FORM_SELECT_SX } from "../AICostManagement/controlSizes";

export interface QuickBudgetDialogProps {
  onClose: () => void;
  orgName: string;
  /** What the budget is for, filled in and fixed. */
  start: BudgetStart;
  /** "Project", "Agent" or "LLM provider", and the entity's name as shown. */
  kind: string;
  label: string;
  /** The full create page, which "Advanced create" opens with the same start. */
  createHref: string;
  /** A budget's detail page, opened after it is created. */
  viewHref: (budgetName: string) => string;
}

/**
 * The quick form for a budget started from a project, agent or LLM provider page: name,
 * amount, period, action and warnings, with the entity filled in. "Advanced create"
 * opens the full form with the same entity.
 */
export function QuickBudgetDialog({
  onClose,
  orgName,
  start,
  kind,
  label,
  createHref,
  viewHref,
}: QuickBudgetDialogProps) {
  const navigate = useNavigate();
  const location = useLocation();
  const budgets = useListAllBudgets({ orgName });
  const destinations = useListEventDestinations(orgName, true);
  const create = useCreateBudget();
  const [initialForm] = useState<BudgetFormState>(() => formFor(start));
  const [form, setFormState] = useState<BudgetFormState>(initialForm);
  // Edits made after Create is pressed are not in the request, and would be lost when it
  // succeeds: the form takes none until the request fails.
  const savingRef = useRef(false);
  const setForm: typeof setFormState = (change) => {
    if (!savingRef.current) setFormState(change);
  };
  // Text typed into the Warn at box and refused stays there with its reason; the form neither
  // creates the budget nor opens the full form without it.
  const [thresholdsDraft, setThresholdsDraftState] = useState(NO_DRAFT);
  // Like the form, the box takes no text once Create is pressed.
  const setThresholdsDraft = (d: ChipDraft) => {
    if (!savingRef.current) setThresholdsDraftState(d);
  };
  const refused = thresholdsDraft.error !== "";
  // Handles the server refused as taken, left out of the next try even while the list is stale.
  const [refusedHandles, setRefusedHandles] = useState<string[]>([]);
  const [submitted, setSubmitted] = useState(false);
  const [serverErrors, setServerErrors] = useState<Record<string, string>>({});
  const set = <K extends keyof BudgetFormState>(
    key: K,
    value: BudgetFormState[K],
  ) => {
    setServerErrors({});
    setForm((f) => ({ ...f, [key]: value }));
  };
  // Another budget with this name is a notice under the field, not a reason to stop.
  const duplicateName = duplicateNameWarning(
    form.displayName,
    budgets.data?.budgets ?? [],
  );
  const errors: Record<string, string | undefined> = {
    ...(submitted ? validateBudgetForm(form) : {}),
    ...serverErrors,
  };
  // Typed input is not thrown away by a stray click outside or Escape; Cancel and the
  // close button still close.
  // Text left in the Warn at box, refused or not, counts too.
  const dirty =
    thresholdsDraft.text !== "" ||
    JSON.stringify(form) !== JSON.stringify(initialForm);
  // Nor by leaving the page.
  const { allowNavigation } = useUnsavedChangesGuard(dirty);
  const closeUnlessDirty = (
    _: unknown,
    reason?: "backdropClick" | "escapeKeyDown",
  ) => {
    // While the budget is being created the dialog stays, to show how it went.
    if (create.isPending) return;
    if (dirty && (reason === "backdropClick" || reason === "escapeKeyDown"))
      return;
    onClose();
  };
  const taken = useMemo(
    () => [
      ...(budgets.data?.budgets ?? []).map((b) => b.metadata.name),
      ...refusedHandles,
    ],
    [budgets.data, refusedHandles],
  );
  const channelOptions: ChannelOption[] = (
    destinations.data?.destinations ?? []
  ).map((d) => ({ handle: d.handle, name: d.name }));

  const save = () => {
    setSubmitted(true);
    if (refused || Object.keys(validateBudgetForm(form)).length) return;
    const body = budgetFromForm(form, {
      name: handleFor(form.displayName, taken),
    });
    savingRef.current = true;
    create.mutate(
      { params: { orgName }, body },
      {
        onSuccess: (b) => {
          onClose();
          allowNavigation(() => navigate(viewHref(b.metadata.name)));
        },
        onError: (err) => {
          savingRef.current = false;
          // A name taken since the list was read: read it again, and leave that handle out of
          // the next try, so Retry gets a free one.
          if (isBudgetNameTaken(err)) {
            void budgets.refetch();
            setRefusedHandles((h) => [...h, body.metadata.name]);
          }
          const { field, message } = serverFieldError(err);
          // The dialog has name, amount, period, action and warnings; the rest show above.
          const shown = ["displayName", "amount", "thresholds", "channels"];
          setServerErrors({
            [shown.includes(field) ? field : "form"]: message,
          });
        },
      },
    );
  };

  const advancedHref = `${createHref}${startQuery(start)}`;
  const advancedState = { ...returnToState(location), draft: form };

  return (
    <Dialog open onClose={closeUnlessDirty} fullWidth maxWidth="sm">
      <DialogTitle sx={{ pr: 6 }}>
        Add budget for {label}
        <IconButton
          aria-label="Close"
          onClick={onClose}
          disabled={create.isPending}
          sx={{ position: "absolute", right: 12, top: 12 }}
        >
          <X size={18} />
        </IconButton>
      </DialogTitle>
      <DialogContent>
        <Stack spacing={2.5} sx={{ pt: 0.5 }}>
          <Stack
            direction="row"
            justifyContent="space-between"
            alignItems="center"
            sx={{
              border: 1,
              borderColor: "divider",
              borderRadius: 1.5,
              px: 2,
              py: 1.5,
            }}
          >
            <Typography variant="body2" color="text.secondary">
              {kind}
            </Typography>
            <Typography variant="body2" fontWeight={600}>
              {label}
            </Typography>
          </Stack>
          <TextInput
            label="Name"
            fullWidth
            // Required for assistive technology; the label carries no asterisk.
            slotProps={{ htmlInput: { "aria-required": true } }}
            value={form.displayName}
            onChange={(e) => set("displayName", e.target.value)}
            placeholder={`e.g. ${label} monthly budget`}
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
          <Stack direction={{ xs: "column", sm: "row" }} spacing={2}>
            <TextInput
              label="Amount"
              fullWidth
              value={form.amount}
              onChange={(e) => set("amount", e.target.value)}
              placeholder="e.g. 1000"
              error={!!errors.amount}
              helperText={errors.amount}
              inputMode="decimal"
              slotProps={{
                htmlInput: { "aria-required": true },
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
            <TextInput
              select
              label="Period"
              fullWidth
              sx={FORM_SELECT_SX}
              value={form.period}
              onChange={(e) =>
                set("period", e.target.value as BudgetFormState["period"])
              }
            >
              {(["day", "week", "month"] as const).map((p) => (
                <MenuItem key={p} value={p}>
                  {PERIOD_LABELS[p]}
                </MenuItem>
              ))}
            </TextInput>
          </Stack>
          <Form.ElementWrapper
            label="When the limit is reached"
            name="When the limit is reached"
          >
            <Box sx={{ maxWidth: 280 }}>
              <Segmented
                label="When the limit is reached"
                value={form.action}
                onChange={(v) => set("action", v)}
                options={[
                  { value: "block", label: "Block" },
                  { value: "allow", label: "Allow" },
                ]}
              />
            </Box>
            <Typography variant="body2" color="text.secondary" sx={{ mt: 1 }}>
              {form.action === "block"
                ? "Refuse requests at the limit."
                : "Only warns."}
            </Typography>
          </Form.ElementWrapper>
          <Divider />
          <Box>
            <Typography variant="subtitle1" sx={{ mb: 1 }}>
              Alerts{" "}
              <Typography
                component="span"
                variant="body2"
                color="text.secondary"
              >
                (optional)
              </Typography>
            </Typography>
            <Thresholds
              value={form.thresholds}
              onChange={(v) => {
                setServerErrors({});
                // With no warning the channel picker is hidden, so its picks go too.
                setForm((f) => ({
                  ...f,
                  thresholds: v,
                  channels: v.length ? f.channels : [],
                }));
              }}
              error={errors.thresholds}
              draft={thresholdsDraft}
              onDraft={setThresholdsDraft}
            />
          </Box>
          {form.thresholds.length > 0 && (
            <Channels
              value={form.channels}
              onChange={(v) => set("channels", v)}
              options={channelOptions}
              list={{
                noun: "notification channels",
                loading: destinations.isLoading,
                failed: !!destinations.error,
                retry: () => void destinations.refetch(),
              }}
              error={errors.channels}
            />
          )}
          {errors.form ? (
            <Alert severity="error">{errors.form}</Alert>
          ) : (
            submitted &&
            Object.values(errors).some(Boolean) && (
              <Alert severity="error">Fix the highlighted fields.</Alert>
            )
          )}
          <Link
            component={RouterLink}
            to={advancedHref}
            state={advancedState}
            underline="hover"
            // Not while the draft is being created: the full form would offer it again.
            aria-disabled={create.isPending || undefined}
            onClick={(e) => {
              if (create.isPending || refused) {
                e.preventDefault();
                return;
              }
              // A click that opens a new tab leaves this page and its input as they are.
              if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey)
                return;
              // The draft goes along, so this leaves nothing behind to ask about.
              e.preventDefault();
              allowNavigation(() =>
                navigate(advancedHref, { state: advancedState }),
              );
            }}
            sx={{
              display: "inline-flex",
              alignItems: "center",
              gap: 0.5,
              ...(create.isPending && { color: "text.disabled" }),
            }}
          >
            Advanced create
            <ExternalLink size={14} />
          </Link>
        </Stack>
      </DialogContent>
      <DialogActions sx={{ px: 3, pb: 2.5 }}>
        <Button
          variant="outlined"
          onClick={onClose}
          disabled={create.isPending}
        >
          Cancel
        </Button>
        <Button
          variant="contained"
          onClick={save}
          disabled={create.isPending}
          startIcon={
            create.isPending ? (
              <CircularProgress size={16} color="inherit" />
            ) : undefined
          }
        >
          Create budget
        </Button>
      </DialogActions>
    </Dialog>
  );
}
