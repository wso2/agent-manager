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

import { type FormEvent, Fragment, useMemo, useState } from "react";
import { Alert, Box, Button, CircularProgress, Grid, MenuItem, Stack, Typography } from "@wso2/oxygen-ui";
import { AlertTriangle, Check, KeyRound } from "@wso2/oxygen-ui-icons-react";
import { useIdentityProviderFeatures } from "@agent-management-platform/feature-management";
import { generatePath, useLocation, useNavigate, useParams } from "react-router-dom";
import {
  extractServerErrorMessage,
  useCreateOAuth2Key,
  useGetOAuth2Key,
  useListIdentityProviders,
  useUpdateOAuth2Key,
} from "@agent-management-platform/api-client";
import {
  createWithFreeName,
  useConfirmIfUnsaved,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import {
  FormGridSpacer,
  LoadErrorNotice,
  PageLayout,
  StateNotice,
  TextInput,
  returnToState,
  useReturnTo,
} from "@agent-management-platform/views";
import {
  absoluteRouteMap,
  IDENTITY_PROVIDER_TYPE_PROVISION,
  type IdentityProvider,
  type IdentityProviderKeyProperty,
  type OAuth2Key,
} from "@agent-management-platform/types";
import {
  initialKeyPropertyValues,
  isKeyPropertyRequired,
  keyPropertyErrors,
  keyPropertyValuesFrom,
  HANDLE_MAX_LENGTH,
  oauth2KeyHandle,
  toKeyProperties,
  type KeyPropertyValues,
} from "../form/keyProperties";
import { CopyField } from "./CopyField";
import { KeyPropertyField } from "./KeyPropertyField";

const SHORT = { xs: 12, md: 6, xl: 4 } as const;
const LONG = { xs: 12, xl: 8 } as const;

/**
 * `generate`: register a client on an identity provider the platform registers on (the API
 * Portal's Register). `import`: record a client made in a provision one. `edit`: change an
 * existing key's client.
 */
export type OAuth2KeyEditorMode = "register" | "import" | "edit";

const PAGE_TITLE: Record<OAuth2KeyEditorMode, string> = {
  register: "Register OAuth2 Client",
  import: "Import OAuth2 Client",
  edit: "Edit OAuth2 Client",
};

/**
 * The key's credentials, as the API Portal shows them, for a key just created. The secret is in
 * this response only.
 */
function IssuedKey({
  issued,
  imported,
  onDone,
}: {
  issued: OAuth2Key;
  /** Recorded for a client made in the identity server: the platform never sees its secret. */
  imported: boolean;
  onDone: () => void;
}) {
  return (
    <Stack spacing={3} sx={{ maxWidth: { xl: "66%" } }}>
      <Stack direction="row" spacing={1.5} alignItems="center">
        <Check size={24} />
        <Box>
          <Typography variant="h6">
            {imported ? "OAuth2 Client Imported" : "OAuth2 Client Registered"}
          </Typography>
          <Typography variant="body2" color="text.secondary">
            {imported ? "Recorded for " : "Registered on "}
            <strong>{issued.identityProviderDisplayName}</strong>.
          </Typography>
        </Box>
      </Stack>
      <Grid container spacing={2.5}>
        <Grid size={LONG}>
          <CopyField label="Consumer Key" value={issued.consumerKey} />
        </Grid>
        <FormGridSpacer />
        {issued.consumerSecret ? (
          <>
            <Grid size={LONG}>
              <CopyField label="Consumer Secret" value={issued.consumerSecret} />
            </Grid>
            <FormGridSpacer />
            <Grid size={LONG}>
              <Alert severity="warning">
                Copy the secret now. The identity provider returns it only in this response and
                cannot be asked for it again.
                {issued.consumerSecretExpiresAt &&
                  ` It expires on ${new Date(issued.consumerSecretExpiresAt).toLocaleString()}: ` +
                    "after that, the identity provider refuses it, and the client needs a new secret."}
              </Alert>
            </Grid>
            <FormGridSpacer />
          </>
        ) : (
          <>
            <Grid size={LONG}>
              <Alert severity="info">
                {imported
                  ? `The platform never receives this client's secret. Use the one ${issued.identityProviderDisplayName} issued when the client was created.`
                  : "No secret was issued — this is a public client."}
              </Alert>
            </Grid>
            <FormGridSpacer />
          </>
        )}
        {issued.tokenEndpoint && (
          <>
            <Grid size={LONG}>
              <CopyField label="Token Endpoint" value={issued.tokenEndpoint} />
            </Grid>
            <FormGridSpacer />
          </>
        )}
      </Grid>
      <Box>
        <Button variant="contained" onClick={onDone}>
          Done
        </Button>
      </Box>
    </Stack>
  );
}

function OAuth2KeyForm({
  orgName,
  idps,
  mode,
  stored,
  returnTo,
}: {
  orgName: string;
  idps: IdentityProvider[];
  mode: OAuth2KeyEditorMode;
  /** The key being edited, with its properties read from its identity provider. */
  stored?: OAuth2Key;
  returnTo: string;
}) {
  const navigate = useNavigate();
  const create = useCreateOAuth2Key();
  const update = useUpdateOAuth2Key();
  const save = stored ? update : create;
  const startFor = (idp: IdentityProvider | undefined) =>
    stored
      ? keyPropertyValuesFrom(idp?.keyProperties ?? [], stored.properties)
      : initialKeyPropertyValues(idp?.keyProperties ?? []);
  const [identityProviderId, setIdentityProviderId] = useState(
    stored?.identityProviderId ?? idps[0].id,
  );
  const [values, setValues] = useState<KeyPropertyValues>(() =>
    startFor(idps.find((i) => i.id === (stored?.identityProviderId ?? idps[0].id))),
  );
  const [initialSnapshot, setInitialSnapshot] = useState(() => JSON.stringify(values));
  const [issued, setIssued] = useState<OAuth2Key | null>(null);
  // A field's error shows once that field changes, or for every field once Save is pressed:
  // ticking a grant type must not flag a name not typed yet.
  const [showErrors, setShowErrors] = useState(false);
  const [changed, setChanged] = useState<ReadonlySet<string>>(() => new Set());

  // The chosen identity provider can disappear while the form is open (another admin deleted it):
  // then no other one's fields are shown or submitted until the user chooses again.
  const chosenGone = !stored && !idps.some((i) => i.id === identityProviderId);
  const idp = idps.find((i) => i.id === identityProviderId) ?? idps[0];
  const properties = idp.keyProperties;
  const imported = idp.type === IDENTITY_PROVIDER_TYPE_PROVISION;
  const errors = useMemo(() => keyPropertyErrors(properties, values), [properties, values]);
  // A consumer secret on screen cannot be fetched again, so leaving is guarded until Done too.
  const isDirty = issued
    ? Boolean(issued.consumerSecret)
    : JSON.stringify(values) !== initialSnapshot;
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);
  const confirmIfUnsaved = useConfirmIfUnsaved();

  const chooseIdentityProvider = (id: string) => {
    const next = startFor(idps.find((i) => i.id === id));
    setIdentityProviderId(id);
    setValues(next);
    setInitialSnapshot(JSON.stringify(next));
    setChanged(new Set());
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (chosenGone || Object.keys(errors).length > 0) {
      setShowErrors(true);
      return;
    }
    const keyProperties = toKeyProperties(properties, values);
    try {
      if (stored) {
        // An update never returns a consumer secret: it is shown only when the key is created.
        await update.mutateAsync({
          params: { orgName, keyId: stored.id },
          body: { identityProviderId: stored.identityProviderId, properties: keyProperties },
        });
        allowNavigation(() => navigate(returnTo));
        return;
      }
      // The handle comes from the name, which another key may already have.
      setIssued(
        await createWithFreeName(oauth2KeyHandle(keyProperties), HANDLE_MAX_LENGTH, (id) =>
          create.mutateAsync({
            params: { orgName },
            body: { id, identityProviderId, properties: keyProperties },
          }),
        ),
      );
    } catch {
      // Shown above the form.
    }
  };

  if (issued) {
    return (
      <IssuedKey
        issued={issued}
        imported={imported}
        onDone={() => allowNavigation(() => navigate(returnTo))}
      />
    );
  }

  const saveError = save.error
    ? (extractServerErrorMessage(save.error) ??
      (stored ? "Could not update the OAuth2 client." : "Could not register the OAuth2 client."))
    : null;
  // How keys come about on the chosen identity provider, as the API Portal words it; an update
  // says what it changes instead.
  const hint = imported
    ? stored
      ? `Only the name changes here. The client itself is managed in ${idp.displayName}.`
      : `Create the client in ${idp.displayName} first, then paste its consumer key below. ` +
        "No secret is issued here."
    : stored
      ? `The changes are made to the client at ${idp.displayName}. Its consumer key stays ` +
        "the same."
      : `${idp.displayName} will create the client and show you its consumer secret once. ` +
        "The secret is not stored.";

  const rows = chosenGone ? [] : propertyRows(properties);

  return (
    <Box component="form" onSubmit={handleSubmit} noValidate>
      <Stack spacing={3}>
        {saveError && <Alert severity="error">{saveError}</Alert>}
        <Grid container spacing={2.5}>
          <Grid size={SHORT}>
            <TextInput
              select
              id="oauth2-key-identity-provider"
              label="Identity Provider"
              size="small"
              value={chosenGone ? "" : identityProviderId}
              // Switching starts the form over, so a draft is only dropped once the user agrees.
              onChange={(e) => {
                const next = e.target.value;
                confirmIfUnsaved(() => chooseIdentityProvider(next), isDirty);
              }}
              disabled={Boolean(stored) || save.isPending}
              error={chosenGone}
              helperText={
                chosenGone
                  ? "The identity provider you chose is no longer available. Choose another."
                  : idp.description
              }
            >
              {idps.map((i) => (
                <MenuItem key={i.id} value={i.id}>
                  {i.displayName}
                </MenuItem>
              ))}
            </TextInput>
          </Grid>
          <FormGridSpacer columns={8} />
          {!chosenGone && (
            <Grid size={LONG}>
              <Alert severity="info">{hint}</Alert>
            </Grid>
          )}
          <FormGridSpacer />
          {rows.map(({ property: p, long, spacerBefore, spacerAfter }) => (
            <Fragment key={`${idp.id}-${p.name}`}>
              {spacerBefore && <FormGridSpacer columns={spacerBefore} />}
              <Grid size={long ? LONG : SHORT}>
                <KeyPropertyField
                  property={p}
                  value={values[p.name]}
                  required={isKeyPropertyRequired(p, values)}
                  error={showErrors || changed.has(p.name) ? errors[p.name] : undefined}
                  disabled={save.isPending || (Boolean(stored) && p.name === "consumerKey")}
                  onChange={(v) => {
                    setValues((prev) => ({ ...prev, [p.name]: v }));
                    setChanged((prev) => new Set(prev).add(p.name));
                  }}
                />
              </Grid>
              {spacerAfter && <FormGridSpacer columns={spacerAfter} />}
            </Fragment>
          ))}
        </Grid>
        <Stack direction="row" spacing={1} justifyContent="flex-start">
          <Button
            variant="outlined"
            onClick={() => allowNavigation(() => navigate(returnTo))}
            disabled={save.isPending}
          >
            Cancel
          </Button>
          <Button
            type="submit"
            variant="contained"
            disabled={save.isPending || (Boolean(stored) && !isDirty)}
          >
            {save.isPending
              ? "Saving…"
              : stored
                ? "Save changes"
                : mode === "import"
                  ? "Import client"
                  : "Register client"}
          </Button>
        </Stack>
      </Stack>
    </Box>
  );
}

