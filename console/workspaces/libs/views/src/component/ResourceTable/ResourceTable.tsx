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

import type { ComponentProps, ReactNode } from 'react';
import {
  alpha,
  Avatar,
  Box,
  ListingTable,
  Stack,
  Typography,
  type SxProps,
  type Theme,
} from '@wso2/oxygen-ui';
import { Clock } from '@wso2/oxygen-ui-icons-react';
import { SecondaryText } from '../SecondaryText';

const ROW_RADIUS = 1.5;

/**
 * The listing look: plain column titles in secondary text over a column of
 * bordered cards, one per row, on the paper surface. In light mode the cards are
 * white on the page's grey; in dark mode a step lighter than the page.
 */
const tableSx: SxProps<Theme> = (theme) => {
  const paper = (theme.vars || theme).palette.background.paper;
  const divider = (theme.vars || theme).palette.divider;
  return {
    '& .MuiTableHead-root .MuiTableCell-head': {
      backgroundColor: 'transparent',
      borderBottom: 'none',
      color: (theme.vars || theme).palette.text.secondary,
      fontWeight: 600,
      fontSize: theme.typography.body2.fontSize,
      py: 1.5,
    },
    '& .MuiTableBody-root .MuiTableRow-root': {
      backgroundColor: paper,
      transition: theme.transitions.create(['background-color', 'box-shadow']),
      '& .MuiTableCell-root': {
        borderColor: divider,
        py: 1,
        '&:first-of-type': {
          borderTopLeftRadius: theme.spacing(ROW_RADIUS),
          borderBottomLeftRadius: theme.spacing(ROW_RADIUS),
        },
        '&:last-of-type': {
          borderTopRightRadius: theme.spacing(ROW_RADIUS),
          borderBottomRightRadius: theme.spacing(ROW_RADIUS),
        },
      },
      '&:hover': {
        backgroundColor: paper,
        boxShadow: theme.shadows[2],
      },
    },
  };
};

/** Class of a row's timestamp, which gives way to the row's actions on hover or focus. */
export const RESOURCE_ROW_TIME = 'resource-row-time';
/** Class of a row's actions (e.g. Delete), shown in place of the timestamp. */
export const RESOURCE_ROW_ACTIONS = 'resource-row-actions';

/**
 * Row `sx` that swaps the timestamp for the actions while the row is hovered or holds
 * focus. The actions are only visually hidden otherwise, never `display: none`, so they
 * stay in the tab order: tabbing to Delete reveals it. Touch screens show both.
 */
export const RESOURCE_ROW_ACTIONS_SX = {
  [`& .${RESOURCE_ROW_ACTIONS}`]: {
    position: 'absolute',
    width: 1,
    height: 1,
    overflow: 'hidden',
    clipPath: 'inset(50%)',
    whiteSpace: 'nowrap',
  },
  [`&:hover .${RESOURCE_ROW_ACTIONS}, &:focus-within .${RESOURCE_ROW_ACTIONS}`]: {
    position: 'static',
    width: 'auto',
    height: 'auto',
    overflow: 'visible',
    clipPath: 'none',
  },
  [`&:hover .${RESOURCE_ROW_TIME}, &:focus-within .${RESOURCE_ROW_TIME}`]: { display: 'none' },
  '@media (hover: none)': {
    [`& .${RESOURCE_ROW_TIME}`]: { display: 'flex', mr: 1 },
    [`& .${RESOURCE_ROW_ACTIONS}`]: {
      position: 'static',
      width: 'auto',
      height: 'auto',
      overflow: 'visible',
      clipPath: 'none',
    },
  },
} as const;

export interface ResourceTableProps {
  children: ReactNode;
  /** Keeps the columns readable on narrow screens; the page scrolls sideways below it. */
  minWidth?: number;
  sx?: SxProps<Theme>;
}

