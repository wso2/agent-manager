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

import { z } from "zod";
import {
  deriveResourceName,
  validateEndpointUrl,
} from "@agent-management-platform/shared-component";
import {
  INPUT_LIMITS,
  type Idp,
  type IdpAuthMethod,
  type IdpCreateRequest,
  type IdpDiscoveryResponse,
  type IdpConfiguration,
  type IdpProvisioning,
  type IdpProvisioningAuthRequest,
  type IdpProvisioningRequest,
  type IdpUpdateRequest,
  IDP_TYPE_PROVISION,
} from "@agent-management-platform/types";

/** The service's limits (IdentityProviderSpec and its provisioning schemas). */
export const IDP_LIMITS = {
  displayName: INPUT_LIMITS.SHORT_TEXT,
  description: 1024,
  url: INPUT_LIMITS.URL,
  clientId: INPUT_LIMITS.SHORT_TEXT,
  username: INPUT_LIMITS.SHORT_TEXT,
  headerName: INPUT_LIMITS.SHORT_TEXT,
  scheme: 64,
  secret: INPUT_LIMITS.SECRET,
} as const;

/**
 * The form's answer to "OAuth2 clients are managed in". It is not sent: in the identity
 * server means the type is provision, and in the platform means the type the form names.
 */
export type IdpManagedBy = "platform-managed" | "externally-managed";

/** What a fresh form starts on, when this build ships it. */
export const DEFAULT_IDP_PROVIDER = "thunderid";

const formShape = z.object({
  displayName: z.string(),
  description: z.string(),
  managedBy: z.enum(["platform-managed", "externally-managed"]),
  type: z.string(),
  tokenEndpoint: z.string(),
  authorizationEndpoint: z.string(),
  registrationEndpoint: z.string(),
  supportedGrantTypes: z.array(z.string()),
  /** "Only these" grant types rather than all the type offers. */
  restrictGrantTypes: z.boolean(),
  authMethod: z.enum(["client_credentials", "basic", "api_key"]),
  clientId: z.string(),
  clientSecret: z.string(),
  scopes: z.array(z.string()),
  resource: z.string(),
  username: z.string(),
  password: z.string(),
  headerName: z.string(),
  scheme: z.string(),
  apiKey: z.string(),
});

export type IdpFormValues = z.infer<typeof formShape>;
export type IdpFormErrors = Partial<Record<keyof IdpFormValues, string>>;

/** The types the Identity Provider Type field offers, Custom last. */
export function providerOptions(providers: IdpConfiguration[]): IdpConfiguration[] {
  return [...providers].sort((a, b) => Number(a.type === "custom") - Number(b.type === "custom"));
}

/** ThunderID when this build ships it, else the first type. */
export function defaultProvider(providers: IdpConfiguration[]): string {
  const offered = providerOptions(providers);
  return (offered.find((p) => p.type === DEFAULT_IDP_PROVIDER) ?? offered[0])?.type ?? "";
}

/** A type's label: Provision, the settings' display name, or the type itself when unknown. */
export function providerLabel(
  type: string | undefined,
  providers: IdpConfiguration[] | undefined,
): string {
  if (!type) return "";
  // Named as the add form names the choice, so the list and the form agree.
  if (type === IDP_TYPE_PROVISION) return "Identity server managed";
  return providers?.find((p) => p.type === type)?.displayName ?? type;
}

/**
 * The form's answers to "OAuth2 clients are managed in", in plain words.
 */
export const IDP_MANAGED_OPTIONS: Array<{
  value: IdpManagedBy;
  label: string;
  description: string;
}> = [
  {
    value: "platform-managed",
    label: "In the platform",
    description:
      "The platform creates OAuth2 clients on the identity server for developers, and updates " +
      "and deletes them from here.",
  },
  {
    value: "externally-managed",
    label: "In the identity server",
    description:
      "OAuth2 clients are created in the identity server. Developers import them here by client " +
      "ID, and the platform only records them.",
  },
];

