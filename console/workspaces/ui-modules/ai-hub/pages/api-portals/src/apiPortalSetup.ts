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

/**
 * Helpers for connecting an API portal to this control plane.
 *
 * The portal makes the key: an admin of the portal organization creates a
 * portal access key on the portal's Settings → Portal Access Keys page and
 * enters it here. The service keeps it encrypted and sends it as
 * `Authorization: SharedKey <key>`; the portal keeps only its hash and files
 * every call under the organization the key belongs to.
 */

/** The longest name, URL and description the service accepts (registry.go), in characters. */
export const API_PORTAL_NAME_MAX_LENGTH = 255;
export const API_PORTAL_URL_MAX_LENGTH = 500;
export const API_PORTAL_DESCRIPTION_MAX_LENGTH = 1023;

/** A field's character counter shows once its value is this close to the limit. */
export const nearLimit = (value: string, max: number) => value.length >= Math.floor(max * 0.9);

/** Where in the portal a portal access key is made, for hint and error text. */
export const PORTAL_KEYS_PAGE = "Settings → Portal Access Keys";

/** A raw key as the service accepts it: 64 hex characters, either case. */
export const SHARED_KEY_PATTERN = /^[0-9a-fA-F]{64}$/;

/** What is wrong with a key someone typed in, or undefined when it is fine. */
export function sharedKeyError(raw: string, required = true): string | undefined {
  const key = raw.trim();
  if (!key) return required ? "Enter the key you created in the portal" : undefined;
  if (!SHARED_KEY_PATTERN.test(key)) return "A key is 64 hexadecimal characters (0-9, a-f)";
  return undefined;
}

/**
 * Where people open the portal in a browser: its public URL, else the default
 * organization under its URL.
 */
export const portalBrowserUrl = (p: { url: string; publicUrl?: string }) =>
  p.publicUrl || `${p.url}/api-portal/default`;

/** Stands for the address the portal reaches this control plane's internal server on. */
export const AGENT_MANAGER_PLACEHOLDER = "<agent-manager-internal-url>";
/** The AI Hub's webhook receiver, on the internal server. */
export const WEBHOOK_RECEIVER_PATH = "/m/ai-hub/webhooks/events";

/**
 * The webhook receiver's URL, on the internal server. It is built from the internal
 * server's address as the portal reaches it: the console's `portalControlPlaneUrl`
 * (`CONSOLE_PORTAL_CONTROL_PLANE_URL`). The gateways' address
 * (`CONSOLE_GATEWAY_CONTROL_PLANE_URL`) is not used: a portal may reach the control
 * plane differently. Without it the address is left as a placeholder.
 */
export const webhookTargetUrl = (internalUrl?: string): string => {
  const base = internalUrl?.trim().replace(/\/+$/, "");
  return `${base || AGENT_MANAGER_PLACEHOLDER}${WEBHOOK_RECEIVER_PATH}`;
};
