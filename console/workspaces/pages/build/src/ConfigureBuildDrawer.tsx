/**
 * Copyright (c) (2025-2026), Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import {
  Box,
  Button,
  Card,
  CardContent,
  Typography,
  Collapse,
  Alert,
} from "@wso2/oxygen-ui";
import { Settings } from "@wso2/oxygen-ui-icons-react";
import {
  DrawerWrapper,
  DrawerHeader,
  DrawerContent,
  TextInput,
  useFormValidation,
  BuildpackIcon,
  AgentTypeIcon,
  selectionGridSx,
  SelectionCard,
} from "@agent-management-platform/views";
import { z } from "zod";
import { useUpdateAgentBuildParameters } from "@agent-management-platform/api-client";
import {
  AgentResponse,
  UpdateAgentBuildParametersRequest,
  InputInterfaceType,
  INPUT_LIMITS,
  LIVENESS_CHECK_DEFAULTS,
  READINESS_CHECK_DEFAULTS,
  STARTUP_CHECK_DEFAULTS,
  healthChecksAreValid,
  healthChecksInEffect,
  healthChecksToSend,
  suggestedHealthCheckPath,
  type HealthChecks,
  A2A_BASE_PATH_MESSAGE,
  a2aTransportPaths,
  isCanonicalA2ABasePath,
} from "@agent-management-platform/types";
import {
  HealthCheckFields,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import { useEffect, useCallback, useMemo, useState } from "react";
import { GitSecretSelect } from "./components/GitSecretSelect";
import { useFeatureAccess, useFeatureFlag } from "@agent-management-platform/feature-management";

interface ConfigureBuildDrawerProps {
  open: boolean;
  onClose: () => void;
  agent: AgentResponse;
  orgId: string;
  projectId: string;
}

interface ConfigureBuildFormValues {
  repositoryUrl: string;
  branch: string;
  appPath: string;
  gitSecretRef?: string;
  runCommand?: string;
  language: string;
  languageVersion?: string;
  dockerfilePath?: string;
  interfaceType: InputInterfaceType;
  port?: number;
  basePath?: string;
  openApiPath?: string;
  healthChecks: HealthChecks;
}

// An A2A agent listens on its own port like a custom API, but serves its own
// agent card at the well-known path — so it declares no OpenAPI document, and its
// base path is optional (see a2aBasePath below).
const interfacesNeedingPort = new Set<InputInterfaceType>(["CUSTOM", "A2A"]);

const A2A_BASE_PATH_HELP =
  "Where your agent serves A2A. Leave empty for /rpc (JSON-RPC) and /rest (HTTP+JSON).";

// An A2A agent's base path is optional: empty keeps the gateway's /rpc and /rest,
// so it is not sent.
const a2aBasePath = (basePath?: string) => {
  const trimmed = basePath?.trim() ?? "";
  return trimmed === "" ? {} : { basePath: trimmed };
};

/** Where the gateway will publish the agent's bindings, followed by where its card is served. */
const A2ATransportSummary = ({ basePath }: { basePath?: string }) => {
  const { jsonrpc, httpJson } = a2aTransportPaths(basePath);
  return (
    <>
      {jsonrpc === httpJson ? (
        <>Both A2A transports at <strong>{jsonrpc}</strong>. </>
      ) : (
        <>
          The gateway exposes JSON-RPC at <strong>{jsonrpc}</strong> and HTTP+JSON at{" "}
          <strong>{httpJson}</strong>.{" "}
        </>
      )}
      The agent&apos;s own card is served at the well-known path.
    </>
  );
};

const subTypeByInterface: Record<InputInterfaceType, string> = {
  DEFAULT: "chat-api",
  CUSTOM: "custom-api",
  A2A: "a2a-agent",
};

const interfaceTypeBySubType: Record<string, InputInterfaceType> = {
  "chat-api": "DEFAULT",
  "custom-api": "CUSTOM",
  "a2a-agent": "A2A",
};