/** How the platform can authenticate to an identity provider to register applications. */
export const AUTH_METHODS: Array<{ value: IdpAuthMethod; label: string }> = [
  { value: "client_credentials", label: "Client credentials" },
  { value: "basic", label: "Basic authentication" },
  { value: "api_key", label: "API key" },
];

export function initialValues(providers: IdpConfiguration[], stored?: Idp): IdpFormValues {
  const p = stored?.provisioning;
  return {
    displayName: stored?.displayName ?? "",
    description: stored?.description ?? "",
    managedBy: stored?.type === IDP_TYPE_PROVISION ? "externally-managed" : "platform-managed",
    type: stored ? (stored.type === IDP_TYPE_PROVISION ? "" : stored.type) : defaultProvider(providers),
    tokenEndpoint: stored?.tokenEndpoint ?? "",
    authorizationEndpoint: stored?.authorizationEndpoint ?? "",
    registrationEndpoint: p?.registrationEndpoint ?? "",
    supportedGrantTypes: p?.supportedGrantTypes ?? [],
    restrictGrantTypes: (p?.supportedGrantTypes.length ?? 0) > 0,
    authMethod: p?.authMethod ?? "client_credentials",
    clientId: p?.clientId ?? "",
    scopes: p?.scopes ?? [],
    resource: p?.resource ?? "",
    username: p?.username ?? "",
    headerName: p?.headerName ?? "",
    scheme: p?.scheme ?? "",
    // Secrets are write-only: never filled from the stored identity provider.
    clientSecret: "",
    password: "",
    apiKey: "",
  };
}

/** The form field holding each authentication method's secret. */
export const SECRET_FIELD: Record<IdpAuthMethod, "clientSecret" | "password" | "apiKey"> = {
  client_credentials: "clientSecret",
  basic: "password",
  api_key: "apiKey",
};

/** Whether two URLs share scheme, host and port, as the service compares them. */
function sameOrigin(a: string, b: string): boolean {
  try {
    const x = new URL(a.trim());
    const y = new URL(b.trim());
    // URL drops a default port, so "https://h" and "https://h:443" compare equal.
    return x.protocol === y.protocol && x.hostname === y.hostname && x.port === y.port;
  } catch {
    return a.trim() === b.trim();
  }
}

/**
 * Whether an endpoint the stored secret reaches is on another server than it was saved with:
 * the token endpoint for a client secret (it mints the token sent to the registration endpoint),
 * and the registration endpoint for every method. The service then refuses to keep the secret.
 */
export function credentialEndpointMoved(
  stored: IdpProvisioning | undefined,
  storedTokenEndpoint: string | undefined,
  values: Pick<IdpFormValues, "authMethod" | "tokenEndpoint" | "registrationEndpoint">,
): boolean {
  if (!stored) return false;
  if (!sameOrigin(stored.registrationEndpoint, values.registrationEndpoint)) return true;
  return (
    values.authMethod === "client_credentials" &&
    storedTokenEndpoint !== undefined &&
    !sameOrigin(storedTokenEndpoint, values.tokenEndpoint)
  );
}

/**
 * Whether a blank secret keeps a stored one: only while the authentication method is
 * the one it was stored with, and the endpoints it reaches have not moved to another server.
 */
export function isSecretHeld(
  stored: IdpProvisioning | undefined,
  method: IdpAuthMethod,
  moved = false,
): boolean {
  if (!stored || stored.authMethod !== method || moved) return false;
  switch (method) {
    case "client_credentials":
      return stored.hasClientSecret;
    case "basic":
      return stored.hasPassword;
    case "api_key":
      return stored.hasApiKey;
  }
}

/**
 * Field errors for the values. `stored` is the provisioning of the identity provider being
 * edited, whose secrets may be left blank.
 */
