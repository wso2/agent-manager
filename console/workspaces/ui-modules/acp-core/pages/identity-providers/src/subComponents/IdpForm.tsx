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

import { type FormEvent, useEffect, useMemo, useRef, useState } from "react";
import {
  Alert,
  Autocomplete,
  Box,
  Button,
  Checkbox,
  Chip,
  CircularProgress,
  FormControl,
  FormControlLabel,
  FormGroup,
  FormHelperText,
  FormLabel,
  Grid,
  InputAdornment,
  MenuItem,
  Stack,
  TextField,
} from "@wso2/oxygen-ui";
import { AppWindow, Fingerprint } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useNavigate } from "react-router-dom";
import {
  extractServerErrorMessage,
  useCreateIdp,
  useDiscoverIdpEndpoints,
  useUpdateIdp,
} from "@agent-management-platform/api-client";
import { useUnsavedChangesGuard } from "@agent-management-platform/shared-component";
import {
  FormGridSpacer,
  SelectionCard,
  selectionGridSx,
  TextInput,
  useFormValidation,
  useOpenCreated,
} from "@agent-management-platform/views";
import {
  absoluteRouteMap,
  type Idp,
  type IdpAuthMethod,
  type IdpConfiguration,
} from "@agent-management-platform/types";
import {
  AUTH_METHODS,
  discoveredEndpoints,
  initialValues,
  IDP_MANAGED_OPTIONS,
  type IdpManagedBy,
  isSecretHeld,
  providerOptions,
  IDP_LIMITS,
  toCreateRequest,
  idpFormSchema,
  toUpdateRequest,
  validateIdpForm,
  type IdpFormValues,
} from "../form/idpForm";

const SHORT = { xs: 12, md: 6, xl: 4 } as const;
const LONG = { xs: 12, xl: 8 } as const;

const TYPE_ICONS: Record<IdpManagedBy, typeof AppWindow> = {
  "platform-managed": AppWindow,
  "externally-managed": Fingerprint,
};

const DISCOVERY_HINT =
  "Reads the server's own metadata document and fills in the endpoints below, so " +
  "they need not be transcribed. They stay editable, and the URL itself is not saved.";
const DISCOVERY_FAILED = "The discovery document could not be read from that URL.";
/** How long the discovery URL must stop changing before it is read, as for MCP server URLs. */
const DISCOVERY_DEBOUNCE_MS = 600;

const KEEP_SECRET_PLACEHOLDER = "Leave blank to keep the stored secret";

type TextFieldName = {
  [K in keyof IdpFormValues]: IdpFormValues[K] extends string ? K : never;
}[keyof IdpFormValues];

export interface IdpFormProps {
  orgName: string;
  providers: IdpConfiguration[];
  /** The identity provider being edited; absent when adding one. */
  stored?: Idp;
  /** Where Cancel and a successful save go. */
  returnTo: string;
}

/**
 * Adds or edits an identity provider. Secrets are write-only: the form never shows them, and on
 * edit a blank one keeps the stored value. A new identity provider's page opens once it is added.
 */