const configureBuildSchema = z.object({
  repositoryUrl: z
    .string()
    .trim()
    .min(1, "Repository URL is required")
    .url("Must be a valid URL"),
  branch: z.string().trim().min(1, "Branch is required"),
  gitSecretRef: z.string().optional(),
  appPath: z
    .string()
    .trim()
    .min(1, "App path is required")
    .refine((value) => value.startsWith("/"), {
      message: "App path must start with /",
    })
    .refine((value) => !/\.\./.test(value), {
      message: "Path traversal is not allowed",
    })
    .refine((value) => /^\/[A-Za-z0-9._\-/]*$/.test(value), {
      message: "App path can only contain letters, numbers, ., _, -, and /",
    })
    .refine(
      (value) => {
        if (value === "/") return true;
        return !value.endsWith("/");
      },
      { message: "App path must be a valid path (use / for root directory)" },
    ),
  runCommand: z.string().trim().optional(),
  language: z.string().trim().min(1, "Language is required"),
  languageVersion: z.string().trim().optional(),
  dockerfilePath: z.string().trim().optional(),
  interfaceType: z.enum(["DEFAULT", "CUSTOM", "A2A"]),
  port: z
    .union([z.number(), z.string(), z.undefined()])
    .transform((val) => {
      if (val === "" || val === null || val === undefined) return undefined;
      return typeof val === "string" ? Number(val) : val;
    })
    .optional(),
  basePath: z.string().trim().optional(),
  openApiPath: z.string().trim().optional(),
  healthChecks: z.custom<HealthChecks>(
    (value) => healthChecksAreValid(value as HealthChecks),
    "Fix the highlighted health check fields",
  ),
}).refine(
  (data) => {
    if (interfacesNeedingPort.has(data.interfaceType) && !data.port) {
      return false;
    }
    return true;
  },
  { message: "Port is required for custom and A2A interfaces", path: ["port"] }
).refine(
  (data) => {
    if (interfacesNeedingPort.has(data.interfaceType) && data.port !== undefined) {
      if (isNaN(data.port)) return false;
      if (data.port < 1 || data.port > 65535) return false;
    }
    return true;
  },
  { message: "Port must be between 1 and 65535", path: ["port"] }
).refine(
  (data) => {
    if (data.interfaceType === "CUSTOM" && !data.basePath) {
      return false;
    }
    return true;
  },
  { message: "Base path is required when using custom interface", path: ["basePath"] }
).refine(
  (data) => data.interfaceType !== "A2A" || isCanonicalA2ABasePath(data.basePath ?? ""),
  { message: A2A_BASE_PATH_MESSAGE, path: ["basePath"] }
).refine(
  (data) => {
    if (data.interfaceType === "CUSTOM" && !data.openApiPath) {
      return false;
    }
    return true;
  },
  { message: "OpenAPI spec path is required when using custom interface", path: ["openApiPath"] }
).refine(
  (data) => {
    if (data.language === 'python' && !data.runCommand?.trim()) {
      return false;
    }
    return true;
  },
  { message: 'Start Command is required for Python agents', path: ['runCommand'] }
).refine(
  (data) => {
    if (data.language === 'python' && !data.languageVersion?.trim()) {
      return false;
    }
    return true;
  },
  { message: 'Python version is required for Python agents', path: ['languageVersion'] }
).refine(
  (data) => {
    if (data.language === 'docker' && !data.dockerfilePath?.trim()) {
      return false;
    }
    return true;
  },
  { message: 'Dockerfile path is required for Docker agents', path: ['dockerfilePath'] }
).refine(
  (data) => {
    if (data.language === 'docker' && data.dockerfilePath?.trim() && !data.dockerfilePath.startsWith('/')) {
      return false;
    }
    return true;
  },
  { message: 'Dockerfile path must start with /', path: ['dockerfilePath'] }
);

const languageOptions = [
  { label: "Python", value: "python", description: "Run a Python app" },
  { label: "Ballerina", value: "ballerina", description: "Run a Ballerina program" },
  { label: "Docker", value: "docker", description: "Build from your Dockerfile" },
];

