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
import { globalConfig, type ObservabilityPlaneAddresses } from "@agent-management-platform/types";

/** The longest address the observability module takes. */
export const PLANE_ADDRESS_MAX_LENGTH = 2048;

/** What each address is for, in the form and on the page. */
export const PLANE_FIELDS: Record<
  keyof ObservabilityPlaneAddresses,
  { label: string; placeholder: string; hint: string }
> = {
  otlpEndpoint: {
    label: "Agents send spans to",
    placeholder: "e.g. https://otel.example.com",
    hint: "The collector's OTLP/HTTP address (port 4318, behind TLS), as your agents reach it. Leave out /v1/traces.",
  },
  gatewayOtlpEndpoint: {
    label: "AI gateways send spans to",
    placeholder: "e.g. https://gateway-otel.example.com:4319",
    hint: "The collector's OTLP/gRPC address (port 4319), as your AI gateways reach it: http(s)://host:port, with no path.",
  },
  queryUrl: {
    label: "The console reads traces from",
    placeholder: "e.g. https://traces.example.com",
    hint: "observability-query's address (port 9098, behind HTTPS), as browsers reach it. It must be https unless it is this machine.",
  },
};

export const PLANE_FIELD_ORDER = ["otlpEndpoint", "gatewayOtlpEndpoint", "queryUrl"] as const;

export const EMPTY_PLANE_ADDRESSES: ObservabilityPlaneAddresses = {
  otlpEndpoint: "",
  gatewayOtlpEndpoint: "",
  queryUrl: "",
};

/** What an admin must know before and after a switch of planes. */
export const SWITCH_NOTE =
  "After a switch, each agent needs the new address and a new span key. Traces sent before " +
  "stay on the shared plane: an agent's Traces page shows them under Older traces.";

/** Each address is required and capped; the module checks the rest and names what is wrong. */
const addressField = z
  .string()
  .trim()
  .min(1, "Enter the address.")
  .max(PLANE_ADDRESS_MAX_LENGTH, `Use at most ${PLANE_ADDRESS_MAX_LENGTH} characters.`);

export const planeAddressesSchema = z.object({
  otlpEndpoint: addressField,
  gatewayOtlpEndpoint: addressField,
  queryUrl: addressField,
});

/** The addresses as sent: trimmed, with no trailing slash. */
export function cleanAddresses(values: ObservabilityPlaneAddresses): ObservabilityPlaneAddresses {
  const clean = (v: string) => v.trim().replace(/\/+$/, "");
  return {
    otlpEndpoint: clean(values.otlpEndpoint),
    gatewayOtlpEndpoint: clean(values.gatewayOtlpEndpoint),
    queryUrl: clean(values.queryUrl),
  };
}

/** Agent Manager's host name, as the plane's query.core-host names it. */
export function agentManagerHost(): string {
  try {
    return new URL(globalConfig.apiBaseUrl ?? "").hostname || window.location.hostname;
  } catch {
    return window.location.hostname;
  }
}
