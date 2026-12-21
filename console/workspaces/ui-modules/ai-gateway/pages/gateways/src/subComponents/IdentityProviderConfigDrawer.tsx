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

import { useMemo, useState } from "react";
import { Link as RouterLink, generatePath } from "react-router-dom";
import {
  Alert,
  Box,
  Button,
  CircularProgress,
  Collapse,
  MenuItem,
  Stack,
  Tab,
  Tabs,
  Typography,
} from "@wso2/oxygen-ui";
import { KeyRound } from "@wso2/oxygen-ui-icons-react";
import { useListIdentityProviders } from "@agent-management-platform/api-client";
import { absoluteRouteMap, globalConfig } from "@agent-management-platform/types";
import {
  CommandBlock,
  getAgentManagerUrl,
  getInstalledChartVersion,
} from "@agent-management-platform/shared-component";
import {
  DrawerContent,
  DrawerHeader,
  DrawerWrapper,
  StateNotice,
  TextInput,
} from "@agent-management-platform/views";
import {
  buildKeyManagerConfig,
  buildKeyManagerValues,
  helmUpgradeCommand,
  KEY_MANAGER_VALUES_FILE,
} from "./gatewayKeyManagerConfig";
import {
  composeBundle,
  HELM_NAMESPACE,
  helmReleaseName,
  productChartRef,
} from "./selfHostedSetup";

const prefersReducedMotion = () =>
  typeof window !== "undefined" &&
  !!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

/** The setup steps' two ways to run the gateway, and a config.toml for any other. */
type Method = "helm" | "docker" | "toml";

// The setup steps' start command: a restart alone doesn't render config.toml again.
const DOCKER_RECREATE = "docker compose up -d --force-recreate --wait";

interface IdentityProviderConfigDrawerProps {
  open: boolean;
  onClose: () => void;
  orgId: string;
  /** The gateway's name, which names its Helm release in the setup steps. */
  gatewayName: string;
}

/**
 * Gives the entry that makes a self-hosted gateway accept an identity provider's tokens, for
 * each way the setup steps run it. Nothing is saved: the gateway's owner applies it.
 */
