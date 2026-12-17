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

import type {
  ShadowCapabilitySpec,
  ShadowConnectionResponse,
  ShadowProviderSpec,
} from "@agent-management-platform/types";

/** The part of the connection form these checks read. */
export interface CredentialDraft {
  values: Record<string, string | boolean>;
  keyMaps: Record<string, { id: string; key: string }[]>;
  /** Stored secrets the user chose to remove on save. */
  removed: string[];
}

/**
 * Whether a field or endpoint with this option applies, given the form's
 * checkboxes: always without one, "key" when ticked, "!key" when not.
 */
export function optionActive(
  option: string | undefined,
  values: Record<string, string | boolean>,
): boolean {
  if (!option) return true;
  if (option.startsWith("!")) return values[option.slice(1)] !== true;
  return values[option] === true;
}

/**
 * Whether a field or option holds something the scan can use: a value, a
 * stored secret that is not being removed, a key map row with a key (typed
 * or stored), a list with an item, or a ticked checkbox. A field shown only
 * by an unticked option holds nothing.
 */
export function hasValue(
  spec: ShadowProviderSpec,
  draft: CredentialDraft,
  existing: ShadowConnectionResponse | undefined,
  key: string,
): boolean {
  const f = spec.fields.find((x) => x.key === key);
  if (!f) return false;
  if (!optionActive(f.option, draft.values)) return false;
  const v = draft.values[key];
  switch (f.kind) {
    case "checkbox":
      return v === true;
    case "secret":
    case "textarea":
      return (
        String(v ?? "").trim() !== "" ||
        (!!existing?.secretHints?.[key] && !draft.removed.includes(key))
      );
    case "key_map":
      return (draft.keyMaps[key] ?? []).some(
        (r) =>
          r.id.trim() !== "" &&
          (r.key.trim() !== "" || !!existing?.secretHints?.[`${key}.${r.id.trim()}`]),
      );
    case "list":
      return String(v ?? "")
        .split(/[\n,]/)
        .some((s) => s.trim() !== "");
    default:
      return String(v ?? "").trim() !== "";
  }
}

/** The label of a field or option, for "Needs: …". */
export function needLabel(spec: ShadowProviderSpec, key: string): string {
  return spec.fields.find((f) => f.key === key)?.label ?? key;
}

export interface CapabilityStatus {
  capability: ShadowCapabilitySpec;
  available: boolean;
  /** Labels of the fields or options it still needs. */
  missing: string[];
}

/** What the scan can list with the form as it is now. */
export function evaluateCapabilities(
  spec: ShadowProviderSpec,
  draft: CredentialDraft,
  existing: ShadowConnectionResponse | undefined,
): CapabilityStatus[] {
  return (spec.capabilities ?? []).map((capability) => {
    const missing = capability.needs
      .filter((k) => !hasValue(spec, draft, existing, k))
      .map((k) => needLabel(spec, k));
    return { capability, available: missing.length === 0, missing };
  });
}

/** The platform's "one of these" message when none is set. */
export function credentialChoiceError(
  spec: ShadowProviderSpec,
  draft: CredentialDraft,
  existing: ShadowConnectionResponse | undefined,
): string | undefined {
  const choice = spec.credentialChoice;
  if (!choice) return undefined;
  return choice.fields.some((k) => hasValue(spec, draft, existing, k)) ? undefined : choice.message;
}

/**
 * How many project (OpenAI) or workspace (Anthropic) keys a connection has,
 * for the platforms list; undefined for the other platforms.
 */
export function scopedKeyCount(
  provider: string,
  secretHints: Record<string, string> | undefined,
): number | undefined {
  if (provider !== "openai" && provider !== "anthropic") return undefined;
  return Object.keys(secretHints ?? {}).filter((k) => k.startsWith("scopedKeys.")).length;
}

/**
 * Lowercases ASCII letters only. toLowerCase also folds some non-ASCII letters
 * to ASCII ones (U+0130 to "i"), which would make a host that is dialled as
 * punycode compare equal to another host.
 */
function asciiLower(s: string): string {
  return s.replace(/[A-Z]/g, (c) => c.toLowerCase());
}

/**
 * An endpoint URL's origin, scheme://host[:port], with ASCII letters
 * lowercased and without a default port; a placeholder in the host is kept as
 * written. Mirrors EndpointOrigin in the service (shadowagents/endpoints.go).
 */
export function endpointOrigin(raw: string): string {
  const s = asciiLower(raw.trim());
  const sep = s.indexOf("://");
  if (sep < 0) return s;
  const scheme = s.slice(0, sep);
  const rest = s.slice(sep + 3);
  const end = rest.search(/[/?#]/);
  let host = end < 0 ? rest : rest.slice(0, end);
  if (scheme === "https" && host.endsWith(":443")) host = host.slice(0, -4);
  if (scheme === "http" && host.endsWith(":80")) host = host.slice(0, -3);
  return `${scheme}://${host}`;
}

/**
 * The URL a connection with these endpoints calls for a key: the stored value
 * or the official default, and for "<key>@<value>" the URL set for that value
 * or the template filled in.
 */
function effectiveEndpoint(
  spec: ShadowProviderSpec,
  endpoints: Record<string, string>,
  key: string,
): string {
  const at = key.indexOf("@");
  const base = at < 0 ? key : key.slice(0, at);
  const e = spec.endpoints.find((x) => x.key === base);
  const template = (endpoints[base] ?? "").trim() || (e?.default ?? "");
  if (at < 0) return template;
  const set = (endpoints[key] ?? "").trim();
  if (set) return set;
  if (!e || e.placeholders.length !== 1) return template;
  return template.split(`{${e.placeholders[0]}}`).join(key.slice(at + 1));
}

/**
 * Whether any endpoint would be called at another origin (a host change, not
 * a path change), including one region's URL. The service then discards the
 * stored credential, so it must be entered again. Mirrors
 * EndpointOriginsChanged in the service.
 */
export function endpointOriginsChanged(
  spec: ShadowProviderSpec,
  before: Record<string, string> | undefined,
  after: Record<string, string>,
): boolean {
  const stored = before ?? {};
  // Only keys of the provider's current endpoints: a connection saved before
  // an endpoint was removed may still hold its key, which the service drops.
  const known = new Set(spec.endpoints.map((e) => e.key));
  const keys = new Set(
    [...known, ...Object.keys(stored), ...Object.keys(after)].filter((k) =>
      known.has(k.split("@")[0]),
    ),
  );
  for (const k of keys) {
    const was = endpointOrigin(effectiveEndpoint(spec, stored, k));
    if (was !== endpointOrigin(effectiveEndpoint(spec, after, k))) return true;
  }
  return false;
}
