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

import { Box, Card, CardContent, Stack, Typography } from "@wso2/oxygen-ui";
import { PortalEvents } from "./PortalEvents";

export interface ConnectPortalCardProps {
  orgId?: string;
  /** The portal's id: its webhook secret's referenceId. */
  portalId: string;
  portalHandle: string;
  portalName: string;
}

/** Portal events: the portal → control plane direction, set up by hand from these steps. */
export function ConnectPortalCard({
  orgId,
  portalId,
  portalHandle,
  portalName,
}: ConnectPortalCardProps) {
  return (
    <Card variant="outlined">
      <CardContent>
        <Stack spacing={2}>
          <Box>
            <Typography variant="h6">Portal events</Typography>
            <Typography variant="body2" color="text.secondary">
              Lets the portal send subscription plan and subscription changes here.
            </Typography>
          </Box>
          {/* Keyed so another portal's page starts clean: no issued secret carries over. */}
          <PortalEvents
            key={`${orgId}/${portalId}`}
            orgId={orgId}
            portalId={portalId}
            portalHandle={portalHandle}
            portalName={portalName}
          />
        </Stack>
      </CardContent>
    </Card>
  );
}
