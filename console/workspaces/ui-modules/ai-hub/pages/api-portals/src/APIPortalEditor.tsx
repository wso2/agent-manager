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

import { useEffect, useMemo, useState } from "react";
import { Alert, Button, Grid, Skeleton, Stack } from "@wso2/oxygen-ui";
import { SearchX } from "@wso2/oxygen-ui-icons-react";
import { generatePath, Navigate, useNavigate, useParams } from "react-router-dom";
import { PageLayout, StateNotice, TextInput, useReturnTo } from "@agent-management-platform/views";
import {
  getErrorMessage,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import {
  useCreateAPIPortal,
  useGetAPIPortal,
  useUpdateAPIPortal,
} from "@agent-management-platform/api-client";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import {
  absoluteRouteMap,
  type APIPortal,
  type APIPortalUpdateRequest,
} from "@agent-management-platform/types";
import { PORTAL_KEYS_PAGE, sharedKeyError } from "./apiPortalSetup";

/** Limits and patterns shared with the service (APIPortalCreateRequest). */
const MAX_NAME = 255;
const MAX_URL = 500;
const MAX_DESCRIPTION = 1023;
const HANDLE_PATTERN = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;
const ORG_HANDLE_PATTERN = /^[A-Za-z0-9._-]+$/;

interface FormValues {
  name: string;
  handle: string;
  url: string;
  publicUrl: string;
  orgHandle: string;
  description: string;
  /** The portal access key made in the portal; on edit, an optional replacement. */
  sharedKey: string;
}

const EMPTY: FormValues = {
  name: "",
  handle: "",
  url: "",
  publicUrl: "",
  orgHandle: "",
  description: "",
  sharedKey: "",
};

function valuesOf(p: APIPortal): FormValues {
  return {
    name: p.name,
    handle: p.handle,
    url: p.url,
    publicUrl: p.publicUrl ?? "",
    orgHandle: p.orgHandle,
    description: p.description,
    sharedKey: "",
  };
}

/** A handle suggested from a name: lowercase letters, digits and single hyphens. */
function handleFrom(name: string): string {
  return name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 40)
    .replace(/-+$/g, "");
}

function urlError(raw: string, allowHTTP: boolean, required: boolean): string | undefined {
  const value = raw.trim();
  if (!value) return required ? "Enter the portal's URL" : undefined;
  if (value.length > MAX_URL) return `Use at most ${MAX_URL} characters`;
  let u: URL;
  try {
    u = new URL(value);
  } catch {
    return "Enter an absolute URL, e.g. https://portal.example.com";
  }
  if (u.protocol !== "https:" && !(allowHTTP && u.protocol === "http:")) {
    return allowHTTP ? "Use an http or https URL" : "Use an https URL";
  }
  if (u.username || u.password || u.search || u.hash) {
    return "Leave out credentials, a query or a fragment";
  }
  if (/\/api-portal(\/|$)/.test(u.pathname)) return "Use the portal's root URL, without /api-portal";
  return undefined;
}

/**
 * Add an API portal or change one. The portal makes the credential: an admin of
 * the portal organization creates a portal access key there, and it is entered
 * here. The key also decides which portal organization our listings land in.
 * On edit, entering a new key replaces the stored one (rotation: the portal keeps
 * the old key working until its admin removes it).
 */
