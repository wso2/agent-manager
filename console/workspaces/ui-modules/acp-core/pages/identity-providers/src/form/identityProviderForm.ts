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
  isAgentIdentityIssuer,
  validateEndpointUrl,
} from "@agent-management-platform/shared-component";
import {
  AGENT_IDENTITY_FORBIDDEN_CLAIMS,
  AGENT_IDENTITY_LIMITS,
  INPUT_LIMITS,
  type IdentityProvider,
  type IdentityProviderAuthMethod,
  type IdentityProviderCreateRequest,
  type IdentityProviderDiscoveryResponse,
  type IdentityProviderConfiguration,
  type IdentityProviderProvisioning,
  type IdentityProviderProvisioningAuthRequest,
  type IdentityProviderProvisioningRequest,
  type IdentityProviderUpdateRequest,
  IDENTITY_PROVIDER_TYPE_PROVISION,
} from "@agent-management-platform/types";

/** The service's limits (IdentityProviderSpec and its provisioning schemas). */
export const IDENTITY_PROVIDER_LIMITS = {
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
export type IdentityProviderManagedBy = "platform-managed" | "externally-managed";

/** What a fresh form starts on, when this build ships it. */
export const DEFAULT_IDENTITY_PROVIDER_TYPE = "thunderid";

const formShape = z.object({
  displayName: z.string(),
  description: z.string(),
  managedBy: z.enum(["platform-managed", "externally-managed"]),
  type: z.string(),
  tokenEndpoint: z.string(),
  authorizationEndpoint: z.string(),
  registrationEndpoint: z.string(),
  issuer: z.string(),
  jwksUri: z.string(),
  jwksSkipTlsVerify: z.boolean(),
  /** Whether agents take their identity from this identity provider. */
  agentIdEnabled: z.boolean(),
  /** The claim names that identify an agent in its tokens; each agent gives a value for each. */
  agentIdClaims: z.array(z.string()),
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

export type IdentityProviderFormValues = z.infer<typeof formShape>;
export type IdentityProviderFormErrors = Partial<Record<keyof IdentityProviderFormValues, string>>;

/** The types the Identity Provider Type field offers, Custom last. */
export function typeOptions(
  types: IdentityProviderConfiguration[],
): IdentityProviderConfiguration[] {
  return [...types].sort((a, b) => Number(a.type === "custom") - Number(b.type === "custom"));
}

/** ThunderID when this build ships it, else the first type. */
export function defaultType(types: IdentityProviderConfiguration[]): string {
  const offered = typeOptions(types);
  return (offered.find((p) => p.type === DEFAULT_IDENTITY_PROVIDER_TYPE) ?? offered[0])?.type ?? "";
}

/**
 * A type's label: Identity server managed for provision, the settings' display name, or the type
 * itself when unknown.
 */
export function typeLabel(
  type: string | undefined,
  types: IdentityProviderConfiguration[] | undefined,
): string {
  if (!type) return "";
  // Named as the add form names the choice, so the list and the form agree.
  if (type === IDENTITY_PROVIDER_TYPE_PROVISION) return "Identity server managed";
  return types?.find((p) => p.type === type)?.displayName ?? type;
}

/**
 * The form's answers to "OAuth2 clients are managed in", in plain words.
 */
export const IDENTITY_PROVIDER_MANAGED_OPTIONS: Array<{
  value: IdentityProviderManagedBy;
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
      "OAuth2 clients are created in the identity server. Developers import them here by " +
      "consumer key, and the platform only records them.",
  },
];

/** How the platform can authenticate to an identity provider to register applications. */
export const AUTH_METHODS: Array<{ value: IdentityProviderAuthMethod; label: string }> = [
  { value: "client_credentials", label: "Client credentials" },
  { value: "basic", label: "Basic authentication" },
  { value: "api_key", label: "API key" },
];

export function initialValues(
  types: IdentityProviderConfiguration[],
  stored?: IdentityProvider,
): IdentityProviderFormValues {
  const p = stored?.provisioning;
  return {
    displayName: stored?.displayName ?? "",
    description: stored?.description ?? "",
    managedBy: stored?.type === IDENTITY_PROVIDER_TYPE_PROVISION ? "externally-managed" : "platform-managed",
    type: stored ? (stored.type === IDENTITY_PROVIDER_TYPE_PROVISION ? "" : stored.type) : defaultType(types),
    tokenEndpoint: stored?.tokenEndpoint ?? "",
    authorizationEndpoint: stored?.authorizationEndpoint ?? "",
    registrationEndpoint: p?.registrationEndpoint ?? "",
    issuer: stored?.issuer ?? "",
    jwksUri: stored?.jwksUri ?? "",
    jwksSkipTlsVerify: stored?.jwksSkipTlsVerify ?? false,
    agentIdEnabled: stored?.agentId?.enabled ?? false,
    agentIdClaims: stored?.agentId?.enabled ? (stored.agentId.claims ?? []) : [],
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
  stored: IdentityProviderProvisioning | undefined,
  storedTokenEndpoint: string | undefined,
  values: Pick<IdentityProviderFormValues, "authMethod" | "tokenEndpoint" | "registrationEndpoint">,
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
  stored: IdentityProviderProvisioning | undefined,
  method: IdentityProviderAuthMethod,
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

/** What is wrong with the claim names agents are identified by, as the service checks them. */
export function agentIdClaimsError(claims: string[]): string | undefined {
  if (claims.length === 0) return "Add at least one claim that identifies an agent, such as oid";
  if (claims.length > AGENT_IDENTITY_LIMITS.claims) {
    return `Add at most ${AGENT_IDENTITY_LIMITS.claims} claims`;
  }
  const bad = claims.find(
    (claim) => !/^[A-Za-z0-9_.:/-]+$/.test(claim) || claim.length > AGENT_IDENTITY_LIMITS.claimName,
  );
  if (bad) return `"${bad}" is not a valid claim name: use letters, digits and _ . : / -`;
  const access = claims.find((claim) =>
    AGENT_IDENTITY_FORBIDDEN_CLAIMS.some((key) => key === claim.toLowerCase()),
  );
  if (access) return `The ${access} claim cannot identify an agent; use a claim such as oid or sub`;
  return undefined;
}

/**
 * Field errors for the values. `stored` is the provisioning of the identity provider being
 * edited, whose secrets may be left blank.
 */
export function validateIdentityProviderForm(
  values: IdentityProviderFormValues,
  stored?: IdentityProviderProvisioning,
  storedTokenEndpoint?: string,
): IdentityProviderFormErrors {
  const errors: IdentityProviderFormErrors = {};
  const required = (field: keyof IdentityProviderFormValues, label: string) => {
    const value = values[field];
    if (typeof value === "string" && !value.trim()) errors[field] = `${label} is required`;
  };
  const url = (field: keyof IdentityProviderFormValues, label: string, optional = false) => {
    const value = values[field] as string;
    if (optional && !value.trim()) return;
    const error = validateEndpointUrl(value, { requiredMessage: `${label} is required` });
    if (error) errors[field] = error;
  };

  required("displayName", "Name");
  // Counted in characters (code points), as the service counts them, not UTF-16 units.
  if ([...values.displayName.trim()].length > IDENTITY_PROVIDER_LIMITS.displayName) {
    errors.displayName = `Name must be at most ${IDENTITY_PROVIDER_LIMITS.displayName} characters`;
  }
  if ([...values.description.trim()].length > IDENTITY_PROVIDER_LIMITS.description) {
    errors.description = `Description must be at most ${IDENTITY_PROVIDER_LIMITS.description} characters`;
  }
  url("tokenEndpoint", "Token endpoint");
  if ([...values.issuer.trim()].length > IDENTITY_PROVIDER_LIMITS.url) {
    errors.issuer = `Issuer must be at most ${IDENTITY_PROVIDER_LIMITS.url} characters`;
  }
  url("jwksUri", "JWKS URI", true);
  if (values.agentIdEnabled) {
    if (!values.issuer.trim()) {
      errors.issuer = "Issuer is required to use this identity provider for agent identity";
    } else if (!isAgentIdentityIssuer(values.issuer.trim())) {
      // The rules agent identities hold their issuer to: a provider agents cannot use stays off.
      errors.issuer =
        "For agent identity the issuer must be an https URL with a host, no user info, query, " +
        "fragment or spaces, and at most 512 bytes";
    }
    const claimsError = agentIdClaimsError(values.agentIdClaims);
    if (claimsError) errors.agentIdClaims = claimsError;
  }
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

/** The form's schema for `useFormValidation`; every rule is in `validateIdentityProviderForm`. */
export const identityProviderFormSchema = (
  stored?: IdentityProviderProvisioning,
  storedTokenEndpoint?: string,
) =>
  formShape.superRefine((values, ctx) => {
    const errors = validateIdentityProviderForm(values, stored, storedTokenEndpoint);
    for (const [field, message] of Object.entries(errors)) {
      ctx.addIssue({ code: "custom", path: [field], message });
    }
  });

const optional = (value: string) => value.trim() || undefined;
/** A secret is sent exactly as typed; only an empty one is left out, to keep the stored one. */
const optionalSecret = (value: string) => (value === "" ? undefined : value);

/** Only the selected method's fields; a blank secret is left out so the stored one is kept. */
function toAuthRequest(
  values: IdentityProviderFormValues,
): IdentityProviderProvisioningAuthRequest {
  const auth: IdentityProviderProvisioningAuthRequest = { method: values.authMethod };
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

function toProvisioningRequest(
  values: IdentityProviderFormValues,
): IdentityProviderProvisioningRequest {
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
const RESERVED_IDENTITY_PROVIDER_HANDLES = ["discover"];

/**
 * The handle (metadata.name) a new identity provider gets from its name; a generated one
 * when the name has no letters or digits, so two such identity providers do not collide.
 */
export const identityProviderHandle = (displayName: string): string => {
  const derived = deriveResourceName(displayName, IDENTITY_PROVIDER_LIMITS.displayName);
  if (!derived) return `identity-provider-${Math.random().toString(36).slice(2, 10)}`;
  // A handle the service keeps for its own route gets a suffix, so such a name can still be saved.
  return RESERVED_IDENTITY_PROVIDER_HANDLES.includes(derived) ? `${derived}-idp` : derived;
};

/** The spec both create and update send. The type is fixed after creation. */
function toSpec(values: IdentityProviderFormValues): IdentityProviderUpdateRequest {
  const platform = values.managedBy === "platform-managed";
  return {
    displayName: values.displayName.trim(),
    description: optional(values.description),
    type: platform ? values.type : IDENTITY_PROVIDER_TYPE_PROVISION,
    tokenEndpoint: values.tokenEndpoint.trim(),
    authorizationEndpoint: platform ? optional(values.authorizationEndpoint) : undefined,
    issuer: optional(values.issuer),
    jwksUri: optional(values.jwksUri),
    // Only with a JWKS URI, the fetch it is about.
    jwksSkipTlsVerify: values.jwksUri.trim() ? values.jwksSkipTlsVerify : undefined,
    agentId: values.agentIdEnabled ? { enabled: true, claims: values.agentIdClaims } : undefined,
    provisioning: platform ? toProvisioningRequest(values) : undefined,
  };
}

export function toCreateRequest(values: IdentityProviderFormValues): IdentityProviderCreateRequest {
  return { id: identityProviderHandle(values.displayName), ...toSpec(values) };
}

/** The edit form's update, on the stored type. */
export function toUpdateRequest(
  values: IdentityProviderFormValues,
  stored: IdentityProvider,
): IdentityProviderUpdateRequest {
  const provision = stored.type === IDENTITY_PROVIDER_TYPE_PROVISION;
  const spec = toSpec({
    ...values,
    managedBy: provision ? "externally-managed" : "platform-managed",
    type: provision ? "" : stored.type,
  });
  // The form hides the authorization endpoint for a provision identity provider; one set through
  // the API is kept rather than dropped by an edit that could not show it.
  return provision ? { ...spec, authorizationEndpoint: stored.authorizationEndpoint } : spec;
}

const DISCOVERED_FIELDS = [
  { field: "tokenEndpoint", label: "token endpoint", platformOnly: false },
  { field: "authorizationEndpoint", label: "authorization endpoint", platformOnly: true },
  { field: "registrationEndpoint", label: "registration endpoint", platformOnly: true },
  { field: "issuer", label: "issuer", platformOnly: false },
  { field: "jwksUri", label: "JWKS URI", platformOnly: false },
] as const;

export type DiscoveredEndpoints = Partial<
  Pick<
    IdentityProviderFormValues,
    "tokenEndpoint" | "authorizationEndpoint" | "registrationEndpoint" | "issuer" | "jwksUri"
  >
>;

/**
 * The issuer and endpoints a discovery document declared, as a patch for the form: one it
 * leaves out keeps what was typed. `filled` names those the form shows for `managedBy`.
 *
 * `previous` is what the last discovery filled in and `current` the form's values: an endpoint
 * this document leaves out that still holds a previous discovery's value is cleared, so a form
 * never mixes endpoints from two identity providers. `cleared` names those.
 */
export function discoveredEndpoints(
  found: IdentityProviderDiscoveryResponse,
  managedBy: IdentityProviderManagedBy,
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
