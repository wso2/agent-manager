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
const safe = (v: string) => !/[\p{Cc}\p{Cf}]/u.test(v);
const bytes = (v: string) => new TextEncoder().encode(v).length;
const text = z
  .string()
  .trim()
  .min(1)
  .refine(safe, "Control characters are not allowed");
export const mcpIssuerSpecSchema = z.object({
  issuer: z.string().optional(),
  audience: z
    .string()
    .trim()
    .min(1)
    .refine(
      (v) =>
        bytes(v) <= 512 &&
        !/\s/u.test(v) &&
        safe(v) &&
        /^[A-Za-z][A-Za-z0-9+.-]*:/.test(v),
      "Enter an absolute audience URI (maximum 512 bytes)",
    )
    .nullable()
    .optional(),
  tools: z
    .array(
      z.object({
        name: text.refine((v) => bytes(v) <= 255),
        claims: z
          .array(
            z.object({
              claim: text.refine(
                (v) =>
                  bytes(v) <= 128 &&
                  !["iss", "aud", "exp", "nbf", "iat", "jti"].includes(v),
                "Use a permission claim, not an issuer, audience or time claim",
              ),
              values: z
                .array(text.refine((v) => [...v].length <= 256))
                .min(1)
                .max(20),
            }),
          )
          .max(10)
          .refine(
            (rows) => new Set(rows.map((r) => r.claim)).size === rows.length,
            "Each claim key must be unique",
          ),
      }),
    )
    .max(500)
    .refine(
      (tools) => new Set(tools.map((t) => t.name)).size === tools.length,
      "Each tool must be unique",
    )
    .optional(),
});
