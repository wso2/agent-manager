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
  Collapse,
  FormControl,
  FormControlLabel,
  FormGroup,
  FormHelperText,
  FormLabel,
  Grid,
  InputAdornment,
  MenuItem,
  Radio,
  RadioGroup,
  Stack,
  TextField,
} from "@wso2/oxygen-ui";
import { AppWindow, Fingerprint } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useNavigate } from "react-router-dom";
import {
  extractServerErrorMessage,
  useCreateIdentityProvider,
  useDiscoverIdentityProviderEndpoints,
  useUpdateIdentityProvider,
} from "@agent-management-platform/api-client";
import {
  createWithFreeName,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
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
  type IdentityProvider,
  type IdentityProviderAuthMethod,
  type IdentityProviderConfiguration,
} from "@agent-management-platform/types";
import {
  AUTH_METHODS,
  discoveredEndpoints,
  initialValues,
  IDENTITY_PROVIDER_MANAGED_OPTIONS,
  type IdentityProviderManagedBy,
  credentialEndpointMoved,
  isSecretHeld,
  typeOptions,
  IDENTITY_PROVIDER_LIMITS,
  toCreateRequest,
  identityProviderFormSchema,
  toUpdateRequest,
  type IdentityProviderFormValues,
} from "../form/identityProviderForm";

const SHORT = { xs: 12, md: 6, xl: 4 } as const;
const LONG = { xs: 12, xl: 8 } as const;

const TYPE_ICONS: Record<IdentityProviderManagedBy, typeof AppWindow> = {
  "platform-managed": AppWindow,
  "externally-managed": Fingerprint,
};

const DISCOVERY_HINT =
  "Reads the identity server's discovery document and fills in the endpoints and issuer below. You " +
  "can still edit them; the URL isn't saved.";

/** How long a section takes to open or close: no motion for someone who asked for less. */
const collapseTimeout = (): number | "auto" =>
  typeof window !== "undefined" && window.matchMedia?.("(prefers-reduced-motion: reduce)").matches
    ? 0
    : "auto";
const DISCOVERY_FAILED = "The discovery document could not be read from that URL.";
/** How long the discovery URL must stop changing before it is read, as for MCP server URLs. */
const DISCOVERY_DEBOUNCE_MS = 600;

const KEEP_SECRET_PLACEHOLDER = "Leave blank to keep the stored secret";

type TextFieldName = {
  [K in keyof IdentityProviderFormValues]: IdentityProviderFormValues[K] extends string ? K : never;
}[keyof IdentityProviderFormValues];

export interface IdentityProviderFormProps {
  orgName: string;
  types: IdentityProviderConfiguration[];
  /** The identity provider being edited; absent when adding one. */
  stored?: IdentityProvider;
  /** Where Cancel and a successful save go. */
  returnTo: string;
}

/**
 * Adds or edits an identity provider. Secrets are write-only: the form never shows them, and on
 * edit a blank one keeps the stored value. A new identity provider's page opens once it is added.
 */
