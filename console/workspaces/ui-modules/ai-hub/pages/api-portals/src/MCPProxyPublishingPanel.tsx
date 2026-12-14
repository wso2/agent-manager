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

import { generatePath, useLocation, useNavigate } from "react-router-dom";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { returnToState } from "@agent-management-platform/views";
import { absoluteRouteMap, type MCPProxyTabProps } from "@agent-management-platform/types";
import { MCPProxyPortalsCard } from "./MCPProxyPortalsCard";

/**
 * The API portals section of an organization MCP server's page (the AI
 * Gateway's): each portal with the server's status there and its publish
 * actions; Configure & publish opens the listing page.
 */
export function MCPProxyPublishingPanel({ orgName, proxy }: MCPProxyTabProps) {
  // Publishing names a portal and works on its draft, so it needs both in view.
  const canReadPortals = useFeatureAccess("api_portal_read");
  const canReadDraft = useFeatureAccess("api_portal_draft_read");
  const canDraft = useFeatureAccess("api_portal_draft_update");
  const mayPublish = useFeatureAccess("api_portal_mcp_proxy_publish");
  const canPublish = (canDraft || mayPublish) && canReadDraft && canReadPortals;
  const navigate = useNavigate();
  const location = useLocation();
  const listingNode =
    absoluteRouteMap.children.org.children.mcpProxies.children.view.children.publish;

  const openListing = (portalHandle: string) =>
    navigate(generatePath(listingNode.path, { orgId: orgName, portalHandle, proxyId: proxy.id }), {
      state: returnToState(location),
    });

  return (
    <MCPProxyPortalsCard
      orgName={orgName}
      proxy={proxy}
      canPublish={canPublish}
      canReadPortals={canReadPortals}
      onOpenListing={openListing}
    />
  );
}
