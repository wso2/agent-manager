/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

import { z } from 'zod';
import { INPUT_LIMITS, AGENT_IDENTITY_LIMITS, AGENT_IDENTITY_FORBIDDEN_CLAIMS } from '@agent-management-platform/types';

/** The backend's MaxResourceNameLength for agent names. */
export const AGENT_NAME_MAX_LENGTH = 25;

// Keep issuer bytes exact: URL normalization would change the token's iss comparison.
export const isAgentIdentityIssuer = (value: string): boolean => {
  if (new TextEncoder().encode(value).length > AGENT_IDENTITY_LIMITS.issuer ||
      !value.startsWith('https://') || /[\s\p{Cc}\p{Cf}'"\\?#]/u.test(value)) return false;
  try {
    const issuer = new URL(value);
    return issuer.hostname !== '' && issuer.username === '' && issuer.password === '';
  } catch { return false; }
};

export const agentExternalIdentitySchema = z.object({
  source: z.literal('trusted_idp', { error: 'This identity source needs the AgentID module' }),
  issuer: z.string().refine(isAgentIdentityIssuer, 'Select a trusted identity provider'),
  claims: z.array(z.object({
    claim: z.string().regex(/^[A-Za-z0-9_.:/-]{1,100}$/, 'Enter a valid identifying claim name')
      .refine(value => !AGENT_IDENTITY_FORBIDDEN_CLAIMS.some(key => key === value.toLowerCase()), 'Use an identifying claim such as sub; access and time claims cannot identify an agent'),
    value: z.string().refine(value => !/\p{Cf}/u.test(value), 'Identifier values cannot contain invisible format characters')
      .trim().min(1, 'Enter the identifying claim value')
      .refine(value => Array.from(value).length <= AGENT_IDENTITY_LIMITS.value, 'Identifier values must be at most 256 characters')
      .refine(value => !/[\p{Cc}\p{Cf}]/u.test(value), 'Identifier values cannot contain control characters'),
  })).min(1, 'Add at least one identifying claim').max(AGENT_IDENTITY_LIMITS.claims, 'Add at most 10 identifying claims')
    .refine(claims => new Set(claims.map(item => item.claim)).size === claims.length, 'Each identifying claim must have a unique name'),
});

// Registering an externally hosted agent.
export const connectAgentSchema = z.object({
  identity: agentExternalIdentitySchema.optional(),
  displayName: z
    .string()
    .trim()
    .min(1, 'Name is required')
    .min(3, 'Name must be at least 3 characters')
    .max(100, 'Name must be at most 100 characters'),
  name: z
    .string()
    .trim()
    .max(AGENT_NAME_MAX_LENGTH, `Name must be at most ${AGENT_NAME_MAX_LENGTH} characters`)
    .refine(
      (v) => v === '' || /^[a-z][a-z0-9-]*[a-z0-9]$|^[a-z]$/.test(v),
      'Name must be lowercase alphanumeric or "-", start with a letter and end with a letter or digit',
    ),
  description: z
    .string()
    .trim()
    .max(INPUT_LIMITS.DESCRIPTION, `Description must be at most ${INPUT_LIMITS.DESCRIPTION} characters`)
    .optional(),
  // Per-entry validation is enforced inline by LabelsEditor (mirroring the
  // backend rules), so the schema only constrains the overall shape.
  labels: z.record(z.string(), z.string()).optional(),
});

export type ConnectAgentFormValues = z.infer<typeof connectAgentSchema>;