export function IdentityProviderForm({
  orgName,
  types,
  stored,
  returnTo,
}: IdentityProviderFormProps) {
  const navigate = useNavigate();
  const openCreated = useOpenCreated();
  const isEdit = Boolean(stored);
  const [values, setValues] = useState<IdentityProviderFormValues>(() =>
    initialValues(types, stored),
  );
  const [initialSnapshot] = useState(() => JSON.stringify(values));

  const schema = useMemo(
    () => identityProviderFormSchema(stored?.provisioning, stored?.tokenEndpoint),
    [stored],
  );
  const { errors, validateField, validateForm, setFieldError } = useFormValidation(schema);
  const motion = collapseTimeout();

  const create = useCreateIdentityProvider();
  const update = useUpdateIdentityProvider();
  const save = isEdit ? update : create;
  const discover = useDiscoverIdentityProviderEndpoints();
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
  const editedDuringDiscovery = useRef(new Set<keyof IdentityProviderFormValues>());
  const [scopeInput, setScopeInput] = useState("");
  const [claimInput, setClaimInput] = useState("");
  // A scope or claim typed but not yet added is a change too: leaving would lose it.
  const pendingScope = scopeInput.trim();
  const pendingClaim = claimInput.trim();
  const isDirty =
    JSON.stringify(values) !== initialSnapshot ||
    (pendingScope !== "" && !values.scopes.includes(pendingScope)) ||
    (pendingClaim !== "" && values.agentIdEnabled && !values.agentIdClaims.includes(pendingClaim));
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);

  const offeredTypes = useMemo(() => {
    const offered = typeOptions(types);
    // A stored type this build no longer ships still shows (the field is locked on edit).
    if (values.type && !offered.some((p) => p.type === values.type)) {
      return [...offered, { type: values.type, displayName: values.type, grantTypes: [] }];
    }
    return offered;
  }, [types, values.type]);
  const grantOptions =
    offeredTypes.find((p) => p.type === values.type)?.grantTypes ?? [];
  const registering = values.managedBy === "platform-managed";
  // A stored secret is not kept once an endpoint it reaches moves to another server.
  const endpointMoved = credentialEndpointMoved(
    stored?.provisioning,
    stored?.tokenEndpoint,
    values,
  );
  const secretHeld = isSecretHeld(stored?.provisioning, values.authMethod, endpointMoved);
  const secretMoved =
    endpointMoved && isSecretHeld(stored?.provisioning, values.authMethod);
  const change = (patch: Partial<IdentityProviderFormValues>) => {
    const next = { ...values, ...patch };
    setValues(next);
    for (const field of Object.keys(patch) as Array<keyof IdentityProviderFormValues>) {
      editedDuringDiscovery.current.add(field);
    }
    // Re-check the fields whose value this change altered, so others stay quiet (a new type
    // passes the grant types along unchanged, and must not flag them), and every field
    // already showing an error, which another field may have settled ("All grant types"
    // settles "Choose at least one grant type").
    const recheck = new Set([
      ...(Object.keys(patch) as Array<keyof IdentityProviderFormValues>).filter(
        (f) => JSON.stringify(next[f]) !== JSON.stringify(values[f]),
      ),
      ...(Object.keys(errors) as Array<keyof IdentityProviderFormValues>).filter((f) => errors[f]),
    ]);
    for (const field of recheck) {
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
        ? ` Cleared the ${cleared.join(", ")} the previous URL filled in.`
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
          `Filled in the ${filled.join(", ")}.` +
          (filled.length === 1 ? " Check it" : " Check them") +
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

  // As addScope, for the claim names agents are identified by.
  const addClaim = (raw: string) => {
    const claim = raw.trim();
    setClaimInput("");
    if (claim && !values.agentIdClaims.includes(claim)) {
      change({ agentIdClaims: [...values.agentIdClaims, claim] });
    }
  };

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault();
    // A scope or claim still being typed is sent too: this handler sees the values from before
    // the blur that adds it.
    const pending = scopeInput.trim();
    const pendingClaimName = values.agentIdEnabled ? claimInput.trim() : "";
    let submitted = values;
    if (pending && !values.scopes.includes(pending)) {
      submitted = { ...submitted, scopes: [...submitted.scopes, pending] };
    }
    if (pendingClaimName && !values.agentIdClaims.includes(pendingClaimName)) {
      submitted = { ...submitted, agentIdClaims: [...submitted.agentIdClaims, pendingClaimName] };
    }
    if (submitted !== values) {
      setScopeInput("");
      setClaimInput("");
      setValues(submitted);
    }
    if (!validateForm(submitted)) return;
    try {
      if (stored) {
        await update.mutateAsync({
          params: { orgName, identityProviderId: stored.id },
          body: toUpdateRequest(submitted, stored),
        });
        allowNavigation(() => navigate(returnTo));
        return;
      }
      // The handle comes from the name, which another identity provider may already have.
      const request = toCreateRequest(submitted);
      const created = await createWithFreeName(
        request.id,
        IDENTITY_PROVIDER_LIMITS.displayName,
        (id) => create.mutateAsync({ params: { orgName }, body: { ...request, id } }),
      );
      // Back to where the add page was opened, unless the opener asked for the new one.
      const createdPath = generatePath(
        absoluteRouteMap.children.org.children.idps.children.view.path,
        { orgId: orgName, identityProviderId: created.id },
      );
      allowNavigation(() => navigate(openCreated ? createdPath : returnTo));
    } catch {
      // Shown above the form from the mutation's error.
    }
  };

  const handleCancel = () => allowNavigation(() => navigate(returnTo));

  // A new type offers its own grants: only the chosen ones it also offers are kept.
  const chooseType = (type: string) => {
    const offered = offeredTypes.find((p) => p.type === type)?.grantTypes ?? [];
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
      onChange={(e) => change({ [field]: e.target.value } as Partial<IdentityProviderFormValues>)}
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
        maxLength: IDENTITY_PROVIDER_LIMITS.secret,
        secret: true,
        optional: secretHeld,
        placeholder: secretHeld ? KEEP_SECRET_PLACEHOLDER : `Enter the ${label.toLowerCase()}`,
        helperText: secretMoved
          ? "An endpoint is on another server now: enter the secret again to send it there."
          : undefined,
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

        {/* Stacked grids rather than one: a section that comes and goes is a Collapse, which
            cannot sit among grid items without leaving a gap behind. */}
        <Box>
          <Grid container spacing={2.5}>
            <Grid size={SHORT}>
              {/* No native maxlength: it counts UTF-16 units, where the limit is in characters. */}
              {textField("displayName", "Name", { placeholder: "e.g. Production" })}
            </Grid>
            <FormGridSpacer columns={8} />
            <Grid size={LONG}>
              {/* Shown to developers choosing an identity provider for their clients. */}
              {textField("description", "Description", {
                placeholder: "e.g. The production tenant, for customer-facing applications",
                optional: true,
                multiline: true,
              })}
            </Grid>
            <FormGridSpacer />

            {/* Settled at creation, so editing states it rather than asking again. */}
            {!isEdit ? (
              <>
                <Grid size={LONG}>
                  <FormControl fullWidth>
                    <FormLabel id="identity-provider-managedBy-label" focused={false}>
                      OAuth2 Clients Are Managed In
                    </FormLabel>
                  <Box role="radiogroup" aria-labelledby="identity-provider-managedBy-label" sx={selectionGridSx(2)}>
                    {IDENTITY_PROVIDER_MANAGED_OPTIONS.map(({ value, label, description }) => {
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
            ) : (
              <>
                <Grid size={SHORT}>
                  <TextInput
                    id="identity-provider-managedBy"
                    label="OAuth2 Clients"
                    size="small"
                    value={registering ? "Managed in the platform" : "Managed in the identity server"}
                    disabled
                    helperText={
                      registering
                        ? "Fixed at creation."
                        : "Created in the identity server and imported here. Fixed at creation: " +
                          "add another identity provider to create clients from the platform."
                    }
                  />
                </Grid>
                <FormGridSpacer columns={8} />
              </>
            )}
          </Grid>

          <Collapse in={registering} timeout={motion} unmountOnExit>
            <Grid container spacing={2.5} sx={{ pt: 2.5 }}>
              <Grid size={SHORT}>
                <TextInput
                  select
                  id="identity-provider-type"
                  label="Identity Provider Type"
                  size="small"
                  value={values.type}
                  onChange={(e) => chooseType(e.target.value)}
                  disabled={isEdit || save.isPending}
                  error={Boolean(errors.type)}
                  helperText={errors.type}
                >
                  {offeredTypes.map((p) => (
                    <MenuItem key={p.type} value={p.type}>
                      {p.displayName}
                    </MenuItem>
                  ))}
                </TextInput>
              </Grid>
              <FormGridSpacer columns={8} />
            </Grid>
          </Collapse>

          <Grid container spacing={2.5} sx={{ pt: 2.5 }}>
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
                  maxLength={IDENTITY_PROVIDER_LIMITS.url}
                  hideCharacterCount={discoveryUrl.length < IDENTITY_PROVIDER_LIMITS.url}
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
                placeholder: "e.g. https://idp.example.com/oauth2/token",
                maxLength: IDENTITY_PROVIDER_LIMITS.url,
              })}
            </Grid>
            <FormGridSpacer />
            <Grid size={LONG}>
              {textField("issuer", "Issuer", {
                optional: true,
                placeholder: "e.g. https://idp.example.com/oauth2/token",
                maxLength: IDENTITY_PROVIDER_LIMITS.url,
                helperText:
                  "The iss claim of its tokens. Agents' OAuth security lists identity providers with an issuer.",
              })}
            </Grid>
            <FormGridSpacer />
            <Grid size={LONG}>
              {textField("jwksUri", "JWKS URI", {
                optional: true,
                placeholder: "e.g. https://idp.example.com/oauth2/jwks",
                maxLength: IDENTITY_PROVIDER_LIMITS.url,
                helperText: "Where the keys that sign its tokens are published, for gateways to fetch.",
              })}
              <Collapse in={Boolean(values.jwksUri.trim())} timeout={motion} unmountOnExit>
                <FormControlLabel
                  label="Skip TLS verification when fetching the JWKS"
                  control={
                    <Checkbox
                      size="small"
                      checked={values.jwksSkipTlsVerify}
                      onChange={(_, on) => change({ jwksSkipTlsVerify: on })}
                      disabled={save.isPending}
                    />
                  }
                />
              </Collapse>
            </Grid>
            <FormGridSpacer />
            <Grid size={LONG}>
              <FormControlLabel
                label="Use this identity provider for agent identity"
                control={
                  <Checkbox
                    size="small"
                    checked={values.agentIdEnabled}
                    onChange={(_, on) => change({ agentIdEnabled: on })}
                    disabled={save.isPending}
                  />
                }
              />
              <FormHelperText sx={{ mt: 0, ml: 4 }}>
                Agents take their identity from tokens this identity provider issues. It needs an
                issuer.
              </FormHelperText>
              <Collapse in={values.agentIdEnabled} timeout={motion} unmountOnExit>
                <FormControl fullWidth sx={{ pt: 1.5 }} error={Boolean(errors.agentIdClaims)}>
                  <FormLabel htmlFor="identity-provider-agent-id-claims" focused={false}>
                    Claims that identify an agent
                  </FormLabel>
                  <Autocomplete
                    id="identity-provider-agent-id-claims"
                    multiple
                    freeSolo
                    options={[]}
                    value={values.agentIdClaims}
                    inputValue={claimInput}
                    disabled={save.isPending}
                    onChange={(_, claims) => change({ agentIdClaims: claims as string[] })}
                    onBlur={() => addClaim(claimInput)}
                    onInputChange={(_, input, reason) => {
                      if (reason === "input" && /\s$/.test(input)) addClaim(input);
                      else setClaimInput(reason === "reset" ? "" : input);
                    }}
                    renderValue={(claims, getItemProps) =>
                      claims.map((claim, index) => {
                        const { key, ...itemProps } = getItemProps({ index });
                        return <Chip key={key} label={claim} size="small" {...itemProps} />;
                      })
                    }
                    renderInput={(params) => (
                      <TextField
                        {...params}
                        size="small"
                        error={Boolean(errors.agentIdClaims)}
                        placeholder="e.g. oid"
                        helperText={
                          errors.agentIdClaims ??
                          "Add oid and tid for Microsoft Entra ID. An agent gives a value for each claim, " +
                            "and its tokens must carry them all. Press space or Enter to add."
                        }
                      />
                    )}
                  />
                </FormControl>
              </Collapse>
            </Grid>
            <FormGridSpacer />
          </Grid>

          {/* Platform managed only, as on the API Portal. */}
          <Collapse in={registering} timeout={motion} unmountOnExit>
            <Grid container spacing={2.5} sx={{ pt: 2.5 }}>
              <Grid size={LONG}>
                {textField("authorizationEndpoint", "Authorization Endpoint", {
                  optional: true,
                  placeholder: "e.g. https://idp.example.com/oauth2/authorize",
                  maxLength: IDENTITY_PROVIDER_LIMITS.url,
                })}
              </Grid>
              <FormGridSpacer />
              <Grid size={LONG}>
                {textField("registrationEndpoint", "Registration Endpoint", {
                  placeholder: "e.g. https://idp.example.com/oauth2/dcr/register",
                  maxLength: IDENTITY_PROVIDER_LIMITS.url,
                })}
              </Grid>
              <FormGridSpacer />

              {grantOptions.length > 0 && (
                <>
                  <Grid size={LONG}>
                    <FormControl component="fieldset" fullWidth>
                      <FormLabel component="legend" focused={false}>Grant Types Developers Can Use</FormLabel>
                      <RadioGroup
                        row
                        value={values.restrictGrantTypes ? "some" : "all"}
                        onChange={(_, v) => change({ restrictGrantTypes: v === "some" })}
                      >
                        <FormControlLabel
                          value="all"
                          label="All grant types"
                          control={<Radio size="small" disabled={save.isPending} />}
                        />
                        <FormControlLabel
                          value="some"
                          label="Only these"
                          control={<Radio size="small" disabled={save.isPending} />}
                        />
                      </RadioGroup>
                      <Collapse in={values.restrictGrantTypes} timeout={motion} unmountOnExit>
                        <FormGroup row sx={{ pt: 1 }}>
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
                      </Collapse>
                      {/* The message turns red, never the label: as TextInput does. */}
                      <FormHelperText error={Boolean(errors.supportedGrantTypes)}>
                        {errors.supportedGrantTypes ??
                          (values.restrictGrantTypes
                            ? "Developers can choose only the grant types ticked here."
                            : "Developers can choose any grant type this identity provider supports.")}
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
                  label="Platform Credential"
                  size="small"
                  value={values.authMethod}
                  onChange={(e) =>
                    change({ authMethod: e.target.value as IdentityProviderAuthMethod })
                  }
                  disabled={save.isPending}
                  helperText="What the platform signs in with to create clients there."
                >
                  {AUTH_METHODS.map((m) => (
                    <MenuItem key={m.value} value={m.value}>
                      {m.label}
                    </MenuItem>
                  ))}
                </TextInput>
              </Grid>
              <FormGridSpacer columns={8} />
            </Grid>

            <Collapse in={values.authMethod === "client_credentials"} timeout={motion} unmountOnExit>
              <Grid container spacing={2.5} sx={{ pt: 2.5 }}>
                <Grid size={SHORT}>
                  {textField("clientId", "Client ID", {
                    placeholder: "e.g. amp-provisioner",
                    maxLength: IDENTITY_PROVIDER_LIMITS.clientId,
                  })}
                </Grid>
                {secretField("clientSecret", "Client Secret")}
                <FormGridSpacer />
                <Grid size={LONG}>
                    <FormControl fullWidth>
                      <FormLabel htmlFor="identity-provider-scopes" focused={false}>Scopes (optional)</FormLabel>
                      <Autocomplete
                        id="identity-provider-scopes"
                        multiple
                        freeSolo
                        options={[]}
                        value={values.scopes}
                        inputValue={scopeInput}
                        disabled={save.isPending}
                        onChange={(_, scopes) => change({ scopes: scopes as string[] })}
                        onBlur={() => addScope(scopeInput)}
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
                    placeholder: "e.g. https://idp.example.com/api",
                    maxLength: IDENTITY_PROVIDER_LIMITS.url,
                    helperText: "Some identity providers issue a usable token only when it names the API it is for.",
                  })}
                </Grid>
                <FormGridSpacer />
              </Grid>
            </Collapse>

            <Collapse in={values.authMethod === "basic"} timeout={motion} unmountOnExit>
              <Grid container spacing={2.5} sx={{ pt: 2.5 }}>
                <Grid size={SHORT}>
                  {textField("username", "Username", {
                    placeholder: "e.g. admin",
                    maxLength: IDENTITY_PROVIDER_LIMITS.username,
                  })}
                </Grid>
                {secretField("password", "Password")}
                <FormGridSpacer />
              </Grid>
            </Collapse>

            <Collapse in={values.authMethod === "api_key"} timeout={motion} unmountOnExit>
              <Grid container spacing={2.5} sx={{ pt: 2.5 }}>
                <Grid size={SHORT}>
                  {textField("headerName", "Header Name", {
                    optional: true,
                    placeholder: "e.g. Authorization",
                    maxLength: IDENTITY_PROVIDER_LIMITS.headerName,
                    helperText: "Where the key is sent. Defaults to Authorization.",
                  })}
                </Grid>
                <Grid size={SHORT}>
                  {textField("scheme", "Scheme", {
                    optional: true,
                    placeholder: "e.g. Bearer",
                    maxLength: IDENTITY_PROVIDER_LIMITS.scheme,
                    helperText: "The word before the key. Leave blank to send the key on its own.",
                  })}
                </Grid>
                <FormGridSpacer />
                {secretField("apiKey", "API Key", LONG)}
                <FormGridSpacer />
              </Grid>
            </Collapse>
          </Collapse>
        </Box>

        <Stack direction="row" spacing={1} justifyContent="flex-start">
          <Button variant="outlined" onClick={handleCancel} disabled={save.isPending}>
            Cancel
          </Button>
          {/* Enabled while invalid: pressing it shows what is missing, field by field. */}
          <Button type="submit" variant="contained" disabled={save.isPending}>
            {save.isPending ? "Saving…" : isEdit ? "Save changes" : "Add identity provider"}
          </Button>
        </Stack>
      </Stack>
    </Box>
  );
}
