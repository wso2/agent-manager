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

import { useState } from "react";
import { Button, Card, Stack, Typography } from "@wso2/oxygen-ui";
import { Plus } from "@wso2/oxygen-ui-icons-react";
import {
  useGatewayFeatures,
  useIdentityProviderFeatures,
} from "@agent-management-platform/feature-management";
import { IdentityProviderConfigDrawer } from "./IdentityProviderConfigDrawer";

interface GatewayIdentityProvidersCardProps {
  orgId: string;
  gatewayName: string;
}

/**
 * A self-hosted gateway's identity providers live in its own configuration, so this card only
 * hands out the entry to add; the platform records nothing.
 */
export function GatewayIdentityProvidersCard({
  orgId,
  gatewayName,
}: GatewayIdentityProvidersCardProps) {
  const [open, setOpen] = useState(false);
  const { canWrite } = useGatewayFeatures();
  const { canView: canReadIdentityProviders } = useIdentityProviderFeatures();

  // Configuring the gateway is a gateway change, and the entry comes from an identity provider.
  if (!canWrite || !canReadIdentityProviders) return null;

  return (
    <Card variant="outlined" sx={{ p: 3 }}>
      <Stack
        direction={{ xs: "column", sm: "row" }}
        spacing={2}
        justifyContent="space-between"
        alignItems={{ xs: "flex-start", sm: "center" }}
      >
        <Stack spacing={0.5}>
          <Typography variant="h6">Identity providers</Typography>
          <Typography variant="body2" color="text.secondary">
            The gateway accepts tokens from the identity providers in its own configuration.
          </Typography>
        </Stack>
        <Button variant="outlined" startIcon={<Plus size={16} />} onClick={() => setOpen(true)}>
          Add identity provider
        </Button>
      </Stack>
      <IdentityProviderConfigDrawer
        open={open}
        onClose={() => setOpen(false)}
        orgId={orgId}
        gatewayName={gatewayName}
      />
    </Card>
  );
}
