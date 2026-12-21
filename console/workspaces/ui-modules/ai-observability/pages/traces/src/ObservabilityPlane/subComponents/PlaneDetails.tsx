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

import { Box, Card, Chip, IconButton, Stack, Tooltip, Typography } from "@wso2/oxygen-ui";
import { Copy } from "@wso2/oxygen-ui-icons-react";
import { copyToClipboard } from "@agent-management-platform/shared-component";
import { useSnackBar } from "@agent-management-platform/views";
import { PLANE_FIELD_ORDER, PLANE_FIELDS, type PlaneAddressField } from "../planeForm";

export interface PlaneDetailItem {
  label: string;
  value: string;
  /** An address: monospace, with a copy button. */
  copyable?: boolean;
  /** A state shown beside the value. */
  chip?: { label: string; color: "success" | "error" | "default" };
}

/** A plane's addresses as items; one the plane doesn't have says so. */
export function addressItems(
  addresses: Partial<Record<PlaneAddressField, string>>,
): PlaneDetailItem[] {
  return PLANE_FIELD_ORDER.map((field) => ({
    label: PLANE_FIELDS[field].label,
    value: addresses[field] || "Not set",
    copyable: !!addresses[field],
  }));
}

function Detail({ label, value, copyable, chip }: PlaneDetailItem) {
  const { pushSnackBar } = useSnackBar();
  const copy = () =>
    void copyToClipboard(value).then((copied) =>
      pushSnackBar(
        copied
          ? { message: "Address copied to clipboard", type: "success" }
          : { message: "Failed to copy the address", type: "error" },
      ),
    );
  return (
    <Card variant="outlined" sx={{ p: 2 }}>
      <Typography
        component="dt"
        variant="caption"
        color="text.secondary"
        sx={{ display: "block", fontWeight: 500, mb: 0.5 }}
      >
        {label}
      </Typography>
      <Stack component="dd" direction="row" alignItems="center" spacing={0.5} sx={{ m: 0 }}>
        <Typography
          variant="body2"
          sx={{ fontFamily: copyable ? "monospace" : undefined, wordBreak: "break-all" }}
        >
          {value}
        </Typography>
        {chip && <Chip size="small" variant="outlined" label={chip.label} color={chip.color} />}
        {copyable && (
          <Tooltip title="Copy">
            <IconButton size="small" aria-label={`Copy address: ${label}`} onClick={copy}>
              <Copy size={14} />
            </IconButton>
          </Tooltip>
        )}
      </Stack>
    </Card>
  );
}

/** A plane's details as a grid of cards, one per value. */
export function PlaneDetails({
  items,
  columns = 3,
}: {
  items: PlaneDetailItem[];
  columns?: number;
}) {
  return (
    <Box
      component="dl"
      sx={{
        m: 0,
        display: "grid",
        gap: 2,
        gridTemplateColumns: {
          xs: "1fr",
          sm: "repeat(2, minmax(0, 1fr))",
          md: `repeat(${columns}, minmax(0, 1fr))`,
        },
      }}
    >
      {items.map((item) => (
        <Detail key={item.label} {...item} />
      ))}
    </Box>
  );
}