export function validateIdpForm(
  values: IdpFormValues,
  stored?: IdpProvisioning,
  storedTokenEndpoint?: string,
): IdpFormErrors {
  const errors: IdpFormErrors = {};
  const required = (field: keyof IdpFormValues, label: string) => {
    const value = values[field];
    if (typeof value === "string" && !value.trim()) errors[field] = `${label} is required`;
  };
  const url = (field: keyof IdpFormValues, label: string, optional = false) => {
    const value = values[field] as string;
    if (optional && !value.trim()) return;
    const error = validateEndpointUrl(value, { requiredMessage: `${label} is required` });
    if (error) errors[field] = error;
  };

  required("displayName", "Name");
  // Counted in characters (code points), as the service counts them, not UTF-16 units.
  if ([...values.displayName.trim()].length > IDP_LIMITS.displayName) {
    errors.displayName = `Name must be at most ${IDP_LIMITS.displayName} characters`;
  }
  if ([...values.description.trim()].length > IDP_LIMITS.description) {
    errors.description = `Description must be at most ${IDP_LIMITS.description} characters`;
  }
  url("tokenEndpoint", "Token endpoint");
  if (values.managedBy === "externally-managed") return errors;

  url("authorizationEndpoint", "Authorization endpoint", true);

  if (!values.type) {
    errors.type = "Choose an identity provider type to let the platform register OAuth2 clients.";
  }
  const registration = validateEndpointUrl(values.registrationEndpoint, {
    requiredMessage: "Registration endpoint is required to let the platform register OAuth2 clients.",
  });
  if (registration) errors.registrationEndpoint = registration;
  if (values.restrictGrantTypes && values.supportedGrantTypes.length === 0) {
    errors.supportedGrantTypes = "Choose at least one grant type, or allow all of them.";
  }
  const secretHeld = isSecretHeld(
    stored,
    values.authMethod,
    credentialEndpointMoved(stored, storedTokenEndpoint, values),
  );
  switch (values.authMethod) {
    case "client_credentials":
      if (!values.clientId.trim()) {
        errors.clientId = "Client ID is required to let the platform register OAuth2 clients.";
      }
      if (!secretHeld) required("clientSecret", "Client secret");
      break;
    case "basic":
      if (!values.username.trim()) {
        errors.username = "Username is required to let the platform register OAuth2 clients.";
      }
      if (!secretHeld) required("password", "Password");
      break;
    case "api_key":
      if (!secretHeld) required("apiKey", "API key");
      break;
  }
  return errors;
}

/** The form's schema for `useFormValidation`; every rule is in `validateIdpForm`. */
export const idpFormSchema = (stored?: IdpProvisioning, storedTokenEndpoint?: string) =>
  formShape.superRefine((values, ctx) => {
    const errors = validateIdpForm(values, stored, storedTokenEndpoint);
    for (const [field, message] of Object.entries(errors)) {
      ctx.addIssue({ code: "custom", path: [field], message });
    }
  });

const optional = (value: string) => value.trim() || undefined;
/** A secret is sent exactly as typed; only an empty one is left out, to keep the stored one. */
const optionalSecret = (value: string) => (value === "" ? undefined : value);

/** Only the selected method's fields; a blank secret is left out so the stored one is kept. */
function toAuthRequest(values: IdpFormValues): IdpProvisioningAuthRequest {
  const auth: IdpProvisioningAuthRequest = { method: values.authMethod };
  switch (values.authMethod) {
    case "client_credentials":
      auth.clientId = values.clientId.trim();
      auth.clientSecret = optionalSecret(values.clientSecret);
      if (values.scopes.length) auth.scopes = values.scopes;
      auth.resource = optional(values.resource);
      break;
    case "basic":
      auth.username = values.username.trim();
      auth.password = optionalSecret(values.password);
      break;
    case "api_key":
      auth.headerName = optional(values.headerName);
      auth.scheme = optional(values.scheme);
      auth.apiKey = optionalSecret(values.apiKey);
      break;
  }
  return auth;
}

