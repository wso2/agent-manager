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

import { type ReactNode, useEffect, useState } from "react";
import { Alert, Button, CircularProgress, Stack, Tab, Tabs, Typography } from "@wso2/oxygen-ui";
import {
  isGatewayActive,
  useCreateSelfHostedGatewayToken,
  useGetGateway,
  useRevokeSelfHostedGatewayToken,
  useSelfHostedGatewayTokens,
} from "@agent-management-platform/api-client";
import {
  CommandBlock,
  getAgentManagerUrl,
  getInstalledChartVersion,
} from "@agent-management-platform/shared-component";
import { globalConfig } from "@agent-management-platform/types";
import { useGatewayFeatures } from "@agent-management-platform/feature-management";
import {
  activeTokens,
  composeBundle,
  dockerCommands,
  HELM_NAMESPACE,
  productChartRef,
  helmCommands,
  helmReleaseName,
  hostOf,
  reconfigureToken,
  withPort,
} from "./selfHostedSetup";
import {
  beginGatewayTokenRequest,
  forgetRevokedGatewayToken,
  keepRequestedGatewayToken,
  useNewGatewayToken,
} from "./newGatewayToken";

const DEFAULT_CONTROL_PLANE_URL = "https://localhost:9243";
const TOKEN_PLACEHOLDER = "<your-gateway-token>";
function Step({ number, title, children }: { number: number; title: string; children: ReactNode }) {
  return (
    <Stack spacing={1}>
      <Typography variant="subtitle1" sx={{ fontWeight: 600 }}>
        {number}. {title}
      </Typography>
      {children}
    </Stack>
  );
}

const StepText = ({ children }: { children: ReactNode }) => (
  <Typography variant="body2" color="text.secondary">
    {children}
  </Typography>
);

interface SelfHostedSetupStepsProps {
  orgName: string;
  gatewayId: string;
  /** Called once the gateway connects, for a page that reads the gateway elsewhere. */
  onConnected?: () => void;
}