/**
 * A resource listing table (agents, projects, ...) in the console's card style.
 * Same parts as Oxygen's ListingTable, styled once here so every listing reads
 * alike:
 *
 * ```tsx
 * <ResourceTable>
 *   <ResourceTable.Head>
 *     <ResourceTable.Row>
 *       <ResourceTable.Cell>Name</ResourceTable.Cell>
 *     </ResourceTable.Row>
 *   </ResourceTable.Head>
 *   <ResourceTable.Body>
 *     <ResourceTable.Row clickable onClick={open}>
 *       <ResourceTable.Cell><ResourceTable.Name name="Support Agent" /></ResourceTable.Cell>
 *     </ResourceTable.Row>
 *   </ResourceTable.Body>
 * </ResourceTable>
 * ```
 */
export function ResourceTable({ children, minWidth = 600, sx }: ResourceTableProps) {
  return (
    <Box sx={[{ minWidth }, tableSx, ...(Array.isArray(sx) ? sx : [sx])]}>
      <ListingTable variant="card">{children}</ListingTable>
    </Box>
  );
}

type RowProps = ComponentProps<typeof ListingTable.Row>;

/** A row: a card in the body (the default), a plain row in the head. */
function ResourceTableRow({ variant = 'card', ...props }: RowProps) {
  return <ListingTable.Row variant={variant} {...props} />;
}

/** The first two letters of the name, as on the reference listing ("Untitled API" → "UN"). */
export const resourceInitials = (name: string) =>
  name.replace(/[^\p{L}\p{N}]/gu, '').slice(0, 2).toUpperCase() || '?';

export interface ResourceTableNameProps {
  name: string;
  /** Replaces the initials tile, e.g. a logo. */
  avatar?: ReactNode;
  /** A second, secondary line under the name, e.g. the identifier. */
  subtitle?: ReactNode;
}

/** The name cell: a tinted initials tile and the name in bold. */
function ResourceTableName({ name, avatar, subtitle }: ResourceTableNameProps) {
  return (
    <Stack direction="row" alignItems="center" spacing={2} sx={{ minWidth: 0 }}>
      {avatar ?? (
        <Avatar
          variant="rounded"
          sx={(theme) => ({
            width: 40,
            height: 40,
            flexShrink: 0,
            fontSize: 16,
            fontWeight: 500,
            borderRadius: theme.spacing(ROW_RADIUS),
            bgcolor: alpha(theme.palette.primary.main, 0.12),
            color: 'primary.main',
          })}
        >
          {resourceInitials(name)}
        </Avatar>
      )}
      <Stack sx={{ minWidth: 0 }}>
        <Typography variant="body1" fontWeight={600} noWrap>
          {name}
        </Typography>
        {subtitle && (
          <Typography variant="caption" color="text.secondary" noWrap>
            {subtitle}
          </Typography>
        )}
      </Stack>
    </Stack>
  );
}

/** Supporting text in a cell, such as a type or description. */
function ResourceTableText({ children }: { children?: ReactNode }) {
  return <SecondaryText noWrap>{children}</SecondaryText>;
}

export interface ResourceTableTimeProps {
  children: ReactNode;
  className?: string;
}

/** A timestamp cell: a clock and the time in secondary text. */
function ResourceTableTime({ children, className }: ResourceTableTimeProps) {
  return (
    <Stack
      className={className}
      direction="row"
      alignItems="center"
      spacing={1}
      sx={{ color: 'text.secondary', whiteSpace: 'nowrap' }}
    >
      <Clock size={16} aria-hidden />
      <SecondaryText noWrap sx={{ opacity: 1 }}>
        {children}
      </SecondaryText>
    </Stack>
  );
}

ResourceTable.Head = ListingTable.Head;
ResourceTable.Body = ListingTable.Body;
ResourceTable.Row = ResourceTableRow;
ResourceTable.Cell = ListingTable.Cell;
ResourceTable.Name = ResourceTableName;
ResourceTable.Text = ResourceTableText;
ResourceTable.Time = ResourceTableTime;