function toProvisioningRequest(values: IdpFormValues): IdpProvisioningRequest {
  return {
    registrationEndpoint: values.registrationEndpoint.trim(),
    auth: toAuthRequest(values),
    // Left out, every grant the type offers is allowed.
    supportedGrantTypes:
      values.restrictGrantTypes && values.supportedGrantTypes.length
        ? values.supportedGrantTypes
        : undefined,
  };
}

/** Handles the service reserves: /identity-providers/discover is its discovery route. */
const RESERVED_IDP_HANDLES = ["discover"];

/**
 * The handle (metadata.name) a new identity provider gets from its name; a generated one
 * when the name has no letters or digits, so two such identity providers do not collide.
 */
export const idpHandle = (displayName: string): string => {
  const derived = deriveResourceName(displayName, IDP_LIMITS.displayName);
  if (!derived) return `identity-provider-${Math.random().toString(36).slice(2, 10)}`;
  // A handle the service keeps for its own route gets a suffix, so such a name can still be saved.
  return RESERVED_IDP_HANDLES.includes(derived) ? `${derived}-idp` : derived;
};

/** The spec both create and update send. The type is fixed after creation. */
function toSpec(values: IdpFormValues): IdpUpdateRequest {
  const platform = values.managedBy === "platform-managed";
  return {
    displayName: values.displayName.trim(),
    description: optional(values.description),
    type: platform ? values.type : IDP_TYPE_PROVISION,
    tokenEndpoint: values.tokenEndpoint.trim(),
    authorizationEndpoint: platform ? optional(values.authorizationEndpoint) : undefined,
    provisioning: platform ? toProvisioningRequest(values) : undefined,
  };
}

export function toCreateRequest(values: IdpFormValues): IdpCreateRequest {
  return { id: idpHandle(values.displayName), ...toSpec(values) };
}

/** The edit form's update, on the stored type. */
export function toUpdateRequest(values: IdpFormValues, stored: Idp): IdpUpdateRequest {
  const provision = stored.type === IDP_TYPE_PROVISION;
  return toSpec({
    ...values,
    managedBy: provision ? "externally-managed" : "platform-managed",
    type: provision ? "" : stored.type,
  });
}

const DISCOVERED_FIELDS = [
  { field: "tokenEndpoint", label: "token", platformOnly: false },
  { field: "authorizationEndpoint", label: "authorization", platformOnly: true },
  { field: "registrationEndpoint", label: "registration", platformOnly: true },
] as const;

export type DiscoveredEndpoints = Partial<
  Pick<IdpFormValues, "tokenEndpoint" | "authorizationEndpoint" | "registrationEndpoint">
>;

/**
 * The endpoints a discovery document declared, as a patch for the form: one it leaves
 * out keeps what was typed. `filled` names those the form shows for `managedBy`.
 *
 * `previous` is what the last discovery filled in and `current` the form's values: an endpoint
 * this document leaves out that still holds a previous discovery's value is cleared, so a form
 * never mixes endpoints from two identity providers. `cleared` names those.
 */
export function discoveredEndpoints(
  found: IdpDiscoveryResponse,
  managedBy: IdpManagedBy,
  keep: ReadonlySet<string> = new Set(),
  previous: DiscoveredEndpoints = {},
  current: Partial<Record<keyof DiscoveredEndpoints, string>> = {},
): { patch: DiscoveredEndpoints; filled: string[]; cleared: string[] } {
  const patch: DiscoveredEndpoints = {};
  const filled: string[] = [];
  const cleared: string[] = [];
  for (const { field, label, platformOnly } of DISCOVERED_FIELDS) {
    const value = found[field]?.trim();
    // A field in keep was typed while the document was being read: the user's value stands.
    if (keep.has(field)) continue;
    const shown = !platformOnly || managedBy === "platform-managed";
    if (!value) {
      if (previous[field] && current[field] === previous[field]) {
        patch[field] = "";
        if (shown) cleared.push(label);
      }
      continue;
    }
    patch[field] = value;
    if (shown) filled.push(label);
  }
  return { patch, filled, cleared };
}