export function SelfHostedSetupSteps({
  orgName,
  gatewayId,
  onConnected,
}: SelfHostedSetupStepsProps) {
  // The token minted for this gateway, if this session still holds it (see
  // newGatewayToken). The server never returns it again, so without one the steps
  // offer Reconfigure. Read from the store, so it follows a late arrival or a revoke.
  const token = useNewGatewayToken(gatewayId);
  const [justReconfigured, setJustReconfigured] = useState(false);
  const [reconfiguring, setReconfiguring] = useState(false);
  const [reconfigureError, setReconfigureError] = useState<string | null>(null);
  const { canManageTokens } = useGatewayFeatures();

  const params = { orgName, gatewayId };
  // Read only when reconfiguring, so nothing loads on mount.
  const { refetch: refetchTokens } = useSelfHostedGatewayTokens(params, { enabled: false });
  const { mutateAsync: createToken } = useCreateSelfHostedGatewayToken();
  const { mutateAsync: revokeToken } = useRevokeSelfHostedGatewayToken();
  // Polls until the gateway connects; shares its cache with the page around the steps,
  // so that page sees the connection too.
  const {
    data: gateway,
    error: statusError,
    isFetching: checkingStatus,
    refetch: recheckStatus,
  } = useGetGateway(params, { pollUntilActive: true });
  const connected = isGatewayActive(gateway);
  // A failed check is reported even when an earlier one left gateway data: polling may
  // go on (and a later success clears the error), but a failure that persists must not
  // read as "still waiting". Polling stops when the gateway never loaded, hence the retry.
  const statusFailed = Boolean(statusError) && !connected;
  useEffect(() => {
    if (connected) onConnected?.();
    // Only the connection triggers it; a new callback identity must not.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [connected]);

  const [method, setMethod] = useState<"helm" | "docker">("helm");
  const cpUrl = withPort(globalConfig.gatewayControlPlaneUrl || DEFAULT_CONTROL_PLANE_URL);
  const jwksUrl = `${getAgentManagerUrl()}/auth/external/jwks.json`;
  const release = helmReleaseName(gateway?.name || "gateway");
  const host = hostOf(gateway?.vhost ?? "") || "<gateway-host>";
  const chartVersion = getInstalledChartVersion() || "<version>";
  const bundle = composeBundle(globalConfig.acpVersion ?? "");
  const settings = { cpUrl, jwksUrl, host };
  const helm = (secret: string) =>
    helmCommands({
      ...settings,
      gateway: gateway?.name || "gateway",
      token: secret,
      release,
      namespace: HELM_NAMESPACE,
      chartRef: productChartRef(),
      version: chartVersion,
    });
  const docker = (secret: string) =>
    dockerCommands({
      ...settings,
      name: gateway?.name || "gateway",
      token: secret,
      bundleUrl: bundle.url,
      dist: bundle.dir,
    });

  const handleReconfigure = async () => {
    setReconfiguring(true);
    setReconfigureError(null);
    const ticket = beginGatewayTokenRequest(gatewayId);
    try {
      await reconfigureToken(
        async () => {
          // A failed list must abort before anything is revoked or minted.
          const { data } = await refetchTokens({ throwOnError: true });
          return activeTokens(data?.list ?? []).map((t) => t.id);
        },
        async (tokenId) => {
          await revokeToken({ ...params, tokenId });
          // If minting fails after this, the steps must not keep offering a revoked token.
          forgetRevokedGatewayToken(gatewayId, tokenId);
        },
        async () => {
          const { token: newToken, tokenId } = await createToken(params);
          // Kept in the store, not in this component: if the user moved on to another
          // of the gateway's pages, that page can still show the token that replaced
          // the revoked ones. Dropped if a newer reconfigure started meanwhile, or if no
          // page for the gateway is open any more.
          keepRequestedGatewayToken(gatewayId, ticket, newToken, tokenId);
          return newToken;
        },
      );
      setJustReconfigured(true);
    } catch (e) {
      setReconfigureError(e instanceof Error ? e.message : "Failed to generate a new token.");
    } finally {
      setReconfiguring(false);
    }
  };

  const reconfigurePrompt = canManageTokens ? (
    <Stack spacing={1} alignItems="flex-start">
      <StepText>
        A gateway you already set up keeps working with its previous token. To get a new token and
        a fresh command, click Reconfigure. This revokes the previous tokens.
      </StepText>
      <Button variant="outlined" onClick={handleReconfigure} disabled={reconfiguring}>
        Reconfigure
      </Button>
    </Stack>
  ) : (
    <StepText>The registration token is shown only once, when it is generated.</StepText>
  );

  const tokenNote = (
    <>
      {justReconfigured && (
        <Alert severity="success">
          New configuration generated. Use the command below; the token is shown only once.
        </Alert>
      )}
      {!justReconfigured && token && (
        <Alert severity="info">Copy the command now; the token is not shown again.</Alert>
      )}
    </>
  );

  const copyToken = token ?? TOKEN_PLACEHOLDER;
  // Each step shows the placeholder and copies the token.
  const helmShown = helm(TOKEN_PLACEHOLDER);
  const helmCopied = helm(copyToken);
  const dockerShown = docker(TOKEN_PLACEHOLDER);
  const dockerCopied = docker(copyToken);

  const helmSteps = (
    <>
      <Step number={1} title="Store the registration token">
        {token ? (
          <>
            {tokenNote}
            <StepText>
              Create the namespace the gateway runs in, and a Secret with the token in it.
            </StepText>
            <CommandBlock
              display={helmShown.secret}
              copyValue={helmCopied.secret}
              copyLabel="token Secret command"
            />
          </>
        ) : (
          reconfigurePrompt
        )}
      </Step>
      <Step number={2} title="Write the gateway's settings">
        <StepText>
          The gateway&apos;s settings go in a values file. ACP&apos;s certificate is verified: for
          a private CA, or if agents sign in with a ThunderID, see &quot;Bring your own
          gateway&quot; in the chart&apos;s README (helm show readme) for the lines to add.
        </StepText>
        <CommandBlock display={helmShown.values} copyLabel="values file command" />
      </Step>
      <Step number={3} title="Install the chart in gateway mode">
        <StepText>
          The same chart ACP is installed from, at its version: mode gateway installs
          only the gateway.
        </StepText>
        <CommandBlock display={helmShown.install} copyLabel="install command" />
        <StepText>After a new token, update the Secret and restart the controller:</StepText>
        <CommandBlock display={helmShown.restart} copyLabel="restart command" />
      </Step>
    </>
  );

  const dockerSteps = (
    <>
      <Step number={1} title="Download the gateway">
        <StepText>
          The release&apos;s Docker Compose bundle carries the gateway in gateway-standalone.
          Each gateway gets a folder and a Compose project of its own; a second one on the same
          machine also needs its own GATEWAY_PORT in .env (19080 is the default).
        </StepText>
        <CommandBlock display={dockerShown.download} copyLabel="download command" />
      </Step>
      <Step number={2} title="Configure the gateway">
        {token ? (
          <>
            {tokenNote}
            <StepText>
              Write the gateway&apos;s settings to .env. If agents sign in with a ThunderID, also
              set GATEWAY_THUNDER_ISSUER and GATEWAY_THUNDER_JWKS_URL.
            </StepText>
            <CommandBlock
              display={dockerShown.configure}
              copyValue={dockerCopied.configure}
              copyLabel="configure command"
            />
            <StepText>
              The gateway verifies ACP&apos;s certificate, which must name the host in
              GATEWAY_CONTROLPLANE_URL. If it is self-signed or from a private CA, put the
              CA&apos;s PEM file in a folder and, after running the command above (it rewrites
              .env), add GATEWAY_CONTROLPLANE_CA_DIR=./ca (or the folder&apos;s full path) to .env.
            </StepText>
          </>
        ) : (
          reconfigurePrompt
        )}
      </Step>
      <Step number={3} title="Start the gateway">
        <CommandBlock display={dockerShown.start} copyLabel="start command" />
      </Step>
    </>
  );

  return (
    <Stack spacing={2}>
      {reconfigureError && <Alert severity="error">{reconfigureError}</Alert>}
      <Tabs
        value={method}
        onChange={(_, value: "helm" | "docker") => setMethod(value)}
        aria-label="How to run the gateway"
      >
        <Tab value="helm" label="Kubernetes (Helm)" />
        <Tab value="docker" label="Docker" />
      </Tabs>
      <Stack spacing={3}>
        {method === "helm" ? helmSteps : dockerSteps}
        <Step number={method === "helm" ? 3 : 4} title="Wait for the gateway to connect">
          {connected && <Alert severity="success">The gateway is connected and active.</Alert>}
          {!connected && statusFailed && (
            <Alert
              severity="warning"
              action={
                <Button
                  color="inherit"
                  size="small"
                  disabled={checkingStatus}
                  onClick={() => void recheckStatus()}
                >
                  Try again
                </Button>
              }
            >
              Couldn&apos;t check whether the gateway has connected.
            </Alert>
          )}
          {!connected && !statusFailed && (
            <Stack direction="row" spacing={1.5} alignItems="center" role="status">
              <CircularProgress size={16} />
              <StepText>
                Waiting for the gateway to connect to the control plane. This updates on its own
                once the gateway is running.
              </StepText>
            </Stack>
          )}
        </Step>
      </Stack>
    </Stack>
  );
}