export function IdpForm({ orgName, providers, stored, returnTo }: IdpFormProps) {
  const navigate = useNavigate();
  const openCreated = useOpenCreated();
  const isEdit = Boolean(stored);
  const [values, setValues] = useState<IdpFormValues>(() => initialValues(providers, stored));
  const [initialSnapshot] = useState(() => JSON.stringify(values));
  const isDirty = JSON.stringify(values) !== initialSnapshot;
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);

  const schema = useMemo(() => idpFormSchema(stored?.provisioning), [stored]);
  const { errors, validateField, validateForm, setFieldError } = useFormValidation(schema);

  const create = useCreateIdp();
  const update = useUpdateIdp();
  const save = isEdit ? update : create;
  const discover = useDiscoverIdpEndpoints();
  const [discoveryUrl, setDiscoveryUrl] = useState("");
  const [discoveryStatus, setDiscoveryStatus] = useState<{ text: string; error?: boolean } | null>(
    null,
  );
  // Each read gets a number, and only the latest read's reply is used.
  const discoveryRequest = useRef(0);
  // The URL being read, so pressing Enter again while it is read starts no second read.
  const readingUrl = useRef("");
  // What the last discovery filled in, so a later one can clear what it leaves out.
  const discoveredValues = useRef<ReturnType<typeof discoveredEndpoints>["patch"]>({});
  // Fields the user changed while that URL was being read: the reply does not overwrite them.
  const editedDuringDiscovery = useRef(new Set<keyof IdpFormValues>());
  const [scopeInput, setScopeInput] = useState("");

  const offeredProviders = useMemo(() => {
    const offered = providerOptions(providers);
    // A stored type this build no longer ships still shows (the field is locked on edit).
    if (values.type && !offered.some((p) => p.type === values.type)) {
      return [...offered, { type: values.type, displayName: values.type, grantTypes: [] }];
    }
    return offered;
  }, [providers, values.type]);
  const grantOptions =
    offeredProviders.find((p) => p.type === values.type)?.grantTypes ?? [];
  const registering = values.managedBy === "platform-managed";
  const secretHeld = isSecretHeld(stored?.provisioning, values.authMethod);
  const isValid = Object.keys(validateIdpForm(values, stored?.provisioning)).length === 0;

  const change = (patch: Partial<IdpFormValues>) => {
    const next = { ...values, ...patch };
    setValues(next);
    for (const field of Object.keys(patch) as Array<keyof IdpFormValues>) {
      editedDuringDiscovery.current.add(field);
    }
    // Re-check only the fields this change touched, so untouched ones stay quiet.
    for (const field of Object.keys(patch) as Array<keyof IdpFormValues>) {
      setFieldError(field, validateField(field, next[field], next));
    }
  };

  // Reads the discovery document for url. Runs shortly after the URL stops changing, as the
  // MCP server form loads its tools; a reply to a read since replaced is dropped.
  const fetchEndpoints = async (url: string) => {
    if (!url || url === readingUrl.current) return;
    const request = ++discoveryRequest.current;
    const latest = () => discoveryRequest.current === request;
    readingUrl.current = url;
    editedDuringDiscovery.current = new Set();
    setDiscoveryStatus({ text: "Reading the discovery document…" });
    const fail = (text: string) => {
      if (latest()) setDiscoveryStatus({ text, error: true });
    };
    try {
      const found = await discover.mutateAsync({ params: { orgName }, body: { url } });
      if (!latest()) return;
      // An endpoint typed while the document was being read is the user's, and is kept; one an
      // earlier discovery filled in that this document leaves out is cleared.
      const { patch, filled, cleared } = discoveredEndpoints(
        found,
        values.managedBy,
        editedDuringDiscovery.current,
        discoveredValues.current,
        values,
      );
      discoveredValues.current = Object.fromEntries(
        Object.entries(patch).filter(([, v]) => v),
      ) as typeof patch;
      // Applied before the outcome is reported, so clears hold even when this document fills in
      // nothing, those of fields hidden for this kind of identity provider included. An updater, so
      // fields typed while the document was being read are kept.
      if (Object.keys(patch).length) setValues((prev) => ({ ...prev, ...patch }));
      const clearedNote = cleared.length
        ? ` Cleared the ${cleared.join(", ")} ${cleared.length === 1 ? "endpoint" : "endpoints"} the previous URL filled in.`
        : "";
      if (!discoveredEndpoints(found, values.managedBy).filled.length) {
        fail(DISCOVERY_FAILED + clearedNote);
        return;
      }
      if (!filled.length) {
        setDiscoveryStatus({ text: "Kept the endpoints you entered." + clearedNote });
        return;
      }
      for (const field of Object.keys(patch) as Array<keyof typeof patch>) {
        setFieldError(field, undefined);
      }
      setDiscoveryStatus({
        text:
          `Filled in the ${filled.join(", ")}` +
          (filled.length === 1 ? " endpoint. Check it" : " endpoints. Check them") +
          " before adding the identity provider." +
          clearedNote,
      });
    } catch (error) {
      fail(extractServerErrorMessage(error) ?? DISCOVERY_FAILED);
    } finally {
      if (latest()) readingUrl.current = "";
    }
  };
  // The delayed call reads the latest fetchEndpoints, which closes over the current type.
  const fetchEndpointsRef = useRef(fetchEndpoints);
  useEffect(() => {
    fetchEndpointsRef.current = fetchEndpoints;
  });
  const discoverTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const discoverSoon = (url: string, delay = DISCOVERY_DEBOUNCE_MS) => {
    clearTimeout(discoverTimer.current);
    discoverTimer.current = setTimeout(() => void fetchEndpointsRef.current(url), delay);
  };
  useEffect(() => () => clearTimeout(discoverTimer.current), []);

  // Space or Enter adds the typed scope; Backspace on an empty input removes the last one.
  const addScope = (raw: string) => {
    const scope = raw.trim();
    setScopeInput("");
    if (scope && !values.scopes.includes(scope)) change({ scopes: [...values.scopes, scope] });
  };

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault();
    if (!validateForm(values)) return;
    try {
      if (stored) {
        await update.mutateAsync({
          params: { orgName, idpId: stored.id },
          body: toUpdateRequest(values, stored),
        });
        allowNavigation(() => navigate(returnTo));
        return;
      }
      const created = await create.mutateAsync({
        params: { orgName },
        body: toCreateRequest(values),
      });
      // Back to where the add page was opened, unless the opener asked for the new one.
      const createdPath = generatePath(
        absoluteRouteMap.children.org.children.idps.children.view.path,
        { orgId: orgName, idpId: created.id },
      );
      allowNavigation(() => navigate(openCreated ? createdPath : returnTo));
    } catch {
      // Shown above the form from the mutation's error.
    }
  };

  const handleCancel = () => allowNavigation(() => navigate(returnTo));

  // A new type offers its own grants: only the chosen ones it also offers are kept.
  const chooseProvider = (type: string) => {
    const offered = offeredProviders.find((p) => p.type === type)?.grantTypes ?? [];
    change({
      type,
      supportedGrantTypes: values.supportedGrantTypes.filter((g) =>
        offered.some((o) => o.value === g),
      ),
    });
  };

  const toggleGrant = (grant: string, on: boolean) =>
    change({
      supportedGrantTypes: on
        ? grantOptions
            .map((o) => o.value)
            .filter((g) => g === grant || values.supportedGrantTypes.includes(g))
        : values.supportedGrantTypes.filter((g) => g !== grant),
    });

  // A render helper, not a component, so inputs keep focus across renders.
  const textField = (
    field: TextFieldName,
    label: string,
    options: {
      placeholder: string;
      /** Left out where the limit is in characters a native maxlength would count differently. */
      maxLength?: number;
      helperText?: string;
      optional?: boolean;
      secret?: boolean;
      multiline?: boolean;
    },
  ) => (
    <TextInput
      id={`identity-provider-${field}`}
      multiline={options.multiline}
      minRows={options.multiline ? 2 : undefined}
      label={options.optional ? `${label} (optional)` : label}
      size="small"
      value={values[field]}
      onChange={(e) => change({ [field]: e.target.value } as Partial<IdpFormValues>)}
      placeholder={options.placeholder}
      maxLength={options.maxLength}
      hideCharacterCount={
        options.maxLength === undefined || values[field].length < options.maxLength
      }
      error={Boolean(errors[field])}
      helperText={errors[field] ?? options.helperText}
      disabled={save.isPending}
      type={options.secret ? "password" : "text"}
      showPasswordToggle={options.secret}
      autoComplete={options.secret ? "new-password" : "off"}
    />
  );

  const secretField = (
    field: "clientSecret" | "password" | "apiKey",
    label: string,
    size: typeof SHORT | typeof LONG = SHORT,
  ) => (
    <Grid size={size}>
      {textField(field, label, {
        maxLength: IDP_LIMITS.secret,
        secret: true,
        optional: secretHeld,
        placeholder: secretHeld ? KEEP_SECRET_PLACEHOLDER : `Enter the ${label.toLowerCase()}`,
      })}
    </Grid>
  );

  const saveError = save.error
    ? (extractServerErrorMessage(save.error) ?? "Failed to save the identity provider.")
    : null;

  return (
    <Box component="form" onSubmit={handleSubmit} noValidate>
      <Stack spacing={3}>
        {saveError && <Alert severity="error">{saveError}</Alert>}

        <Grid container spacing={2.5}>
          <Grid size={SHORT}>
            {/* No native maxlength: it counts UTF-16 units, where the limit is in characters. */}
            {textField("displayName", "Name", { placeholder: "e.g. Production" })}
          </Grid>
          <FormGridSpacer columns={8} />

          {/* Settled at creation, so editing states it rather than asking again. */}
          {!isEdit && (
            <>
              <Grid size={LONG}>
                <FormControl fullWidth>
                  <FormLabel id="identity-provider-type-label">
                    Where Are OAuth2 Applications Managed?
                  </FormLabel>
                  <Box role="radiogroup" aria-labelledby="identity-provider-type-label" sx={selectionGridSx(2)}>
                    {IDP_MANAGED_OPTIONS.map(({ value, label, description }) => {
                      const Icon = TYPE_ICONS[value];
                      return (
                        <SelectionCard
                          key={value}
                          icon={<Icon size={18} />}
                          title={label}
                          description={description}
                          fullDescription={description}
                          selected={values.managedBy === value}
                          onSelect={() => change({ managedBy: value })}
                          disabled={save.isPending}
                        />
                      );
                    })}
                  </Box>
                </FormControl>
              </Grid>
              <FormGridSpacer />
            </>
          )}
          {isEdit && (
            <>
              <Grid size={SHORT}>
                <TextInput
                  id="identity-provider-type"
                  label="OAuth2 Applications"
                  size="small"
                  value={registering ? "Managed in the platform" : "Managed in the identity server"}
                  disabled
                  helperText={
                    registering
                      ? "Fixed at creation."
                      : "Applications are created in the identity server and imported here. Fixed at " +
                        "creation — add a new identity provider to register keys from the platform."
                  }
                />
              </Grid>
              <FormGridSpacer columns={8} />
            </>
          )}

          {registering && (
            <>
              <Grid size={SHORT}>
                <TextInput
                  select
                  id="identity-provider-provider"
                  label="Identity Provider Type"
                  size="small"
                  value={values.type}
                  onChange={(e) => chooseProvider(e.target.value)}
                  disabled={isEdit || save.isPending}
                  error={Boolean(errors.type)}
                  helperText={errors.type}
                >
                  {offeredProviders.map((p) => (
                    <MenuItem key={p.type} value={p.type}>
                      {p.displayName}
                    </MenuItem>
                  ))}
                </TextInput>
              </Grid>
              <FormGridSpacer columns={8} />
            </>
          )}

          {/* Add only: on edit the endpoints are settled, and re-reading them would
              overwrite a value corrected by hand. */}
          {!isEdit && (
            <>
              <Grid size={LONG}>
                <TextInput
                  id="identity-provider-discovery-url"
                  label="Discovery URL (optional)"
                  size="small"
                  value={discoveryUrl}
                  onChange={(e) => {
                    setDiscoveryUrl(e.target.value);
                    setDiscoveryStatus(null);
                    // Retires a read in flight for the old URL.
                    discoveryRequest.current += 1;
                    readingUrl.current = "";
                    discoverSoon(e.target.value.trim());
                  }}
                  onKeyDown={(e) => {
                    // Enter reads the URL now rather than submitting the form.
                    if (e.key === "Enter") {
                      e.preventDefault();
                      discoverSoon(discoveryUrl.trim(), 0);
                    }
                  }}
                  placeholder="https://idp.example.com/oauth2/token/.well-known/openid-configuration"
                  maxLength={IDP_LIMITS.url}
                  hideCharacterCount={discoveryUrl.length < IDP_LIMITS.url}
                  disabled={save.isPending}
                  error={Boolean(discoveryStatus?.error)}
                  helperText={discoveryStatus?.text ?? DISCOVERY_HINT}
                  slotProps={{
                    input: {
                      endAdornment: discover.isPending ? (
                        <InputAdornment position="end">
                          <CircularProgress size={16} aria-label="Reading the discovery document" />
                        </InputAdornment>
                      ) : undefined,
                    },
                  }}
                />
              </Grid>
              <FormGridSpacer />
            </>
          )}

          <Grid size={LONG}>
            {textField("tokenEndpoint", "Token Endpoint", {
              placeholder: "https://idp.example.com/oauth2/token",
              maxLength: IDP_LIMITS.url,
            })}
          </Grid>
          <FormGridSpacer />

          {/* Platform managed only, as on the API Portal. */}
          {registering && (
            <>
              <Grid size={LONG}>
                {textField("authorizationEndpoint", "Authorization Endpoint", {
                  optional: true,
                  placeholder: "https://idp.example.com/oauth2/authorize",
                  maxLength: IDP_LIMITS.url,
                })}
              </Grid>
              <FormGridSpacer />

              <Grid size={LONG}>
                {textField("registrationEndpoint", "Registration Endpoint", {
                  placeholder: "https://idp.example.com/oauth2/dcr/register",
                  maxLength: IDP_LIMITS.url,
                })}
              </Grid>
              <FormGridSpacer />

              {grantOptions.length > 0 && (
                <>
                  <Grid size={LONG}>
                    <FormControl component="fieldset" fullWidth>
                      <FormLabel component="legend">Grant Types Developers May Use (optional)</FormLabel>
                      <FormGroup row>
                        {grantOptions.map((o) => (
                          <FormControlLabel
                            key={o.value}
                            label={o.label}
                            control={
                              <Checkbox
                                size="small"
                                checked={values.supportedGrantTypes.includes(o.value)}
                                onChange={(_, on) => toggleGrant(o.value, on)}
                                disabled={save.isPending}
                              />
                            }
                          />
                        ))}
                      </FormGroup>
                      <FormHelperText>
                        Leave all clear to allow every grant type this identity provider supports.
                      </FormHelperText>
                    </FormControl>
                  </Grid>
                  <FormGridSpacer />
                </>
              )}

              <Grid size={SHORT}>
                <TextInput
                  select
                  id="identity-provider-auth-method"
                  label="How the Platform Authenticates to It"
                  size="small"
                  value={values.authMethod}
                  onChange={(e) => change({ authMethod: e.target.value as IdpAuthMethod })}
                  disabled={save.isPending}
                >
                  {AUTH_METHODS.map((m) => (
                    <MenuItem key={m.value} value={m.value}>
                      {m.label}
                    </MenuItem>
                  ))}
                </TextInput>
              </Grid>
              <FormGridSpacer columns={8} />

              {values.authMethod === "client_credentials" && (
                <>
                  <Grid size={SHORT}>
                    {textField("clientId", "Client ID", {
                      placeholder: "e.g. amp-provisioner",
                      maxLength: IDP_LIMITS.clientId,
                    })}
                  </Grid>
                  {secretField("clientSecret", "Client Secret")}
                  <FormGridSpacer />
                  <Grid size={LONG}>
                    <FormControl fullWidth>
                      <FormLabel htmlFor="identity-provider-scopes">Scopes (optional)</FormLabel>
                      <Autocomplete
                        id="identity-provider-scopes"
                        multiple
                        freeSolo
                        options={[]}
                        value={values.scopes}
                        inputValue={scopeInput}
                        disabled={save.isPending}
                        onChange={(_, scopes) => change({ scopes: scopes as string[] })}
                        onInputChange={(_, input, reason) => {
                          if (reason === "input" && /\s$/.test(input)) addScope(input);
                          else setScopeInput(reason === "reset" ? "" : input);
                        }}
                        renderValue={(scopes, getItemProps) =>
                          scopes.map((scope, index) => {
                            const { key, ...itemProps } = getItemProps({ index });
                            return <Chip key={key} label={scope} size="small" {...itemProps} />;
                          })
                        }
                        renderInput={(params) => (
                          <TextField
                            {...params}
                            size="small"
                            placeholder="e.g. internal_client_management"
                            helperText="Requested when minting the provisioning token. Press space or Enter to add; Backspace removes the last scope."
                          />
                        )}
                      />
                    </FormControl>
                  </Grid>
                  <FormGridSpacer />
                  <Grid size={LONG}>
                    {textField("resource", "Resource Indicator", {
                      optional: true,
                      placeholder: "https://idp.example.com/api",
                      maxLength: IDP_LIMITS.url,
                      helperText: "RFC 8707. Some identity providers will not issue a usable token without it.",
                    })}
                  </Grid>
                  <FormGridSpacer />
                </>
              )}

              {values.authMethod === "basic" && (
                <>
                  <Grid size={SHORT}>
                    {textField("username", "Username", {
                      placeholder: "e.g. admin",
                      maxLength: IDP_LIMITS.username,
                    })}
                  </Grid>
                  {secretField("password", "Password")}
                  <FormGridSpacer />
                </>
              )}

              {values.authMethod === "api_key" && (
                <>
                  <Grid size={SHORT}>
                    {textField("headerName", "Header Name", {
                      optional: true,
                      placeholder: "Authorization",
                      maxLength: IDP_LIMITS.headerName,
                      helperText: "Where the key is sent. Defaults to Authorization.",
                    })}
                  </Grid>
                  <Grid size={SHORT}>
                    {textField("scheme", "Scheme", {
                      optional: true,
                      placeholder: "Bearer",
                      maxLength: IDP_LIMITS.scheme,
                      helperText: "The word before the key. Leave blank to send the key on its own.",
                    })}
                  </Grid>
                  <FormGridSpacer />
                  {secretField("apiKey", "API Key", LONG)}
                  <FormGridSpacer />
                </>
              )}
            </>
          )}
        </Grid>

        <Stack direction="row" spacing={1} justifyContent="flex-start">
          <Button variant="outlined" onClick={handleCancel} disabled={save.isPending}>
            Cancel
          </Button>
          <Button type="submit" variant="contained" disabled={!isValid || save.isPending}>
            {save.isPending ? "Saving…" : isEdit ? "Save changes" : "Add identity provider"}
          </Button>
        </Stack>
      </Stack>
    </Box>
  );
}