/**
 * The grid placement of each property: lists (callback URLs, grant types) are long, every other
 * type short, with at most two short fields to a row (UX_GUIDELINES.md §5).
 */
function propertyRows(properties: IdentityProviderKeyProperty[]) {
  let shortsInRow = 0;
  return properties.map((property) => {
    const long = property.type === "string_list" || property.type === "multiselect";
    let spacerBefore: 8 | undefined;
    let spacerAfter: 4 | undefined;
    if (long) {
      // A short field left alone on its row is closed off first.
      if (shortsInRow === 1) spacerBefore = 8;
      spacerAfter = 4;
      shortsInRow = 0;
    } else if (++shortsInRow === 2) {
      spacerAfter = 4;
      shortsInRow = 0;
    }
    return { property, long, spacerBefore, spacerAfter };
  });
}

function FormLoading() {
  return (
    <Box display="flex" justifyContent="center" alignItems="center" minHeight={240}>
      <CircularProgress aria-label="Loading OAuth2 client form" />
    </Box>
  );
}

/**
 * The pages that register (`credentials/oauth2-keys/add`), import
 * (`credentials/oauth2-keys/import`) and edit (`credentials/oauth2-keys/edit/:keyId`) an
 * OAuth2 key. Each returns to the page that opened it, else to the credentials page.
 */