export function APIPortalEditor() {
  const { orgId, portalHandle } = useParams<{ orgId: string; portalHandle?: string }>();
  const navigate = useNavigate();
  const editing = !!portalHandle;
  const { canWrite } = useResourceAccess("api_portal");
  const portalNode = absoluteRouteMap.children.org.children.apiPortals;
  const listPath = generatePath(portalNode.path, { orgId });
  const detailPath = (handle: string) =>
    generatePath(portalNode.children.view.path, { orgId, portalHandle: handle });
  // Back and Cancel return to the page that opened the editor; on a direct visit, the
  // portal's page when editing and the list when adding.
  const backPath = useReturnTo(editing && portalHandle ? detailPath(portalHandle) : listPath);

  const existing = useGetAPIPortal({ orgName: orgId, portalHandle: portalHandle ?? "" });
  const create = useCreateAPIPortal();
  const update = useUpdateAPIPortal();

  const [values, setValues] = useState<FormValues>(EMPTY);
  const [initial, setInitial] = useState<FormValues>(EMPTY);
  const [handleTouched, setHandleTouched] = useState(false);
  const [submitted, setSubmitted] = useState(false);
  const [submitError, setSubmitError] = useState<string | null>(null);

  // The form is filled once from the loaded portal; a refetch must not wipe edits.
  useEffect(() => {
    if (editing && existing.data && initial === EMPTY) {
      const loaded = valuesOf(existing.data);
      setValues(loaded);
      setInitial(loaded);
    }
  }, [editing, existing.data, initial]);

  const dirty = useMemo(
    () => (Object.keys(values) as (keyof FormValues)[]).some((k) => values[k] !== initial[k]),
    [values, initial],
  );
  const { allowNavigation } = useUnsavedChangesGuard(dirty);
  const leave = () => allowNavigation(() => navigate(backPath));

  const errors = useMemo(() => {
    const e: Partial<Record<keyof FormValues, string>> = {};
    const name = values.name.trim();
    if (!name) e.name = "Enter a name";
    else if (name.length > MAX_NAME) e.name = `Use at most ${MAX_NAME} characters`;
    if (!editing) {
      const h = values.handle.trim();
      if (h.length < 3 || h.length > 40 || !HANDLE_PATTERN.test(h)) {
        e.handle = "3 to 40 lowercase letters, digits or hyphens; start and end with a letter or digit";
      }
    }
    e.url = urlError(values.url, false, true);
    e.publicUrl = urlError(values.publicUrl, true, false);
    const org = values.orgHandle.trim();
    if (org && (org.length > 100 || !ORG_HANDLE_PATTERN.test(org))) {
      e.orgHandle = "Letters, digits, dots, underscores or hyphens";
    }
    if (values.description.trim().length > MAX_DESCRIPTION) {
      e.description = `Use at most ${MAX_DESCRIPTION} characters`;
    }
    e.sharedKey = sharedKeyError(values.sharedKey, !editing);
    return Object.fromEntries(Object.entries(e).filter(([, v]) => v)) as typeof e;
  }, [values, editing]);

  if (!canWrite) return <Navigate to={backPath} replace />;

  const set = (field: keyof FormValues) => (e: React.ChangeEvent<HTMLInputElement>) => {
    const next = e.target.value as FormValues[typeof field];
    setValues((v) => {
      const updated = { ...v, [field]: next };
      if (field === "name" && !editing && !handleTouched) updated.handle = handleFrom(next);
      return updated;
    });
    if (field === "handle") setHandleTouched(true);
  };
  // Errors show once a field is edited, or after a save attempt.
  const show = (field: keyof FormValues) =>
    submitted || values[field] !== initial[field] ? errors[field] : undefined;

  const saving = create.isPending || update.isPending;
  const handleSubmit = async () => {
    setSubmitted(true);
    setSubmitError(null);
    if (Object.keys(errors).length > 0) return;
    const trimmed = Object.fromEntries(
      Object.entries(values).map(([k, v]) => [k, v.trim()]),
    ) as unknown as FormValues;
    try {
      if (editing && portalHandle) {
        // Send only what changed.
        const body: APIPortalUpdateRequest = {};
        for (const k of ["name", "url", "publicUrl", "orgHandle", "description"] as const) {
          if (trimmed[k] !== initial[k]) body[k] = trimmed[k];
        }
        if (trimmed.sharedKey) body.sharedKey = trimmed.sharedKey;
        await update.mutateAsync({ params: { orgName: orgId, portalHandle }, body });
        allowNavigation(() => navigate(detailPath(portalHandle)));
      } else {
        const created = await create.mutateAsync({
          params: { orgName: orgId },
          body: {
            name: trimmed.name,
            handle: trimmed.handle,
            url: trimmed.url,
            publicUrl: trimmed.publicUrl || undefined,
            orgHandle: trimmed.orgHandle || undefined,
            description: trimmed.description || undefined,
            sharedKey: trimmed.sharedKey,
          },
        });
        allowNavigation(() => navigate(detailPath(created.handle)));
      }
    } catch (err) {
      setSubmitError(getErrorMessage(err));
    }
  };

  const layout = (children: React.ReactNode) => (
    <PageLayout
      title={editing ? `Edit ${existing.data?.name ?? "API Portal"}` : "Add an API Portal"}
      description={
        editing ? undefined : "You need the portal's URL and a Portal Access Key from its Settings."
      }
      disableIcon
      backHref={backPath}
      backLabel={editing ? "Back to API Portal" : "Back to Portals"}
    >
      {children}
    </PageLayout>
  );

  if (editing && existing.isLoading) {
    return layout(<Skeleton variant="rounded" height={320} />);
  }
  if (editing && !existing.data) {
    return layout(
        <StateNotice
          icon={SearchX}
          tone="error"
          title={existing.error ? "Couldn't load the API Portal" : "API Portal not found"}
          description={existing.error ? getErrorMessage(existing.error) : "It may have been removed."}
        />,
    );
  }

  return layout(
    <Stack spacing={3}>
      <Grid container spacing={2}>
        <Grid size={{ xs: 12, md: 6, xl: 4 }}>
          <TextInput
            label="Name"
            placeholder="e.g. Partners portal"
            value={values.name}
            onChange={set("name")}
            error={!!show("name")}
            helperText={show("name")}
            disabled={saving}
          />
        </Grid>
        <Grid size={{ xs: 12, md: 6, xl: 4 }}>
          <TextInput
            label="Handle"
            placeholder="e.g. partners"
            value={values.handle}
            onChange={set("handle")}
            error={!!show("handle")}
            helperText={
              show("handle") ??
              (editing ? "Can't be changed." : "Can't be changed later.")
            }
            disabled={saving || editing}
          />
        </Grid>
        <Grid size={{ xs: 12, xl: 8 }}>
          <TextInput
            label="Portal URL"
            placeholder="e.g. https://portal.internal:9543"
            value={values.url}
            onChange={set("url")}
            error={!!show("url")}
            helperText={
              show("url") ??
              (editing
                ? "As this control plane reaches it, without /api-portal. A new URL must reach the same portal: listings already published stay where they are."
                : "As this control plane reaches it, without /api-portal.")
            }
            disabled={saving}
          />
        </Grid>
        <Grid size={{ xs: 12, xl: 8 }}>
          <TextInput
            label={editing ? "New portal access key (optional)" : "Portal access key"}
            type="password"
            autoComplete="off"
            placeholder="64 hexadecimal characters"
            value={values.sharedKey}
            onChange={set("sharedKey")}
            error={!!show("sharedKey")}
            helperText={
              show("sharedKey") ??
              (editing
                ? "Leave empty to keep the current key. To rotate, use Rotate in the portal first; a key of another portal organization leaves published listings in the old one."
                : `From the portal's ${PORTAL_KEYS_PAGE}. Stored encrypted.`)
            }
            disabled={saving}
          />
        </Grid>
        <Grid size={{ xs: 12, xl: 8 }}>
          <TextInput
            label="Public URL (optional)"
            placeholder="e.g. https://portal.example.com"
            value={values.publicUrl}
            onChange={set("publicUrl")}
            error={!!show("publicUrl")}
            helperText={
              show("publicUrl") ??
              "For \"View in portal\" links, if browsers use another address."
            }
            disabled={saving}
          />
        </Grid>
        <Grid size={{ xs: 12, md: 6, xl: 4 }}>
          <TextInput
            label="Portal organization (optional)"
            placeholder="default"
            value={values.orgHandle}
            onChange={set("orgHandle")}
            error={!!show("orgHandle")}
            helperText={
              show("orgHandle") ??
              "The key's organization handle, for \"View in portal\" links."
            }
            disabled={saving}
          />
        </Grid>
        <Grid size={{ xs: 12, xl: 8 }}>
          <TextInput
            label="Description (optional)"
            placeholder="e.g. Portal for partner developers"
            value={values.description}
            onChange={set("description")}
            error={!!show("description")}
            helperText={show("description")}
            multiline
            minRows={2}
            disabled={saving}
          />
        </Grid>
      </Grid>
      {submitError && <Alert severity="error">{submitError}</Alert>}
      <Stack direction="row" spacing={1} justifyContent="flex-start">
        <Button variant="outlined" onClick={leave} disabled={saving}>
          Cancel
        </Button>
        <Button variant="contained" onClick={handleSubmit} disabled={saving || (editing && !dirty)}>
          {saving ? (editing ? "Saving…" : "Adding…") : editing ? "Save" : "Add API Portal"}
        </Button>
      </Stack>
    </Stack>,
  );
}