const inputInterfaces = [
  {
    label: "Chat agent",
    description: "/chat endpoint, port 8000",
    fullDescription: "Standard chat interface with /chat endpoint on port 8000",
    value: "DEFAULT" as const,
  },
  {
    label: "Custom API agent",
    description: "Your OpenAPI spec and port",
    fullDescription:
      "Custom HTTP API with user-specified OpenAPI specification and port configuration",
    value: "CUSTOM" as const,
  },
  {
    label: "A2A agent",
    description: "Serves its own agent card",
    fullDescription:
      "Speaks the A2A protocol. The agent serves its own agent card; the gateway exposes both A2A transports.",
    value: "A2A" as const,
  },
];

export function ConfigureBuildDrawer({
  open,
  onClose,
  agent,
  orgId,
  projectId,
}: ConfigureBuildDrawerProps) {
  // The secret picker lists git secrets, so it also needs git secret read access.
  const canReadGitSecrets = useFeatureAccess("git_secret_read");
  const isPrivateRepoEnabled = useFeatureFlag("enablePrivateRepoSupport") && canReadGitSecrets;
  // An agent created before subtypes were recorded carries no subType, so fall
  // back to the shape of its input interface — a port or a schema means it was
  // configured as a custom API.
  const isCustomInterface =
    !!agent.inputInterface?.schema?.path ||
    !!agent.inputInterface?.port ||
    !!agent.inputInterface?.basePath;
  const resolvedInterfaceType: InputInterfaceType =
    interfaceTypeBySubType[agent.agentType?.subType ?? ""] ??
    (isCustomInterface ? "CUSTOM" : "DEFAULT");
  // A2A-ness is fixed at creation — an A2A agent is provisioned without the REST
  // api-configuration trait and published to the gateway as a kind: Agent, so the
  // service rejects a build update that moves an agent across that line. Only
  // offer the interfaces on the agent's own side of it.
  const selectableInterfaces = useMemo(
    () =>
      inputInterfaces.filter(
        (option) => (option.value === "A2A") === (resolvedInterfaceType === "A2A"),
      ),
    [resolvedInterfaceType],
  );
  const repo = agent.provisioning?.repository;
  const buildpackConfig = agent.build?.type === 'buildpack' ? agent.build.buildpack : undefined;
  const dockerConfig = agent.build?.type === 'docker' ? agent.build.docker : undefined;
  const inputInterface = agent.inputInterface;
  const buildDefaults = useMemo(
    () => ({
      repositoryUrl: repo?.url || "",
      branch: repo?.branch || "",
      appPath: repo?.appPath ?? "",
      gitSecretRef: repo?.secretRef ?? "",
      runCommand: buildpackConfig?.runCommand ?? "python main.py",
      language:
        buildpackConfig?.language && buildpackConfig.language !== ""
          ? buildpackConfig?.language
          : agent.build?.type === 'docker'
            ? "docker"
            : "python",
      languageVersion: buildpackConfig?.languageVersion ?? "3.11",
      dockerfilePath: dockerConfig?.dockerfilePath ?? "/Dockerfile",
      interfaceType: resolvedInterfaceType,
      port: inputInterface?.port,
      basePath: inputInterface?.basePath ?? "",
      openApiPath: inputInterface?.schema?.path ?? "",
      healthChecks: agent.healthChecks ?? {},
    }),
    [
      repo?.url,
      repo?.branch,
      repo?.appPath,
      repo?.secretRef,
      buildpackConfig?.runCommand,
      buildpackConfig?.language,
      buildpackConfig?.languageVersion,
      dockerConfig?.dockerfilePath,
      agent.build?.type,
      inputInterface?.port,
      inputInterface?.basePath,
      inputInterface?.schema?.path,
      resolvedInterfaceType,
      agent.healthChecks,
    ],
  );
  
  const [formData, setFormData] = useState<ConfigureBuildFormValues>(buildDefaults);
  const [initialSnapshot, setInitialSnapshot] = useState<string | null>(null);
  const { errors, validateField, validateForm, clearErrors, setFieldError } =
    useFormValidation<ConfigureBuildFormValues>(configureBuildSchema);

  const { mutate: updateBuildParameters, isPending } = useUpdateAgentBuildParameters();

  // Reset form when drawer opens or agent changes
  useEffect(() => {
    if (open) {
      setFormData(buildDefaults);
      setInitialSnapshot(JSON.stringify(buildDefaults));
      clearErrors();
    }
  }, [open, buildDefaults, clearErrors]);

  const isDirty = useMemo(
    () => open && initialSnapshot !== null && JSON.stringify(formData) !== initialSnapshot,
    [open, initialSnapshot, formData],
  );
  // onClose drops a URL param, so the guard would otherwise block the
  // deliberate Cancel and post-save closes too.
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);

  const handleFieldChange = useCallback(
    (
      field: keyof ConfigureBuildFormValues,
      value: string | number | boolean | InputInterfaceType | undefined
    ) => {
    setFormData(prevData => {
      const newData: ConfigureBuildFormValues = { ...prevData, [field]: value };

      const error = validateField(field, value, newData);
      setFieldError(field, error);

      // When language changes, clear errors for conditional fields and re-validate
      if (field === 'language') {
        if (value === 'python') {
          setFieldError('dockerfilePath', undefined);
          // Re-validate Python fields
          const runCommandError = validateField('runCommand', newData.runCommand, newData);
          const languageVersionError = validateField('languageVersion', newData.languageVersion, newData);
          setFieldError('runCommand', runCommandError);
          setFieldError('languageVersion', languageVersionError);
        } else if (value === 'docker') {
          setFieldError('runCommand', undefined);
          setFieldError('languageVersion', undefined);
          // Re-validate Docker fields
          const dockerfilePathError = validateField('dockerfilePath', newData.dockerfilePath, newData);
          setFieldError('dockerfilePath', dockerfilePathError);
        } else if (value === 'ballerina') {
          // Switching to Ballerina - no conditional fields are required, so clear
          // any stale Python/Docker errors from the now-hidden fields.
          setFieldError('runCommand', undefined);
          setFieldError('languageVersion', undefined);
          setFieldError('dockerfilePath', undefined);
        }
      }

      return newData;
    });
  }, [validateField, setFieldError]);

  const handleSelectInterface = useCallback(
    (value: InputInterfaceType) => {
      let newData: ConfigureBuildFormValues | null = null;
      setFormData(prevData => {
        newData = {
          ...prevData,
          interfaceType: value,
          ...(value === "DEFAULT" ? {
            openApiPath: "",
            port: undefined,
            basePath: "/",
          } : {}),
          // "/" would publish an A2A agent's bindings at the root; empty keeps /rpc and /rest.
          // Clicking the selected card again keeps the base path the agent already has.
          ...(value === "A2A" && prevData.interfaceType !== "A2A" ? {
            openApiPath: "",
            basePath: "",
          } : {}),
        };
        return newData;
      });

      if (newData) {
        const error = validateField('interfaceType', value, newData);
        setFieldError('interfaceType', error);

        if (value !== "CUSTOM") {
          setFieldError('openApiPath', undefined);
          setFieldError('basePath', undefined);
        }
        if (value === "DEFAULT") {
          setFieldError('port', undefined);
        }
      }
    },
    [validateField, setFieldError],
  );

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    
    if (!validateForm(formData)) {
      return;
    }

    // Health checks are sent only when they changed: leaving them out keeps the saved ones,
    // and {} (everything back at the defaults) clears them.
    const healthChecksChanged =
      JSON.stringify(healthChecksToSend(formData.healthChecks)) !==
      JSON.stringify(healthChecksToSend(buildDefaults.healthChecks));

    const nextSubType = subTypeByInterface[formData.interfaceType];
    const nextAgentType = agent.agentType
      ? { ...agent.agentType, subType: nextSubType }
      : { type: "agent-api", subType: nextSubType };

    const buildParametersPayload: UpdateAgentBuildParametersRequest = {
      provisioning: {
        type: agent.provisioning.type,
        repository: {
          url: formData.repositoryUrl,
          branch: formData.branch,
          appPath: formData.appPath,
          secretRef: formData.gitSecretRef || null,
        },
      },
      agentType: nextAgentType,
      build: formData.language === "docker"
        ? {
            type: "docker" as const,
            docker: { dockerfilePath: formData.dockerfilePath ?? "./Dockerfile" }
          }
        : formData.language === "ballerina"
        // Ballerina resolves its distribution version from Ballerina.toml, so no
        // language version or start command is collected in the UI.
        ? {
            type: "buildpack" as const,
            buildpack: { language: "ballerina" },
          }
        : {
            type: "buildpack" as const,
            buildpack: {
              language: formData.language || "python",
              languageVersion: formData.languageVersion || "",
              runCommand: formData.runCommand || "",
            },
          },
      inputInterface: {
        type: "HTTP",
        ...(formData.interfaceType === "CUSTOM"
          ? {
              port: Number(formData.port),
              basePath: formData.basePath || "/",
              schema: {
                path: formData.openApiPath || "",
              },
            }
          : formData.interfaceType === "A2A"
            ? { port: Number(formData.port), ...a2aBasePath(formData.basePath) }
            : {}),
      },
      ...(healthChecksChanged
        ? { healthChecks: healthChecksToSend(formData.healthChecks) }
        : {}),
    };

    updateBuildParameters(
      {
        params: {
          orgName: orgId,
          projName: projectId,
          agentName: agent.name,
        },
        body: buildParametersPayload,
      },
      {
        onSuccess: () => {
          clearErrors();
          allowNavigation(onClose);
        },
      },
    );
  };

  const handleHealthChecksChange = (healthChecks: HealthChecks) => {
    setFormData((prevData) => ({ ...prevData, healthChecks }));
    // The card's error from the last save attempt goes once every field is fixed.
    if (healthChecksAreValid(healthChecks)) {
      setFieldError("healthChecks", undefined);
    }
  };
  // Without a startup check, liveness starts after its own initial delay (0s by default), so an
  // agent still starting by then is restarted again and again.
  const [startupInEffect, , livenessInEffect] = healthChecksInEffect(formData.healthChecks);
  const livenessWithoutStartup = livenessInEffect.enabled && !startupInEffect.enabled;
  // A chat agent always listens on 8000; the others on the port set above.
  const healthCheckAgentPort = formData.interfaceType === "DEFAULT" ? 8000 : formData.port;
  const healthCheckSuggestedPath = suggestedHealthCheckPath(
    formData.interfaceType,
    formData.basePath,
  );

  return (
    <DrawerWrapper open={open} onClose={onClose}>
      <DrawerHeader
        icon={<Settings size={24} />}
        title="Configure Build"
        onClose={onClose}
      />
      <DrawerContent>
        <form onSubmit={handleSubmit}>
          <Box display="flex" flexDirection="column" gap={2} flexGrow={1}>
            <Card variant="outlined">
              <CardContent
                sx={{ gap: 1, display: "flex", flexDirection: "column" }}
              >
                <Typography variant="h5">Repository Details</Typography>
                <Box display="flex" flexDirection="column" gap={1}>
                  <TextInput
                    maxLength={INPUT_LIMITS.URL}
                    placeholder="https://github.com/username/repo"
                    label="GitHub Repository"
                    fullWidth
                    size="small"
                    value={formData.repositoryUrl}
                    onChange={(e) => handleFieldChange('repositoryUrl', e.target.value)}
                    error={!!errors.repositoryUrl}
                    helperText={errors.repositoryUrl}
                    disabled={isPending}
                  />
                  {isPrivateRepoEnabled && (
                    <GitSecretSelect
                      orgId={orgId}
                      value={formData.gitSecretRef}
                      onChange={(value) => handleFieldChange('gitSecretRef', value)}
                      error={errors.gitSecretRef}
                      disabled={isPending}
                    />
                  )}
                  <Box display="flex" flexDirection="row" gap={1}>
                    <TextInput
                      maxLength={INPUT_LIMITS.SHORT_TEXT}
                      placeholder="main"
                      label="Branch"
                      fullWidth
                      size="small"
                      value={formData.branch}
                      onChange={(e) => handleFieldChange('branch', e.target.value)}
                      error={!!errors.branch}
                      helperText={errors.branch}
                      disabled={isPending}
                    />
                    <TextInput
                      maxLength={INPUT_LIMITS.PATH}
                      placeholder="my-agent"
                      label="Project Path"
                      fullWidth
                      size="small"
                      value={formData.appPath}
                      onChange={(e) => handleFieldChange('appPath', e.target.value)}
                      error={!!errors.appPath}
                      helperText={errors.appPath}
                      disabled={isPending}
                    />
                  </Box>
                </Box>
              </CardContent>
            </Card>

            <Card variant="outlined">
              <CardContent
                sx={{ gap: 1, display: "flex", flexDirection: "column" }}
              >
                <Typography variant="h5">Build Details</Typography>
                <Box display="flex" flexDirection="column" gap={1}>
                  <Box
                    role="radiogroup"
                    aria-label="Language"
                    sx={selectionGridSx(1)}
                  >
                    {languageOptions.map((type) => (
                      <SelectionCard
                        key={type.value}
                        icon={<BuildpackIcon language={type.value} width={18} height={18} />}
                        title={type.label}
                        description={type.description}
                        selected={formData.language === type.value}
                        onSelect={() => handleFieldChange('language', type.value)}
                        disabled={isPending}
                      />
                    ))}
                  </Box>
                  <Collapse in={formData.language === "python"}>
                    <Box display="flex" flexDirection="column" gap={1}>
                      <TextInput
                        maxLength={INPUT_LIMITS.SHORT_TEXT}
                        placeholder="3.11"
                        label="Language Version"
                        fullWidth
                        size="small"
                        value={formData.languageVersion}
                        onChange={(e) => handleFieldChange('languageVersion', e.target.value)}
                        error={!!errors.languageVersion}
                        helperText={errors.languageVersion || "e.g., 3.11, 20, 1.21"}
                        disabled={isPending}
                      />
                      <TextInput
                        maxLength={INPUT_LIMITS.VALUE}
                        placeholder="python main.py"
                        label="Start Command"
                        fullWidth
                        size="small"
                        value={formData.runCommand}
                        onChange={(e) => handleFieldChange('runCommand', e.target.value)}
                        error={!!errors.runCommand}
                        helperText={
                          errors.runCommand ||
                          "Dependencies auto-install from package.json, requirements.txt, or pyproject.toml"
                        }
                        disabled={isPending}
                      />

                    </Box>
                  </Collapse>
                  <Collapse in={formData.language === "docker"}>
                    <TextInput
                      maxLength={INPUT_LIMITS.PATH}
                      placeholder="./Dockerfile"
                      label="Dockerfile Path"
                      fullWidth
                      size="small"
                      value={formData.dockerfilePath}
                      onChange={(e) => handleFieldChange('dockerfilePath', e.target.value)}
                      error={!!errors.dockerfilePath}
                      helperText={
                        errors.dockerfilePath ||
                        "Path to Dockerfile in your repository"
                      }
                      disabled={isPending}
                    />
                  </Collapse>
                </Box>
              </CardContent>
            </Card>

              <Card variant="outlined">
                <CardContent
                  sx={{ gap: 1, display: "flex", flexDirection: "column" }}
                >
                  <Typography variant="h5">Agent Interface</Typography>
                  <Typography variant="body2" color="text.secondary">
                    How your agent receives requests
                  </Typography>
                  <Box display="flex" flexDirection="column" gap={1}>
                    <Box
                      role="radiogroup"
                      aria-label="Agent interface"
                      sx={selectionGridSx(1)}
                    >
                      {selectableInterfaces.map((interfaceOption) => (
                        <SelectionCard
                          key={interfaceOption.value}
                          icon={<AgentTypeIcon type={interfaceOption.value} size={18} />}
                          title={interfaceOption.label}
                          description={interfaceOption.description}
                          fullDescription={interfaceOption.fullDescription}
                          selected={formData.interfaceType === interfaceOption.value}
                          onSelect={() => handleSelectInterface(interfaceOption.value)}
                          disabled={isPending}
                        />
                      ))}
                    </Box>
                  <Collapse in={formData.interfaceType === "DEFAULT"}>
                    <Alert severity="info">
                      Uses the standard chat interface:{" "}
                      <strong>POST /chat</strong> on port{" "}
                      <strong>8000</strong>
                      <br />
                      Request:{" "}
                      <code>{`{message: string, session_id: string, context: JSON}`}</code>
                      <br />
                      Response: <code>{`{response: string}`}</code>
                    </Alert>
                  </Collapse>
                  <Collapse in={formData.interfaceType === "CUSTOM"}>
                    <Box display="flex" flexDirection="column" gap={1}>
                      <Box display="flex" flexDirection="row" gap={1}>
                        <Box
                          display="flex"
                          flexDirection="column"
                          flexGrow={1}
                        >
                          <TextInput
                            maxLength={INPUT_LIMITS.PATH}
                            label="OpenAPI Spec Path"
                            placeholder="/openapi.yaml"
                            required={formData.interfaceType === "CUSTOM"}
                            fullWidth
                            size="small"
                            value={formData.openApiPath || ""}
                            onChange={(e) => handleFieldChange('openApiPath', e.target.value)}
                            error={!!errors.openApiPath}
                            helperText={
                              errors.openApiPath ||
                              "Path to OpenAPI schema file in your repository"
                            }
                            disabled={isPending}
                          />
                        </Box>
                        <Box>
                          <TextInput
                            label="Port"
                            id="customPort"
                            placeholder="8080"
                            required={formData.interfaceType === "CUSTOM"}
                            value={formData.port ?? ""}
                            onChange={(e) => {
                              const next = e.target.value;
                              if (/^\d*$/.test(next)) {
                                handleFieldChange('port', next === "" ? undefined : Number(next));
                              }
                            }}
                            size="small"
                            type="number"
                            error={!!errors.port}
                            helperText={
                              errors.port ||
                              (formData.port ? undefined : "Port is required")
                            }
                            disabled={isPending}
                          />
                        </Box>
                      </Box>
                      <Box>
                        <TextInput
                          maxLength={INPUT_LIMITS.PATH}
                          label="Base Path"
                          id="customBasePath"
                          placeholder="/"
                          required={formData.interfaceType === "CUSTOM"}
                          fullWidth
                          size="small"
                          value={formData.basePath || ""}
                          onChange={(e) => handleFieldChange('basePath', e.target.value)}
                          error={!!errors.basePath}
                          helperText={
                            errors.basePath ||
                            "API base path (e.g., / or /api/v1)"
                          }
                          disabled={isPending}
                        />
                      </Box>
                    </Box>
                  </Collapse>
                  <Collapse in={formData.interfaceType === "A2A"}>
                    <Box display="flex" flexDirection="column" gap={1}>
                      <Alert severity="info">
                        <A2ATransportSummary basePath={formData.basePath} />
                      </Alert>
                      <Box>
                        <TextInput
                          label="Port"
                          id="a2aPort"
                          placeholder="9099"
                          required={formData.interfaceType === "A2A"}
                          value={formData.port ?? ""}
                          onChange={(e) => {
                            const next = e.target.value;
                            if (/^\d*$/.test(next)) {
                              handleFieldChange('port', next === "" ? undefined : Number(next));
                            }
                          }}
                          size="small"
                          type="number"
                          error={!!errors.port}
                          helperText={
                            errors.port ||
                            (formData.port ? undefined : "Port is required")
                          }
                          disabled={isPending}
                        />
                      </Box>
                      <Box>
                        <TextInput
                          maxLength={INPUT_LIMITS.PATH}
                          label="Base Path (optional)"
                          id="a2aBasePath"
                          placeholder="/rpc and /rest"
                          fullWidth
                          size="small"
                          value={formData.basePath || ""}
                          onChange={(e) => handleFieldChange('basePath', e.target.value)}
                          error={!!errors.basePath}
                          helperText={errors.basePath || A2A_BASE_PATH_HELP}
                          disabled={isPending}
                        />
                      </Box>
                    </Box>
                  </Collapse>
                </Box>
              </CardContent>
            </Card>

            <Card variant="outlined">
              <CardContent
                sx={{ gap: 1, display: "flex", flexDirection: "column" }}
              >
                <Typography variant="h5">Health Checks</Typography>
                <Typography variant="body2" color="text.secondary">
                  How Kubernetes checks the agent. Changes apply from the next build.
                  Empty fields use the defaults shown.
                </Typography>
                {errors.healthChecks && (
                  <Alert severity="error">{errors.healthChecks}</Alert>
                )}
                <Box display="flex" flexDirection="column" gap={2}>
                  <HealthCheckFields
                    checkName="startup"
                    title="Startup"
                    description="Waits for the agent to start; runs until it first passes."
                    value={formData.healthChecks.startup}
                    onChange={(startup) =>
                      handleHealthChecksChange({ ...formData.healthChecks, startup })
                    }
                    defaults={STARTUP_CHECK_DEFAULTS}
                    suggestedPath={healthCheckSuggestedPath}
                    agentPort={healthCheckAgentPort}
                    disabled={isPending}
                  />
                  <HealthCheckFields
                    checkName="readiness"
                    title="Readiness"
                    description="Decides whether the agent receives traffic; runs for as long as it runs."
                    value={formData.healthChecks.readiness}
                    onChange={(readiness) =>
                      handleHealthChecksChange({ ...formData.healthChecks, readiness })
                    }
                    defaults={READINESS_CHECK_DEFAULTS}
                    suggestedPath={healthCheckSuggestedPath}
                    agentPort={healthCheckAgentPort}
                    disabled={isPending}
                  />
                  <HealthCheckFields
                    checkName="liveness"
                    title="Liveness"
                    description="Restarts the agent when it stops responding. Off by default."
                    value={formData.healthChecks.liveness}
                    onChange={(liveness) =>
                      handleHealthChecksChange({ ...formData.healthChecks, liveness })
                    }
                    defaults={LIVENESS_CHECK_DEFAULTS}
                    suggestedPath={healthCheckSuggestedPath}
                    agentPort={healthCheckAgentPort}
                    disabled={isPending}
                  />
                  {livenessWithoutStartup && (
                    <Alert severity="warning">
                      Liveness is on and startup is off, so liveness starts checking after
                      its initial delay ({livenessInEffect.initialDelaySeconds}s). An agent that
                      is still starting by then is restarted again and again. Turn the startup
                      check on, or give liveness an initial delay longer than the agent takes
                      to start.
                    </Alert>
                  )}
                </Box>
              </CardContent>
            </Card>

            <Box display="flex" justifyContent="flex-end" gap={1} mt={2}>
              <Button
                variant="outlined"
                color="inherit"
                onClick={() => allowNavigation(onClose)}
                disabled={isPending}
              >
                Cancel
              </Button>
              <Button
                type="submit"
                variant="contained"
                color="primary"
                disabled={isPending}
              >
                {isPending ? "Updating..." : "Update build configuration"}
              </Button>
            </Box>
          </Box>
        </form>
      </DrawerContent>
    </DrawerWrapper>
  );
}
