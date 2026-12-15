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

import { useMemo } from "react";
import { Alert, Box, Button, CircularProgress, Stack, Typography } from "@wso2/oxygen-ui";
import { Edit, KeyRound, ShieldCheck, Trash } from "@wso2/oxygen-ui-icons-react";
import {
  extractServerErrorMessage,
  useGetOAuth2Key,
  useListIdentityProviders,
} from "@agent-management-platform/api-client";
import { DrawerContent, DrawerHeader, DrawerWrapper } from "@agent-management-platform/views";
import type { OAuth2Key } from "@agent-management-platform/types";
import { useIdentityProviderFeatures } from "@agent-management-platform/feature-management";
import { keyPropertyText } from "../form/keyProperties";
import { CopyField } from "./CopyField";

interface OAuth2KeyDrawerProps {
  orgName: string;
  /** The key from the list; the drawer reads its properties back from the identity provider. */
  oauth2Key: OAuth2Key | null;
  onClose: () => void;
  /** Left out for a user who may not get tokens with keys. */
  onGetToken?: (key: OAuth2Key) => void;
  /** Left out for a user who may not edit keys. */
  onEdit?: (key: OAuth2Key) => void;
  /** Left out for a user who may not delete keys. */
  onDelete?: (key: OAuth2Key) => void;
}

/**
 * A key's details, read back from its identity provider, as the API Portal's view of a key shows
 * them: its identity provider and properties, with the row's actions.
 */
export function OAuth2KeyDrawer(props: OAuth2KeyDrawerProps) {
  const { canView } = useIdentityProviderFeatures();
  return <OAuth2KeyDrawerContent {...props} canViewIdentityProviders={canView} />;
}

function OAuth2KeyDrawerContent({
  orgName,
  oauth2Key,
  onClose,
  onGetToken,
  onEdit,
  onDelete,
  canViewIdentityProviders,
}: OAuth2KeyDrawerProps & { canViewIdentityProviders: boolean }) {
  const detail = useGetOAuth2Key({ orgName, keyId: oauth2Key?.id });
  // The properties the key form showed, from the key's identity provider, for their labels and
  // the labels of the options chosen. The list is cached by the pages that list it; a property
  // it does not name shows its wire name and value.
  // Only for labels: without identity provider read access, wire names are shown instead.
  const idps = useListIdentityProviders(
    { orgName },
    { enabled: canViewIdentityProviders, silent: true },
  );
  const declaredProperty = useMemo(() => {
    const declared =
      idps.data?.list.find((i) => i.id === oauth2Key?.identityProviderId)?.keyProperties ?? [];
    return (name: string) => declared.find((p) => p.name === name);
  }, [idps.data, oauth2Key?.identityProviderId]);

  const properties = Object.entries(detail.data?.properties ?? {});

  return (
    <DrawerWrapper open={!!oauth2Key} onClose={onClose}>
      <DrawerHeader icon={<KeyRound size={24} />} title="OAuth2 Client" onClose={onClose} />
      <DrawerContent>
        {oauth2Key && (
          <Stack spacing={2}>
            <Typography variant="subtitle1">{oauth2Key.displayName}</Typography>
            <Box>
              <Typography variant="body2" color="text.secondary">
                Identity Provider
              </Typography>
              <Typography variant="body2">{oauth2Key.identityProviderDisplayName}</Typography>
            </Box>
            {/* Where to get tokens with the client, which a user without identity provider read
                access finds nowhere else. Only the key's own read returns it. */}
            {detail.data?.tokenEndpoint && (
              <CopyField label="Token Endpoint" value={detail.data.tokenEndpoint} />
            )}
            {detail.isLoading && (
              <Box display="flex" justifyContent="center" alignItems="center" minHeight={64}>
                <CircularProgress size={24} aria-label="Loading OAuth2 client details" />
              </Box>
            )}
            {!!detail.error && (
              <Alert severity="warning">
                {extractServerErrorMessage(detail.error) ?? "Could not load this client."}
              </Alert>
            )}
            {properties.length > 0 && (
              <Box
                component="dl"
                sx={{ m: 0, display: "grid", gridTemplateColumns: "auto 1fr", gap: 1 }}
              >
                {properties.map(([name, value]) => (
                  <Box key={name} sx={{ display: "contents" }}>
                    <Typography component="dt" variant="body2" color="text.secondary">
                      {declaredProperty(name)?.label ?? name}
                    </Typography>
                    <Typography component="dd" variant="body2" sx={{ m: 0, wordBreak: "break-all" }}>
                      {keyPropertyText(value, declaredProperty(name))}
                    </Typography>
                  </Box>
                ))}
              </Box>
            )}
            <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
              {onGetToken && (
                <Button
                  variant="outlined"
                  startIcon={<ShieldCheck size={16} />}
                  onClick={() => onGetToken(oauth2Key)}
                >
                  Get token
                </Button>
              )}
              {onEdit && (
                <Button
                  variant="outlined"
                  startIcon={<Edit size={16} />}
                  onClick={() => onEdit(oauth2Key)}
                >
                  Edit
                </Button>
              )}
              {onDelete && (
                <Button
                  variant="outlined"
                  color="error"
                  startIcon={<Trash size={16} />}
                  onClick={() => onDelete(oauth2Key)}
                >
                  Delete
                </Button>
              )}
            </Stack>
          </Stack>
        )}
      </DrawerContent>
    </DrawerWrapper>
  );
}
