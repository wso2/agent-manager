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
import { Box, Typography } from "@wso2/oxygen-ui";
import type { ObservabilityPlaneAddresses } from "@agent-management-platform/types";
import { PLANE_FIELD_ORDER, PLANE_FIELDS } from "../planeForm";

export interface PlaneDetailRow {
  label: string;
  value: ReactNode;
  /** Shown in a monospace font, as an address is. */
  code?: boolean;
}

/** A plane's three addresses as rows; an address the plane doesn't have says so. */
export function addressRows(addresses: Partial<ObservabilityPlaneAddresses>): PlaneDetailRow[] {
  return PLANE_FIELD_ORDER.map((field) => ({
    label: PLANE_FIELDS[field].label,
    value: addresses[field] || "Not set",
    code: !!addresses[field],
  }));
}

/** Label and value rows; they stack on a phone. */
export function PlaneDetails({ rows }: { rows: PlaneDetailRow[] }) {
  return (
    <Box
      component="dl"
      sx={{
        m: 0,
        display: "grid",
        gridTemplateColumns: { xs: "1fr", sm: "minmax(160px, 240px) 1fr" },
        columnGap: 2,
        rowGap: { xs: 0.5, sm: 1.5 },
      }}
    >
      {rows.map((row) => (
        <Box key={row.label} sx={{ display: "contents" }}>
          <Typography component="dt" variant="body2" color="text.secondary">
            {row.label}
          </Typography>
          <Typography
            component="dd"
            variant="body2"
            sx={{
              m: 0,
              mb: { xs: 1, sm: 0 },
              wordBreak: "break-all",
              fontFamily: row.code ? "monospace" : undefined,
            }}
          >
            {row.value}
          </Typography>
        </Box>
      ))}
    </Box>
  );
}
