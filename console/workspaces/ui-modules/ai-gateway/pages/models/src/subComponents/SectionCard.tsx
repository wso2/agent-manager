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

import type { ReactNode } from "react";
import { Box, Button, Card, CardContent, Stack, Typography } from "@wso2/oxygen-ui";

export interface SectionCardProps {
  title: ReactNode;
  description?: ReactNode;
  /** Right of the title, e.g. a button that belongs to the card. */
  action?: ReactNode;
  children?: ReactNode;
}

/** An outlined card with a title and a lead line, as the view pages' sections. */
export function SectionCard({ title, description, action, children }: SectionCardProps) {
  return (
    <Card variant="outlined">
      <CardContent>
        <Stack spacing={2}>
          <Stack direction="row" spacing={2} alignItems="flex-start" justifyContent="space-between">
            <Stack spacing={0.5} sx={{ minWidth: 0 }}>
              <Typography variant="h6" component="h2">
                {title}
              </Typography>
              {description && (
                <Typography variant="body2" color="text.secondary">
                  {description}
                </Typography>
              )}
            </Stack>
            {action}
          </Stack>
          {children}
        </Stack>
      </CardContent>
    </Card>
  );
}

export interface FactCardProps {
  label: string;
  value: ReactNode;
}

/** One headline fact (Routing, Targets, Endpoints...). */
export function FactCard({ label, value }: FactCardProps) {
  return (
    <Card variant="outlined" sx={{ height: "100%" }}>
      <CardContent>
        <Typography variant="caption" color="text.secondary" component="div">
          {label}
        </Typography>
        {typeof value === "string" || typeof value === "number" ? (
          <Typography variant="subtitle1" sx={{ overflowWrap: "anywhere" }}>
            {value}
          </Typography>
        ) : (
          // Chips and other elements can't sit inside a paragraph.
          <Box sx={{ mt: 0.5 }}>{value}</Box>
        )}
      </CardContent>
    </Card>
  );
}

/** A responsive row of FactCards of equal height. */
export function FactGrid({ children }: { children: ReactNode }) {
  return (
    <Box
      sx={{
        display: "grid",
        gap: 2,
        gridTemplateColumns: { xs: "1fr", sm: "repeat(2, minmax(0, 1fr))", lg: "repeat(4, minmax(0, 1fr))" },
        alignItems: "stretch",
      }}
    >
      {children}
    </Box>
  );
}

export interface DangerZoneProps {
  description: ReactNode;
  buttonLabel: string;
  onClick: () => void;
  disabled?: boolean;
  /** A refusal shown under the button. */
  children?: ReactNode;
}

/** The destructive action at the bottom of a view page. */
export function DangerZone({
  description,
  buttonLabel,
  onClick,
  disabled,
  children,
}: DangerZoneProps) {
  return (
    <Box
      component="section"
      aria-labelledby="danger-zone-title"
      sx={{ border: 1, borderColor: "error.main", borderRadius: 1, p: 2 }}
    >
      <Stack spacing={1.5} alignItems="flex-start">
        <Typography id="danger-zone-title" variant="h6" component="h2" color="error">
          Danger zone
        </Typography>
        <Typography variant="body2" color="text.secondary">
          {description}
        </Typography>
        <Button variant="outlined" color="error" onClick={onClick} disabled={disabled}>
          {buttonLabel}
        </Button>
        {children && <Box sx={{ width: "100%" }}>{children}</Box>}
      </Stack>
    </Box>
  );
}
