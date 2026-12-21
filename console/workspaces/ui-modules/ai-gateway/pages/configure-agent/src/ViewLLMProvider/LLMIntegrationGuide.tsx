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

import React, { type Dispatch, type SetStateAction } from "react";
import {
  DrawerContent,
  DrawerHeader,
  DrawerWrapper,
  TextInput,
} from "@agent-management-platform/views";
import { CommandBlock } from "@agent-management-platform/shared-component";
import {
  Alert,
  Box,
  Divider,
  FormLabel,
  Stack,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
} from "@wso2/oxygen-ui";
import { BookOpen } from "@wso2/oxygen-ui-icons-react";
import type { useUpdateAgentModelConfig } from "@agent-management-platform/api-client";
import type {
  AgentModelConfigResponse,
  AuthInfo,
  CatalogLLMProviderEntry,
  ProviderConfig,
} from "@agent-management-platform/types";
import { EnvironmentVariablesGuideDrawer } from "../Configure/subComponents/EnvironmentVariablesGuideDrawer";
import {
  EXAMPLE_MODEL_BY_TEMPLATE,
  getClientSetupSnippet,
  getExampleRequest,
} from "./clientSnippets";
import { generateDisplayName } from "./llmConfigForm";

export interface LLMIntegrationGuideProps {
  /** Whether the page offers the panel at all; renders nothing otherwise. */
  showPanel: boolean;
  isExternal: boolean;
  config: AgentModelConfigResponse;
  /** The saved provider configuration of the selected environment. */
  providerConfig: ProviderConfig | undefined;
  catalogProvider: CatalogLLMProviderEntry | undefined;
  templateDisplayName: string | undefined;
  /** The credentials issued when the config was created, per environment, from the route state. */
  authInfoByEnv: Record<string, AuthInfo> | undefined;
  selectedEnvName: string;
  envVarNames: Record<string, string>;
  setEnvVarNames: Dispatch<SetStateAction<Record<string, string>>>;
  snippetTab: number;
  setSnippetTab: (tab: number) => void;
  panelOpen: boolean;
  setPanelOpen: (open: boolean) => void;
  canWrite: boolean;
  /** Leaves for the config listing, past the unsaved-changes guard. */
  onLeave: () => void;
  handleSave: () => void;
  isDirty: boolean;
  updateConfig: Pick<
    ReturnType<typeof useUpdateAgentModelConfig>,
    "isPending" | "isError" | "error"
  >;
  hasInvalidNames: boolean;
}

/**
 * The panel the page header button opens: for an external agent, how to call the LLM proxy
 * (endpoint, credentials and a cURL example); otherwise the environment variables the agent
 * gets, which can be renamed, with an integration guide of client snippets.
 */
