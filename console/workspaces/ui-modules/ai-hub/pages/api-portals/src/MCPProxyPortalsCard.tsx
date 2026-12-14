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

import { useListMCPProxyPublications } from "@agent-management-platform/api-client";
import type { MCPProxy } from "@agent-management-platform/types";
import { PortalsPublishCard } from "./PortalsPublishCard";

interface MCPProxyPortalsCardProps {
  orgName: string;
  proxy: MCPProxy;
  /** The caller may publish. */
  canPublish: boolean;
  /** The caller may list the organization's portals; else only portals with a listing show. */
  canReadPortals: boolean;
  /** Opens the listing page for a portal, where the MCP server is published. */
  onOpenListing: (portalHandle: string) => void;
}

/**
 * Every API portal the organization publishes to, each with this MCP server's
 * status there and its publish actions (see PortalsPublishCard).
 */
export function MCPProxyPortalsCard({
  orgName,
  proxy,
  canPublish,
  canReadPortals,
  onOpenListing,
}: MCPProxyPortalsCardProps) {
  const listingsQuery = useListMCPProxyPublications({ orgName, proxyId: proxy.id });

  return (
    <PortalsPublishCard
      orgName={orgName}
      itemNoun="MCP proxy"
      listings={listingsQuery.data?.list}
      listingsLoading={listingsQuery.isLoading}
      listingsError={listingsQuery.error}
      onRetryListings={() => void listingsQuery.refetch()}
      canPublish={canPublish}
      canReadPortals={canReadPortals}
      onOpenListing={onOpenListing}
    />
  );
}