export function OAuth2KeyEditor({ mode }: { mode: OAuth2KeyEditorMode }) {
  const { orgId = "", keyId } = useParams<{ orgId: string; keyId: string }>();
  const navigate = useNavigate();
  const listPath = generatePath(absoluteRouteMap.children.org.children.credentials.path, { orgId });
  const returnTo = useReturnTo(listPath);
  const location = useLocation();
  const identityProviderQuery = useListIdentityProviders({ orgName: orgId });
  const { canCreate: canCreateIdentityProviders } = useIdentityProviderFeatures();
  const key = useGetOAuth2Key({ orgName: orgId, keyId: mode === "edit" ? keyId : undefined });
  // Import records a client on a provision identity provider; register needs one the platform
  // registers on.
  const idps = (identityProviderQuery.data?.list ?? []).filter((i) =>
    mode === "edit"
      ? i.id === key.data?.identityProviderId
      : (i.type === IDENTITY_PROVIDER_TYPE_PROVISION) === (mode === "import"),
  );

  const body = () => {
    if (identityProviderQuery.isLoading || key.isLoading) return <FormLoading />;
    if (mode === "edit" && !key.data) {
      return (
        <LoadErrorNotice
          entityLabel="OAuth2 client"
          error={key.error}
          onRetry={() => void key.refetch()}
          backHref={listPath}
          backLabel="Back to credentials"
        />
      );
    }
    if (!identityProviderQuery.data) {
      return (
        <StateNotice
          icon={AlertTriangle}
          tone="error"
          title="Couldn't load the identity providers"
          description={extractServerErrorMessage(identityProviderQuery.error) ?? "Please try again."}
          actions={
            <Button variant="contained" onClick={() => void identityProviderQuery.refetch()}>
              Try again
            </Button>
          }
        />
      );
    }
    if (idps.length === 0) {
      return (
        <StateNotice
          icon={KeyRound}
          title={
            mode === "import"
              ? "No identity provider takes clients created in the identity server"
              : "No identity provider registers OAuth2 clients"
          }
          description={canCreateIdentityProviders ? "Add one first." : "Ask an administrator to add one."}
          actions={
            canCreateIdentityProviders ? (
              // The add page returns here once the identity provider is added.
              <Button
                variant="contained"
                onClick={() =>
                  navigate(
                    generatePath(absoluteRouteMap.children.org.children.idps.children.add.path, {
                      orgId,
                    }),
                    { state: returnToState(location) },
                  )
                }
              >
                Add identity provider
              </Button>
            ) : undefined
          }
        />
      );
    }
    return (
      <OAuth2KeyForm
        key={key.data?.id ?? mode}
        orgName={orgId}
        idps={idps}
        mode={mode}
        stored={mode === "edit" ? key.data : undefined}
        returnTo={returnTo}
      />
    );
  };

  return (
    <PageLayout
      title={PAGE_TITLE[mode]}
      disableIcon
      backHref={returnTo}
      backLabel="Back to credentials"
    >
      {body()}
    </PageLayout>
  );
}
