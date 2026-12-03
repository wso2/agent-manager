/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License. You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied. See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { Button, Divider, Stack, Typography } from "@wso2/oxygen-ui";
import { ExternalLink } from "@wso2/oxygen-ui-icons-react";

// The console the agent's delegated access is set up in: Identity Platform
// (CP_MANAGED) or the environment's own ThunderID instance (LEGACY_DIRECT).
export type DelegatedAccessTarget = "identityPlatform" | "thunder";

interface DelegatedAccessSectionProps {
  target: DelegatedAccessTarget;
  consoleUrl?: string;
  orgName: string;
  projectName: string;
  identityId?: string;
  isExternal: boolean;
}

/**
 * Parses a console base URL, returning undefined when it is unset, still an
 * unsubstituted placeholder (e.g. "$IDENTITY_PLATFORM_URL"), or unsafe to
 * link to. Exported so callers can tell whether a console is configured at all.
 */
export function resolveBaseUrl(consoleUrl?: string): URL | undefined {
  const base = consoleUrl?.trim();
  if (!base || base.startsWith("//")) return undefined;

  let destination: URL;
  try {
    destination = base.startsWith("/")
      ? new URL(base, window.location.origin)
      : new URL(base);
  } catch {
    return undefined;
  }
  if (
    !["https:", "http:"].includes(destination.protocol) ||
    (base.startsWith("/") && destination.origin !== window.location.origin) ||
    destination.username ||
    destination.password
  ) {
    return undefined;
  }
  return destination;
}

/**
 * Picks the console to link to, or undefined to hide the section. Waits for the
 * runtime config so a CP_MANAGED agent is never briefly linked to ThunderID, and
 * hides the ThunderID target on SaaS, whose users can't reach those consoles.
 */
export function chooseDelegatedAccessTarget(
  runtimeConfig: { identityControlPlaneEnabled?: boolean } | undefined,
  identityPlatformConsoleUrl?: string,
): DelegatedAccessTarget | undefined {
  if (!runtimeConfig) return undefined;
  if (runtimeConfig.identityControlPlaneEnabled === true) return "identityPlatform";
  return resolveBaseUrl(identityPlatformConsoleUrl) ? undefined : "thunder";
}

const isSafeSegment = (value?: string) =>
  Boolean(value) && value !== "." && value !== "..";

export function DelegatedAccessSection({
  target,
  consoleUrl,
  orgName,
  projectName,
  identityId,
  isExternal,
}: DelegatedAccessSectionProps) {
  const destination = resolveBaseUrl(consoleUrl);
  if (!destination) return null;

  const basePath = `${destination.origin}${destination.pathname.replace(/\/+$/, "")}`;
  const isThunder = target === "thunder";

  let href: string | undefined;
  if (identityId && isSafeSegment(identityId)) {
    if (isThunder) {
      // ThunderID serves its console at the host root, whatever the issuer's path.
      href = `${destination.origin}/console/agents/${encodeURIComponent(identityId)}`;
    } else if (isSafeSegment(orgName) && isSafeSegment(projectName)) {
      href = `${basePath}/organizations/${encodeURIComponent(orgName)}/projects/${encodeURIComponent(projectName)}/agents/${encodeURIComponent(identityId)}`;
    }
  }

  const credentialsStep = isExternal
    ? "Use this environment’s token endpoint and Agent ID credentials in your external runtime."
    : "Use the Agent ID credentials available to your hosted agent.";

  return (
    <>
      <Divider />
      <Stack spacing={1.5}>
        <Typography variant="subtitle1" component="h2">
          Delegated Access (OBO)
        </Typography>
        <Typography variant="body2" color="text.secondary">
          Let this agent act on behalf of a signed-in user.
        </Typography>
        <Stack component="ol" spacing={0.5} sx={{ m: 0, pl: 2.5 }}>
          {isThunder ? (
            <>
              <Typography component="li" variant="body2" color="text.secondary">
                Open this agent in this environment’s ThunderID console and sign
                in with that environment’s ThunderID admin credentials.
              </Typography>
              <Typography component="li" variant="body2" color="text.secondary">
                On the <strong>Advanced</strong> tab, turn on{" "}
                <strong>Delegated mode</strong>, add the redirect URI your agent
                uses for user sign-in, and save.
              </Typography>
            </>
          ) : (
            <>
              <Typography component="li" variant="body2" color="text.secondary">
                In Identity Platform, open <strong>Advanced</strong> and configure
                delegated access.
              </Typography>
              <Typography component="li" variant="body2" color="text.secondary">
                Deploy the configuration to this environment.
              </Typography>
            </>
          )}
          <Typography component="li" variant="body2" color="text.secondary">
            {credentialsStep}
          </Typography>
        </Stack>
        {href ? (
          <Button
            component="a"
            href={href}
            target="_blank"
            rel="noopener noreferrer"
            variant="outlined"
            size="small"
            startIcon={<ExternalLink size={16} />}
            sx={{ alignSelf: "flex-start" }}
          >
            {isThunder ? "Open in ThunderID console" : "Configure in Identity Platform"}
          </Button>
        ) : (
          <Typography variant="body2" color="text.secondary">
            Setup is available once the agent has an active Agent ID in this
            environment.
          </Typography>
        )}
      </Stack>
    </>
  );
}
