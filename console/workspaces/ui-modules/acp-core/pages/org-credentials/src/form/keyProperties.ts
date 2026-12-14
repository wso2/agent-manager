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

import { deriveResourceName } from "@agent-management-platform/shared-component";
import type { IdentityProviderKeyProperty } from "@agent-management-platform/types";

// The OAuth2 key form is built from the properties the identity provider declares
// (`status.keyProperties` on /identity-providers), so it needs no code per identity server.

export type KeyPropertyValue = string | string[] | boolean;
export type KeyPropertyValues = Record<string, KeyPropertyValue>;

const isList = (p: IdentityProviderKeyProperty) => p.type === "string_list" || p.type === "multiselect";

/** Each property's starting value: its declared default, or empty. */
export function initialKeyPropertyValues(
  properties: IdentityProviderKeyProperty[],
): KeyPropertyValues {
  return Object.fromEntries(
    properties.map((p) => {
      if (isList(p)) return [p.name, Array.isArray(p.default) ? p.default : []];
      if (p.type === "boolean") return [p.name, false];
      return [p.name, typeof p.default === "string" ? p.default : ""];
    }),
  );
}

/**
 * The form's values for a key read back from its identity provider, for editing it: each
 * declared property from what the identity provider holds, or its starting value.
 */
export function keyPropertyValuesFrom(
  properties: IdentityProviderKeyProperty[],
  read: Record<string, unknown> | undefined,
): KeyPropertyValues {
  const values = initialKeyPropertyValues(properties);
  for (const p of properties) {
    const v = read?.[p.name];
    if (v === undefined || v === null) continue;
    if (isList(p)) values[p.name] = Array.isArray(v) ? v.map(String) : String(v).split(" ");
    else if (p.type === "boolean") values[p.name] = v === true;
    else values[p.name] = String(v);
  }
  return values;
}

function isEmpty(value: KeyPropertyValue | undefined): boolean {
  if (Array.isArray(value)) return value.length === 0;
  return typeof value === "string" ? value.trim() === "" : value === undefined;
}

/** Whether the property is required with these values, including through `requiredWhen`. */
export function isKeyPropertyRequired(
  p: IdentityProviderKeyProperty,
  values: KeyPropertyValues,
): boolean {
  if (p.required) return true;
  if (!p.requiredWhen) return false;
  const held = values[p.requiredWhen.property];
  const heldValues = Array.isArray(held) ? held : [String(held ?? "")];
  return p.requiredWhen.anyOf.some((v) => heldValues.includes(v));
}

/** The chosen values of a select or multiselect that its options no longer hold. */
function staleChoices(
  p: IdentityProviderKeyProperty,
  value: KeyPropertyValue | undefined,
): string[] {
  if ((p.type !== "select" && p.type !== "multiselect") || !p.options?.length) return [];
  const chosen = Array.isArray(value) ? value : typeof value === "string" ? [value] : [];
  return chosen.filter((v) => v.trim() !== "" && !p.options!.some((o) => o.value === v));
}

/** An error per property that is invalid; empty when the form can be submitted. */
export function keyPropertyErrors(
  properties: IdentityProviderKeyProperty[],
  values: KeyPropertyValues,
): Record<string, string> {
  const errors: Record<string, string> = {};
  for (const p of properties) {
    const value = values[p.name];
    // A list's blank rows are dropped when it is sent, so a list of only blank rows is empty.
    const blank = Array.isArray(value) ? value.every((v) => v.trim() === "") : isEmpty(value);
    if (blank) {
      if (isKeyPropertyRequired(p, values)) errors[p.name] = `${p.label} is required`;
      continue;
    }
    if (p.type === "number" && !Number.isFinite(Number(value))) {
      errors[p.name] = `${p.label} must be a number`;
    } else if (p.type === "uri" && !URL.canParse(String(value).trim())) {
      errors[p.name] = `${p.label} must be a URL`;
    } else if (staleChoices(p, value).length > 0) {
      const stale = staleChoices(p, value);
      errors[p.name] =
        `${stale.join(", ")} ${stale.length > 1 ? "are" : "is"} no longer offered by the identity ` +
        "provider. Clear it to save.";
    } else if (
      p.name.endsWith("_uris") &&
      Array.isArray(value) &&
      value.some((v) => v.trim() && (!URL.canParse(v.trim()) || v.includes("#")))
    ) {
      errors[p.name] = "Enter each as a full URL with no fragment, e.g. https://app.example.com/callback";
    }
  }
  return errors;
}

/**
 * The request's `properties`: trimmed, empties left out, numbers as numbers. A switch is
 * always sent, so an update can turn one off.
 */
export function toKeyProperties(
  properties: IdentityProviderKeyProperty[],
  values: KeyPropertyValues,
): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const p of properties) {
    const value = values[p.name];
    if (p.type === "boolean") {
      out[p.name] = value === true;
      continue;
    }
    if (isEmpty(value)) continue;
    if (Array.isArray(value)) out[p.name] = value.map((v) => v.trim()).filter(Boolean);
    else if (typeof value === "string") {
      out[p.name] = p.type === "number" ? Number(value) : value.trim();
    } else out[p.name] = value;
  }
  return out;
}

/** The longest handle (metadata.name) the service accepts. */
export const HANDLE_MAX_LENGTH = 255;

/**
 * The handle (metadata.name) a new key gets: from its RFC 7591 client_name, or for a client
 * created in the identity server, its consumer key. With neither, a generated one, so two such
 * keys do not collide.
 */
export function oauth2KeyHandle(properties: Record<string, unknown>): string {
  const from = [properties.client_name, properties.consumerKey].find(
    (v): v is string => typeof v === "string" && v.trim() !== "",
  );
  return (
    deriveResourceName(from ?? "", HANDLE_MAX_LENGTH) ||
    `oauth2-key-${Math.random().toString(36).slice(2, 10)}`
  );
}

/** How a key's property value reads: chosen options by their labels, a list joined. */
export function keyPropertyText(value: unknown, declared?: IdentityProviderKeyProperty): string {
  const label = (v: unknown) => declared?.options?.find((o) => o.value === v)?.label ?? String(v);
  if (Array.isArray(value)) return value.map(label).join(", ");
  if (typeof value === "boolean") return value ? "Yes" : "No";
  if (typeof value === "object" && value !== null) return JSON.stringify(value);
  return label(value);
}

/**
 * Why a key's client cannot get a token here, from its properties as read back, or
 * undefined when nothing rules it out. A public client has no secret; a private-key client
 * needs a key the platform does not hold; a client without the client credentials grant
 * cannot use it.
 */
export function tokenBlockedReason(
  properties: Record<string, unknown> | undefined,
): string | undefined {
  if (!properties) return undefined;
  const method = properties.token_endpoint_auth_method;
  // Worded as the API Portal's OAuth2 Keys page words them.
  if (method === "none" || properties.ext_public_client === true) {
    return (
      "This is a public client, so it has no secret. Tokens for it come from signing a user in, " +
      "not from here."
    );
  }
  if (method === "private_key_jwt") {
    return (
      "This client authenticates with a private key, which the platform cannot present on your " +
      "behalf. Request its token directly from the identity provider."
    );
  }
  if (method === "client_secret_jwt") {
    return (
      "This client authenticates with a signed JWT, which the platform cannot present for you. " +
      "Request its token directly from the identity provider."
    );
  }
  const grants = properties.grant_types;
  if (Array.isArray(grants) && grants.length && !grants.includes("client_credentials")) {
    return (
      `This client is registered for ${grants.join(", ")}, not the client credentials grant, ` +
      "so it cannot get a token here."
    );
  }
  return undefined;
}
