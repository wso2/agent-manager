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

// Exported so the create-monitor form caps its inputs at exactly what this
// schema accepts.
export const MONITOR_DISPLAY_NAME_MAX_LENGTH = 120;
export const MONITOR_DESCRIPTION_MAX_LENGTH = 512;
export const MAX_ALERT_CHANNELS = 20;

import type {
  MonitorEvaluator,
  MonitorType,
} from "@agent-management-platform/types";

/** Why an alert rule's percent is refused; undefined when it is valid or empty. */
export function alertBelowError(text: string | undefined): string | undefined {
  const trimmed = text?.trim();
  if (!trimmed) {
    return undefined;
  }
  const value = Number(trimmed);
  return Number.isFinite(value) && value > 0 && value <= 100
    ? undefined
    : "Enter a percent above 0 and at most 100";
}

const evaluatorSchema: z.ZodType<MonitorEvaluator> = z.object({
  name: z.string().optional(),
  identifier: z.string().trim().min(1, "Evaluator identifier is required"),
  displayName: z.string().trim().min(1, "Evaluator display name is required"),
  config: z.record(z.string(), z.unknown()).optional(),
});

export const createMonitorSchema = z
  .object({
    displayName: z
      .string()
      .trim()
      .min(1, "Monitor title is required")
      .min(3, "Monitor title must be at least 3 characters")
      .max(MONITOR_DISPLAY_NAME_MAX_LENGTH, `Monitor title must be at most ${MONITOR_DISPLAY_NAME_MAX_LENGTH} characters`),
    name: z
      .string()
      .trim()
      .min(1, "Monitor identifier is required")
      .regex(/^[a-z0-9-]+$/, "Use lowercase letters, numbers, and hyphens only")
      .min(3, "Identifier must be at least 3 characters")
      .max(60, "Identifier must be at most 60 characters"),
    description: z
      .string()
      .trim()
      .max(MONITOR_DESCRIPTION_MAX_LENGTH, `Description cannot exceed ${MONITOR_DESCRIPTION_MAX_LENGTH} characters`)
      .optional(),
    type: z.enum(["past", "future"]) as z.ZodType<MonitorType>,
    traceStart: z.date().nullable().optional(),
    traceEnd: z.date().nullable().optional(),
    intervalMinutes: z
      .union([z.number(), z.string()])
      .transform((val) => {
        if (val === "" || val === null || val === undefined) {
          return undefined;
        }
        return typeof val === "string" ? Number(val) : val;
      })
      .refine(
        (value) =>
          value === undefined || (Number.isInteger(value) && value >= 5),
        {
          message: "Interval must be at least 5 minutes",
        },
      )
      .optional(),
    samplingRate: z
      .union([z.number(), z.string()])
      .transform((val) => {
        if (val === "" || val === null || val === undefined) {
          return undefined;
        }
        return typeof val === "string" ? Number(val) : val;
      })
      .refine(
        (value) =>
          value === undefined ||
          (Number.isInteger(value) && value > 0 && value <= 100),
        {
          message: "Sampling rate must be between 1 and 100",
        },
      )
      .optional(),
    evaluators: z
      .array(evaluatorSchema)
      .min(1, "Select at least one evaluator"),
    alertChannels: z
      .array(z.string())
      .max(MAX_ALERT_CHANNELS, `Choose at most ${MAX_ALERT_CHANNELS} notification channels`),
    // Each selected evaluator's alert rule, as the percent typed, by display name.
    alertBelow: z.record(z.string(), z.string()),
  })
  .superRefine((value, ctx) => {
    // Scores and alert rules go by display name, so a monitor's evaluators need different ones.
    const names = new Set<string>();
    for (const ev of value.evaluators) {
      const name = ev.displayName.trim();
      if (names.has(name)) {
        ctx.addIssue({
          code: "custom",
          path: ["evaluators"],
          message: `More than one selected evaluator is named "${name}": choose only one of them`,
        });
        break;
      }
      names.add(name);
    }

    let hasRule = false;
    for (const ev of value.evaluators) {
      const text = value.alertBelow[ev.displayName];
      const error = alertBelowError(text);
      if (error) {
        ctx.addIssue({
          code: "custom",
          path: ["alertBelow", ev.displayName],
          message: `Alert below for ${ev.displayName}: ${error.toLowerCase()}`,
        });
      }
      hasRule ||= Boolean(text?.trim());
    }
    if (hasRule && value.alertChannels.length === 0) {
      ctx.addIssue({
        code: "custom",
        path: ["alertChannels"],
        message: "Choose a notification channel for the alert rules",
      });
    }

    if (value.type !== "past") {
      return;
    }

    const now = new Date();
    if (!value.traceStart) {
      ctx.addIssue({
        code: "custom",
        path: ["traceStart"],
        message: "Start time is required for past traces",
      });
    }

    if (!value.traceEnd) {
      ctx.addIssue({
        code: "custom",
        path: ["traceEnd"],
        message: "End time is required for past traces",
      });
    }

    if (value.traceEnd && value.traceEnd > now) {
      ctx.addIssue({
        code: "custom",
        path: ["traceEnd"],
        message: "End time cannot be in the future",
      });
    }

    if (
      value.traceStart &&
      now.getTime() - value.traceStart.getTime() > 30 * 24 * 60 * 60 * 1000
    ) {
      ctx.addIssue({
        code: "custom",
        path: ["traceStart"],
        message: "Start time cannot be more than 30 days ago",
      });
    }

    if (
      value.traceStart &&
      value.traceEnd &&
      value.traceStart >= value.traceEnd
    ) {
      ctx.addIssue({
        code: "custom",
        path: ["traceStart"],
        message: "Start time must be earlier than the end time",
      });
      ctx.addIssue({
        code: "custom",
        path: ["traceEnd"],
        message: "End time must be after the start time",
      });
    }
  });

export type CreateMonitorFormValues = z.infer<typeof createMonitorSchema>;