export const LLMIntegrationGuide: React.FC<LLMIntegrationGuideProps> = ({
  showPanel,
  isExternal,
  config,
  providerConfig,
  catalogProvider,
  templateDisplayName,
  authInfoByEnv,
  selectedEnvName,
  envVarNames,
  setEnvVarNames,
  snippetTab,
  setSnippetTab,
  panelOpen,
  setPanelOpen,
  canWrite,
  onLeave,
  handleSave,
  isDirty,
  updateConfig,
  hasInvalidNames,
}) => {
  const apiKeyValue = providerConfig?.authInfo?.value;

  // Stored per proxy, so only the server knows it — absent stays absent here
  // rather than being guessed at. A proxy that requires no credential at all
  // reports neither, so authHeaderName being falsy means "no auth", not "header".
  const authHeaderName = providerConfig?.authInfo?.name;
  const authIn = providerConfig?.authInfo?.in;
  const isQueryAuth = authIn === "query";

  const envVarReferenceRows = (config.environmentVariables ?? []).map((envVar) => ({
    key: envVar.key,
    name: envVarNames[envVar.key] ?? envVar.name,
    description: generateDisplayName(envVar.key),
  }));

  const authCodeChip = (value: string) => (
    <Box
      component="code"
      sx={{ px: 0.5, py: 0.125, borderRadius: 0.5, bgcolor: "action.hover", fontFamily: "monospace" }}
    >
      {value}
    </Box>
  );
  const authRequirementNote = !authHeaderName ? (
    "No authentication is required to call this proxy."
  ) : isQueryAuth ? (
    <>
      Requests must carry the API key in the {authCodeChip(authHeaderName)} query parameter (e.g.
      appended to the URL as{" "}
      <Box component="code" sx={{ fontFamily: "monospace" }}>?{authHeaderName}=&lt;api-key&gt;</Box>) —
      the SDK client below doesn&apos;t set this for you.
    </>
  ) : (
    <>
      Requests must carry the API key in the {authCodeChip(authHeaderName)} header.
      The snippet sets it for you.
    </>
  );

  const integrationGuide = (
    <>
      <Divider sx={{ my: 2 }} />
      <Stack spacing={2}>
        <Stack spacing={0.5}>
          <Typography variant="subtitle1" fontWeight={600}>Integration Guide</Typography>
          <Typography variant="body2" color="text.secondary">
            Copy the snippet below into your agent code. The environment variables will be
            injected automatically at runtime — do not hardcode their values.
          </Typography>
          <Typography variant="body2" color="text.secondary">{authRequirementNote}</Typography>
        </Stack>
        <ToggleButtonGroup
          size="small"
          value={snippetTab}
          exclusive
          color="primary"
          onChange={(_, v: number | null) => { if (v !== null) setSnippetTab(v); }}
        >
          <ToggleButton value={0} sx={{ textTransform: "none" }}>Python</ToggleButton>
          <ToggleButton value={1} sx={{ textTransform: "none" }}>Copilot prompt</ToggleButton>
        </ToggleButtonGroup>

        {snippetTab === 0 && (
          <CommandBlock
            language="python"
            copyLabel="Python snippet"
            analyticsId="code"
            display={(() => {
              const clientSetup = getClientSetupSnippet(
                catalogProvider?.template,
                config.environmentVariables.map((ev) => ev.key),
                authHeaderName,
                authIn,
              );
              const imports = ["import os"];
              if (clientSetup) imports.push(clientSetup.importLine);
              const envVars = config.environmentVariables.map(
                (envVar) =>
                  `${envVar.key} = os.environ.get('${envVarNames[envVar.key] ?? envVar.name}')`,
              );
              const parts = [imports.join("\n"), "", ...envVars];
              if (clientSetup) parts.push("", clientSetup.setup);
              return parts.join("\n");
            })()}
          />
        )}

        {snippetTab === 1 && (
          <CommandBlock
            language="markdown"
            copyLabel="Copilot prompt"
            analyticsId="code"
            display={(() => {
              const providerName = templateDisplayName
                ?? catalogProvider?.name
                ?? providerConfig?.providerName
                ?? "the LLM provider";
              const envVarList = config.environmentVariables
                .map(
                  (ev) =>
                    `- ${generateDisplayName(ev.key)}: \`${envVarNames[ev.key] ?? ev.name}\``,
                )
                .join("\n");
              return [
                `Update my code to use ${providerName}.`,
                "",
                "Environment variables that will be injected at runtime:",
                envVarList,
                "",
                "Requirements:",
                `- Read the environment variables listed above to configure the client for ${providerName}.`,
                authHeaderName
                  ? `- Initialize the ${providerName} client with the URL and API key from those variables.`
                  : `- Initialize the ${providerName} client with the URL from those variables.`,
                authHeaderName && !isQueryAuth
                  ? `- Send the API key in the \`${authHeaderName}\` request header. The SDK's own authentication header is not sufficient, so set this one explicitly (e.g. via the client's default/extra headers).`
                  : null,
                authHeaderName && isQueryAuth
                  ? `- Send the API key in the \`${authHeaderName}\` query parameter (e.g. appended to the URL as \`?${authHeaderName}=<api-key>\`), not as a header.`
                  : null,
                "- Do not hardcode any secrets or endpoint URLs.",
                "- Keep the rest of my code unchanged.",
              ]
                .filter(Boolean)
                .join("\n");
            })()}
          />
        )}
      </Stack>
    </>
  );

  const envVarsPanel = showPanel && (
    isExternal && providerConfig ? (
      <DrawerWrapper
        open={panelOpen}
        onClose={() => setPanelOpen(false)}
        minWidth={640}
        maxWidth={640}
      >
        <DrawerHeader
          icon={<BookOpen size={24} />}
          title="Connect to LLM Provider"
          onClose={() => setPanelOpen(false)}
        />
        <DrawerContent>
          {(() => {
            const authEntry = authInfoByEnv?.[selectedEnvName];
            const apiKeyEnvVar = config.environmentVariables?.find((ev) => ev.key === "apikey");
            // A proxy that requires no credential reports neither an entry nor a
            // stored name — that's "no auth", not an unknown header to guess at.
            const noAuthRequired = !authEntry?.name && !authHeaderName;
            // Matches how the URL and key below degrade when unknown, so the
            // sample is never a working-looking command with an invented header.
            const headerName = authEntry?.name || authHeaderName || "<header-name>";
            const headerValue = authEntry?.value || (apiKeyEnvVar ? `$${apiKeyEnvVar.name}` : "<api-key>");
            const entryIsQueryAuth = (authEntry?.in || authIn) === "query";
            const endpointUrl = providerConfig.url || "<endpoint-url>";
            const exampleModel =
              EXAMPLE_MODEL_BY_TEMPLATE[catalogProvider?.template ?? ""] ?? "<model-id>";
            const exampleRequest = getExampleRequest(catalogProvider?.template, exampleModel);
            const requestUrl = `'${endpointUrl}${exampleRequest.path}'`;
            const curlCode = [
              `curl -X POST ${requestUrl}`,
              // curl sends -d as application/x-www-form-urlencoded unless told
              // otherwise, which every OpenAI-compatible endpoint rejects.
              `  --header "Content-Type: application/json"`,
              ...exampleRequest.headers.map((h) => `  --header "${h}"`),
              !noAuthRequired && !entryIsQueryAuth ? `  --header "${headerName}: ${headerValue}"` : null,
              // curl encodes the value but expects the name pre-encoded, hence the
              // asymmetry — the value is often a shell variable to expand.
              !noAuthRequired && entryIsQueryAuth
                ? `  --url-query "${encodeURIComponent(headerName)}=${headerValue}"`
                : null,
              `  -d '${exampleRequest.body}'`,
            ]
              .filter(Boolean)
              .join(" \\\n");
            return (
              <Stack spacing={2}>
                {!authEntry && noAuthRequired && (
                  <Alert severity="info">
                    <Typography variant="body2">
                      This proxy requires no credential. To route your agent&apos;s traffic through
                      the governance layer, configure your client with the endpoint below.
                    </Typography>
                  </Alert>
                )}
                {!authEntry && !noAuthRequired && (
                  <Alert severity="info">
                    <Typography variant="body2">
                      The credentials for this provider were issued during initial setup. To route
                      your agent&apos;s traffic through the governance layer, configure your client
                      with the provided endpoint and API key.
                    </Typography>
                    <Typography variant="body2" sx={{ mt: 1, fontWeight: 600 }}>
                      Security Reminder: Credentials are only displayed once at creation time.
                    </Typography>
                  </Alert>
                )}
                {authEntry && (
                  <>
                    <Alert severity="info">
                      <Typography variant="body2">
                        To route your agent&apos;s LLM traffic through the governance layer,
                        configure your client with the credentials below.
                      </Typography>
                    </Alert>
                    <Alert severity="warning">
                      <Typography variant="body2" fontWeight={600}>
                        Make sure to copy your API key now — you will not be able to see it again.
                      </Typography>
                    </Alert>
                  </>
                )}
                {Boolean(providerConfig.url) && (
                  <TextInput
                    label="Endpoint URL"
                    value={providerConfig.url ?? ""}
                    copyable
                    copyTooltipText="Copy Endpoint URL"
                    slotProps={{ input: { readOnly: true } }}
                    size="small"
                  />
                )}
                {authEntry && (
                  <TextInput
                    label={authEntry.in === "query" ? "Query Parameter Name" : "Header Name"}
                    value={authEntry.name}
                    copyable
                    copyTooltipText={authEntry.in === "query" ? "Copy Query Parameter Name" : "Copy Header Name"}
                    slotProps={{ input: { readOnly: true } }}
                    size="small"
                  />
                )}
                {authEntry?.value && (
                  <TextInput
                    label="API Key"
                    type="password"
                    value={authEntry.value}
                    copyable
                    copyTooltipText="Copy API Key"
                    slotProps={{ input: { readOnly: true } }}
                    size="small"
                  />
                )}
                {apiKeyValue && (
                  <TextInput
                    label="API Key"
                    type="password"
                    value={apiKeyValue}
                    copyable
                    copyTooltipText="Copy API Key"
                    slotProps={{ input: { readOnly: true } }}
                    size="small"
                  />
                )}
                <Box>
                  <FormLabel sx={{ display: "block", mb: 0.5 }}>Example cURL</FormLabel>
                  <CommandBlock display={curlCode} language="bash" copyLabel="cURL command" analyticsId="curl" />
                </Box>
              </Stack>
            );
          })()}
        </DrawerContent>
      </DrawerWrapper>
    ) : (
      <EnvironmentVariablesGuideDrawer
        open={panelOpen}
        onClose={() => setPanelOpen(false)}
        onCancel={() => {
          setPanelOpen(false);
          onLeave();
        }}
        onSave={canWrite ? handleSave : undefined}
        isDirty={isDirty}
        isSaving={updateConfig.isPending}
        hasInvalidNames={hasInvalidNames}
        error={updateConfig.isError ? updateConfig.error : undefined}
        description={
          "These variable names are injected into the agent at runtime with environment-specific values. Rename them here if your code already uses different names, then save."
        }
        rows={envVarReferenceRows}
        onNameChange={canWrite ? (key, value) =>
          setEnvVarNames((prev) => ({
            ...prev,
            [key]: value,
          })) : undefined}
      >
        {integrationGuide}
      </EnvironmentVariablesGuideDrawer>
    )
  );

  return envVarsPanel;
};