export function IdentityProviderConfigDrawer({
  open,
  onClose,
  orgId,
  gatewayName,
}: IdentityProviderConfigDrawerProps) {
  const [selectedId, setSelectedId] = useState("");
  const [method, setMethod] = useState<Method>("helm");
  const { data, isLoading, error } = useListIdentityProviders(
    { orgName: orgId },
    { enabled: open, silent: true },
  );

  // A gateway trusts tokens by their issuer and the keys at the JWKS URI, so a provider
  // without both has no entry to give.
  const providers = useMemo(
    () => (data?.list ?? []).filter((p) => p.issuer && p.jwksUri),
    [data],
  );
  const selected = providers.find((p) => p.id === selectedId);

  const inputs = {
    name: selected?.id ?? "",
    issuer: selected?.issuer ?? "",
    jwksUri: selected?.jwksUri ?? "",
    skipTlsVerify: selected?.jwksSkipTlsVerify ?? false,
  };
  const entry = buildKeyManagerConfig(inputs);
  const values = buildKeyManagerValues(inputs, `${getAgentManagerUrl()}/auth/external/jwks.json`);
  const upgrade = helmUpgradeCommand({
    release: helmReleaseName(gatewayName || "gateway"),
    chartRef: productChartRef(),
    version: getInstalledChartVersion() || "<version>",
    namespace: HELM_NAMESPACE,
  });
  const bundleDir = composeBundle(globalConfig.acpVersion ?? "").dir;

  const handleClose = () => {
    setSelectedId("");
    setMethod("helm");
    onClose();
  };

  return (
    <DrawerWrapper open={open} onClose={handleClose}>
      <DrawerHeader
        icon={<KeyRound size={24} />}
        title="Add identity provider"
        onClose={handleClose}
      />
      <DrawerContent>
        <Stack spacing={3}>
          <Typography variant="body2" color="text.secondary">
            A self-hosted gateway accepts tokens from the identity providers in its own
            configuration. Pick one of the organization&apos;s identity providers to get its
            entry.
          </Typography>

          {error ? (
            <Alert severity="error">
              Couldn&apos;t load the identity providers. Reload the page to try again.
            </Alert>
          ) : isLoading ? (
            <Box
              sx={{ display: "flex", justifyContent: "center", alignItems: "center", minHeight: 64 }}
            >
              <CircularProgress aria-label="Loading identity providers" />
            </Box>
          ) : providers.length === 0 ? (
            <StateNotice
              compact
              icon={KeyRound}
              title="No identity providers to add"
              description="Register an identity provider with an issuer and a JWKS URI first."
              actions={
                <Button
                  variant="outlined"
                  component={RouterLink}
                  to={generatePath(absoluteRouteMap.children.org.children.idps.path, { orgId })}
                >
                  Go to identity providers
                </Button>
              }
            />
          ) : (
            <TextInput
              select
              fullWidth
              label="Identity provider"
              value={selectedId}
              onChange={(e) => setSelectedId(e.target.value)}
              helperText={
                (data?.list.length ?? 0) > providers.length
                  ? "Identity providers without an issuer and a JWKS URI are not listed."
                  : undefined
              }
              slotProps={{
                select: {
                  displayEmpty: true,
                  renderValue: (v) =>
                    providers.find((p) => p.id === v)?.displayName ?? (
                      <Typography color="text.secondary">Select an identity provider</Typography>
                    ),
                },
              }}
            >
              {providers.map((p) => (
                <MenuItem key={p.id} value={p.id}>
                  {p.displayName}
                </MenuItem>
              ))}
            </TextInput>
          )}
        </Stack>

        {/* The gap sits inside the Collapse so it animates with the entry. */}
        <Collapse in={!!selected} unmountOnExit timeout={prefersReducedMotion() ? 0 : "auto"}>
          <Stack spacing={2} sx={{ pt: 3 }}>
            <Tabs
              value={method}
              onChange={(_, value: Method) => setMethod(value)}
              aria-label="How the gateway runs"
            >
              <Tab value="helm" label="Kubernetes (Helm)" />
              <Tab value="docker" label="Docker" />
              <Tab value="toml" label="config.toml" />
            </Tabs>
            {method === "helm" && (
              <Stack spacing={1}>
                <Typography variant="body2">
                  Add this to <code>{KEY_MANAGER_VALUES_FILE}</code>:
                </Typography>
                <CommandBlock display={values} copyLabel="Helm values" language="yaml" />
                <Typography variant="caption" color="text.secondary">
                  A values file replaces the whole list, so keep every identity provider the
                  gateway accepts in this one file.
                </Typography>
                <Typography variant="body2">Then upgrade the gateway&apos;s release:</Typography>
                <CommandBlock display={upgrade} copyLabel="upgrade command" />
                {/* --reuse-values keeps a list the file leaves out: an emptied list must stay. */}
                <Typography variant="caption" color="text.secondary">
                  To stop accepting its tokens, delete its entry and upgrade again. If no entries
                  are left, keep <code>keymanagers: []</code> in the file.
                </Typography>
              </Stack>
            )}
            {method === "docker" && (
              <Stack spacing={1}>
                <Typography variant="body2">
                  Add this entry to <code>{bundleDir}/gateway/config.toml.tmpl</code>:
                </Typography>
                <CommandBlock display={entry} copyLabel="identity provider entry" language="toml" />
                <Typography variant="body2">
                  Then recreate the gateway in <code>{bundleDir}/gateway-standalone</code>, which
                  renders its config from that file:
                </Typography>
                <CommandBlock display={DOCKER_RECREATE} copyLabel="recreate command" />
                <Typography variant="caption" color="text.secondary">
                  To stop accepting its tokens, remove the entry and recreate the gateway again.
                </Typography>
              </Stack>
            )}
            {method === "toml" && (
              <Stack spacing={1}>
                <Typography variant="body2">
                  Add this entry to the gateway&apos;s <code>config.toml</code>, then restart the
                  gateway:
                </Typography>
                <CommandBlock display={entry} copyLabel="identity provider entry" language="toml" />
                <Typography variant="caption" color="text.secondary">
                  To stop accepting its tokens, remove the entry and restart the gateway.
                </Typography>
              </Stack>
            )}
          </Stack>
        </Collapse>

        <Box display="flex" justifyContent="flex-start" sx={{ pt: 3 }}>
          <Button variant="outlined" onClick={handleClose}>
            Close
          </Button>
        </Box>
      </DrawerContent>
    </DrawerWrapper>
  );
}
