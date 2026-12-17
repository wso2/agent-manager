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

import { useMemo, useState, type ReactNode } from "react";
import {
  Alert,
  Avatar,
  Box,
  Button,
  Card,
  Chip,
  Divider,
  SearchBar,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { Circle, ExternalLink, SearchX, Store } from "@wso2/oxygen-ui-icons-react";
import { StateNotice } from "@agent-management-platform/views";
import { formatRelativeTime, getErrorMessage } from "@agent-management-platform/shared-component";
import { useListAPIPortals } from "@agent-management-platform/api-client";
import type { MCPProxyPublicationSummary } from "@agent-management-platform/types";
import { LoadingBox } from "./subComponents/LoadingBox";

/** A listing as the portals card shows it; MCP servers and agents share the shape. */
export type PortalListingSummary = MCPProxyPublicationSummary;

/** One portal as the card shows it: the portal, and the item's listing there if any. */
export interface PortalRow {
  handle: string;
  name: string;
  /** The portal's description, when the caller may read portals. */
  description?: string;
  listing?: PortalListingSummary;
}

export interface PortalsPublishCardProps {
  orgName: string;
  /** What is published, as the texts name it: "MCP proxy", "agent". */
  itemNoun: string;
  /** The item's listings, one per portal. */
  listings: PortalListingSummary[] | undefined;
  listingsLoading: boolean;
  listingsError: unknown;
  /** Reads the listings again after an error. */
  onRetryListings?: () => void;
  /** The caller may publish. */
  canPublish: boolean;
  /**
   * A listing can be started on a portal that has none (default true). False greys out
   * Configure & publish there, e.g. while an agent's card can't be read; existing listings
   * stay reachable.
   */
  canStartListing?: boolean;
  /** The caller may list the organization's portals; else only portals with a listing show. */
  canReadPortals: boolean;
  /** Opens the listing page for a portal, where the item is published. */
  onOpenListing: (portalHandle: string) => void;
}

function statusOf(listing?: PortalListingSummary) {
  // As the API Control Plane: a saved draft doesn't change the status.
  if (!listing || listing.state === "DRAFT") {
    return { label: "Not published", color: "default" as const };
  }
  if (listing.state === "DEPRECATED") return { label: "Deprecated", color: "warning" as const };
  return { label: "Published", color: "success" as const };
}

const AVATAR_SIZE = 72;
// The status chip as the API Control Plane draws it: room around the dot.
const statusChipSx = {
  "& .MuiChip-label": { px: 1.25 },
  "& .MuiChip-icon": { ml: 1, mr: -0.5 },
} as const;
const DESCRIPTION_LINES = 2;

/** A label on the left, its value on the right: the API Control Plane card's detail row. */
function DetailRow({ label, children }: { label: string; children: ReactNode }) {
  return (
    <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={2} sx={{ minHeight: 24 }}>
      <Typography variant="body2" color="text.secondary">
        {label}
      </Typography>
      {children}
    </Stack>
  );
}

/**
 * Every API portal the organization publishes to, each with the item's status
 * there, Configure & publish (the listing page) and View in portal, as the API Control Plane's
 * publish hubs list. It takes any listed item, so every kind's
 * Publish tab looks and works the same.
 */
export function PortalsPublishCard({
  orgName,
  itemNoun,
  listings,
  listingsLoading,
  listingsError,
  onRetryListings,
  canPublish,
  canStartListing = true,
  canReadPortals,
  onOpenListing,
}: PortalsPublishCardProps) {
  const portalsQuery = useListAPIPortals({ orgName }, { enabled: canReadPortals });
  const [search, setSearch] = useState("");

  // Active portals, plus any portal that still holds a listing of this item.
  const rows = useMemo<PortalRow[]>(() => {
    const byHandle = new Map<string, PortalRow>();
    for (const p of portalsQuery.data?.portals ?? []) {
      if (p.status === "active") {
        byHandle.set(p.handle, { handle: p.handle, name: p.name, description: p.description });
      }
    }
    for (const l of listings ?? []) {
      const portal = byHandle.get(l.portalHandle);
      byHandle.set(l.portalHandle, {
        handle: l.portalHandle,
        name: l.portalName,
        description: portal?.description,
        listing: l,
      });
    }
    return [...byHandle.values()].sort((a, b) => a.name.localeCompare(b.name));
  }, [portalsQuery.data, listings]);

  const term = search.trim().toLowerCase();
  const shown = term
    ? rows.filter((r) =>
        [r.name, r.handle, r.description].some((text) => text?.toLowerCase().includes(term)),
      )
    : rows;
  // Listed on the portal, deprecated or not.
  const publishedCount = rows.filter((r) => !!r.listing && r.listing.state !== "DRAFT").length;
  const isLoading = listingsLoading || (canReadPortals && portalsQuery.isLoading);
  const error = listingsError ?? portalsQuery.error;
  const retry = () => {
    if (listingsError) onRetryListings?.();
    if (portalsQuery.error) void portalsQuery.refetch();
  };

  return (
    <Stack spacing={2}>
      <Stack
        direction={{ xs: "column", sm: "row" }}
        alignItems={{ xs: "flex-start", sm: "center" }}
        justifyContent="space-between"
        spacing={1}
      >
        <Stack>
          <Typography variant="subtitle1" sx={{ fontWeight: 600 }}>
            Publish to AI Hubs
          </Typography>
          <Typography variant="body2" color="text.secondary">
            Where developers can find this {itemNoun}. Choose an AI Hub to publish it to.
          </Typography>
        </Stack>
        {!isLoading && !error && rows.length > 0 && (
          <Typography variant="body2" color="text.secondary" sx={{ flexShrink: 0 }}>
            Published to {publishedCount} of {rows.length}{" "}
            {rows.length === 1 ? "AI Hub" : "AI Hubs"}
          </Typography>
        )}
      </Stack>
      <Stack spacing={2}>
        {error ? (
          <Alert
            severity="error"
            action={
              <Button color="inherit" size="small" onClick={retry}>
                Try again
              </Button>
            }
          >
            {getErrorMessage(error)}
          </Alert>
        ) : null}
        {isLoading && !error && <LoadingBox label="Loading the AI Hubs" height={120} />}
        {!isLoading && !error && rows.length === 0 && (
          <StateNotice
            icon={Store}
            compact
            contained={false}
            title={canReadPortals ? "No AI Hub to publish to" : "Not listed on any AI Hub yet"}
            description={
              canReadPortals
                ? `An organization admin adds AI Hubs. Once one is added, this ${itemNoun} can be published to it.`
                : `This ${itemNoun} isn't listed on any AI Hub yet.`
            }
          />
        )}
        {!isLoading && !error && rows.length > 0 && (
          <Box sx={{ width: { xs: "100%", md: 400 } }}>
            <SearchBar
              placeholder="Search AI Hubs"
              size="small"
              fullWidth
              value={search}
              onChange={(e: React.ChangeEvent<HTMLInputElement>) => setSearch(e.target.value)}
            />
          </Box>
        )}
        {!isLoading && !error && rows.length > 0 && shown.length === 0 && (
          <StateNotice
            icon={SearchX}
            compact
            contained={false}
            title="No matching AI Hubs"
            description="Try a different name or clear the search."
          />
        )}
        {/* Rows only once listings are known: a row would otherwise read "Not published". */}
        {!isLoading && !error && (
          // As the API Control Plane's publish page: one, two or three cards a row.
          <Box
            sx={{
              display: "grid",
              gap: 2.5,
              gridTemplateColumns: { xs: "1fr", sm: "repeat(2, 1fr)", lg: "repeat(3, 1fr)" },
              // Let cards shrink so a long name doesn't widen the grid.
              "& > *": { minWidth: 0 },
            }}
          >
            {shown.map((row) => {
              const status = statusOf(row.listing);
              return (
                <Card
                  key={row.handle}
                  variant="outlined"
                  role="group"
                  aria-label={row.name}
                  sx={{ display: "flex", flexDirection: "column", height: "100%" }}
                >
                  <Stack spacing={2} sx={{ flex: 1, p: 2.5 }}>
                    <Stack direction="row" spacing={2} alignItems="flex-start">
                      <Avatar
                        variant="rounded"
                        sx={{
                          width: AVATAR_SIZE,
                          height: AVATAR_SIZE,
                          flexShrink: 0,
                          bgcolor: "action.hover",
                          color: "text.primary",
                          border: 1,
                          borderColor: "divider",
                        }}
                      >
                        <Store size={32} />
                      </Avatar>
                      <Stack spacing={0.5} sx={{ flex: 1, minWidth: 0, pt: 0.5 }}>
                        <Typography variant="subtitle2" sx={{ fontWeight: 600, overflowWrap: "break-word" }}>
                          {row.name}
                        </Typography>
                        <Typography
                          variant="body2"
                          color="text.secondary"
                          sx={{
                            display: "-webkit-box",
                            WebkitBoxOrient: "vertical",
                            WebkitLineClamp: DESCRIPTION_LINES,
                            overflow: "hidden",
                            lineHeight: 1.5,
                            minHeight: `${DESCRIPTION_LINES * 1.5}em`,
                          }}
                        >
                          {row.description || "AI Hub"}
                        </Typography>
                      </Stack>
                    </Stack>

                    <Divider />

                    <Stack spacing={1} sx={{ flex: 1 }}>
                      <DetailRow label="Status">
                        <Stack direction="row" spacing={1.25} alignItems="center">
                          {row.listing?.updatedAt && row.listing.state !== "DRAFT" && (
                            <Typography variant="caption" color="text.secondary">
                              {formatRelativeTime(row.listing.updatedAt)}
                            </Typography>
                          )}
                          <Chip
                            size="small"
                            variant="outlined"
                            icon={<Circle fill="currentColor" size={8} />}
                            label={status.label}
                            color={status.color}
                            sx={statusChipSx}
                          />
                        </Stack>
                      </DetailRow>
                    </Stack>

                    {/* On a narrow card the link goes below the button. */}
                    <Stack direction="row" useFlexGap spacing={1} alignItems="center" flexWrap="wrap">
                      <Box sx={{ flex: "1 0 auto" }}>
                        {canPublish ? (
                          // As AI Workspace's portal card: publishing happens on the listing page.
                          <Button
                            variant="contained"
                            size="small"
                            fullWidth
                            sx={{ whiteSpace: "nowrap" }}
                            onClick={() => onOpenListing(row.handle)}
                            disabled={!row.listing && !canStartListing}
                            aria-label={`Configure & publish on ${row.name}`}
                          >
                            Configure & publish
                          </Button>
                        ) : canReadPortals ? (
                          // The listing page needs the portal record (portal read).
                          <Button
                            variant="outlined"
                            size="small"
                            fullWidth
                            onClick={() => onOpenListing(row.handle)}
                            disabled={!row.listing}
                            aria-label={`View listing on ${row.name}`}
                          >
                            View listing
                          </Button>
                        ) : null}
                      </Box>
                      <Button
                        variant="text"
                        size="small"
                        endIcon={<ExternalLink size={16} />}
                        component="a"
                        href={row.listing?.viewUrl}
                        target="_blank"
                        rel="noopener noreferrer"
                        disabled={!row.listing?.viewUrl}
                        sx={{ flexShrink: 0, whiteSpace: "nowrap" }}
                      >
                        View in portal
                      </Button>
                    </Stack>
                  </Stack>
                </Card>
              );
            })}
          </Box>
        )}
      </Stack>
    </Stack>
  );
}
