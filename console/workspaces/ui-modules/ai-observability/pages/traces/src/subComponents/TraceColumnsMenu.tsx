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

import React, { useState } from "react";
import {
  Checkbox,
  Divider,
  IconButton,
  ListItemIcon,
  ListItemText,
  Menu,
  MenuItem,
  Tooltip,
} from "@wso2/oxygen-ui";
import { Columns3 } from "@wso2/oxygen-ui-icons-react";
import { OPTIONAL_TRACE_COLUMNS, type TraceColumn } from "../traceColumns";

export interface ColumnsMenuProps<T extends string> {
  /** dividerBefore starts a new group of columns, set apart by a line. */
  options: readonly { key: T; label: string; dividerBefore?: boolean }[];
  visibleColumns: T[];
  onChange: (columns: T[]) => void;
}

/** A Columns button whose menu shows or hides optional table columns. */
export function ColumnsMenu<T extends string>({
  options,
  visibleColumns,
  onChange,
}: ColumnsMenuProps<T>) {
  const [anchor, setAnchor] = useState<HTMLElement | null>(null);
  const toggle = (key: T) =>
    onChange(
      visibleColumns.includes(key)
        ? visibleColumns.filter((c) => c !== key)
        : [...visibleColumns, key],
    );

  return (
    <>
      <Tooltip title="Columns">
        <IconButton
          size="small"
          aria-label="Columns"
          aria-haspopup="menu"
          onClick={(e) => setAnchor(e.currentTarget)}
        >
          <Columns3 size={16} />
        </IconButton>
      </Tooltip>
      <Menu anchorEl={anchor} open={!!anchor} onClose={() => setAnchor(null)}>
        {/* An array, not a fragment, so the menu's keyboard navigation sees each item. */}
        {options.flatMap(({ key, label, dividerBefore }, i) => {
          const checked = visibleColumns.includes(key);
          const item = (
            <MenuItem
              key={key}
              role="menuitemcheckbox"
              aria-checked={checked}
              onClick={() => toggle(key)}
            >
              <ListItemIcon>
                <Checkbox size="small" edge="start" checked={checked} tabIndex={-1} disableRipple />
              </ListItemIcon>
              <ListItemText primary={label} />
            </MenuItem>
          );
          return dividerBefore && i > 0 ? [<Divider key={`${key}-divider`} />, item] : [item];
        })}
      </Menu>
    </>
  );
}

export interface TraceColumnsMenuProps {
  visibleColumns: TraceColumn[];
  onChange: (columns: TraceColumn[]) => void;
}

// Column visibility control for the optional trace list columns.
export const TraceColumnsMenu: React.FC<TraceColumnsMenuProps> = (props) => (
  <ColumnsMenu options={OPTIONAL_TRACE_COLUMNS} {...props} />
);
