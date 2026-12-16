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

/* eslint-disable max-len -- commented-out code, kept as it was */
// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
// Carried from the earlier Models UI, which bound a Model in the agent's model configuration
// (Model, endpoint and Model key). Its entry points were the Add/View model configuration pages
// (a Provider | Model choice), the configurations table's Type column and the agent map's Models arm.
//
// import { useEffect, useMemo, useRef, useState } from "react";
// import { generatePath, useNavigate } from "react-router-dom";
// import {
//   Alert,
//   Box,
//   Button,
//   Grid,
//   ListingTable,
//   MenuItem,
//   Skeleton,
//   Stack,
//   Typography,
// } from "@wso2/oxygen-ui";
// import { AlertTriangle, Cpu } from "@wso2/oxygen-ui-icons-react";
// import { TextInput } from "@agent-management-platform/views";
// import {
//   useCreateAgentModelConfig,
//   useGetModel,
//   useListModelEndpoints,
//   useListModels,
//   useUpdateAgentModelConfig,
// } from "@agent-management-platform/api-client";
// import {
//   absoluteRouteMap,
//   INPUT_LIMITS,
//   RESERVED_MODEL_ENDPOINT,
//   type AgentModelConfigResponse,
//   type EnvModelConfigRequest,
//   type ModelDocument,
// } from "@agent-management-platform/types";
// import { ConfigNameSection } from "../Configure/subComponents/ConfigNameSection";
// import {
//   ENV_VAR_KEYS,
//   generateEnvVarNames,
//   generateUniqueConfigName,
//   type EnvVarKey,
// } from "../utils/envConfig";
// import {
//   describeConfigSaveError,
//   endpointsOf,
//   endpointUrlFor,
//   modelBindingOf,
//   modelOptionLabel,
// } from "./modelBinding";
//
// export interface ModelConfigFormProps {
//   orgId: string;
//   projectId: string;
//   agentId: string;
//   /** The saved configuration, when editing one. */
//   existingConfig?: AgentModelConfigResponse;
//   /** Environment names the binding applies to. */
//   environmentNames: string[];
//   /** External agents read no injected variables, so they get no variable names. */
//   isExternal: boolean;
//   /** Names already used by the agent's model configurations (for a unique default). */
//   existingNames: string[];
//   backHref: string;
//   /** Reports unsaved user input; the page owns the unsaved-changes guard. */
//   onDirtyChange: (dirty: boolean) => void;
//   /** The page's guard: runs a navigation without prompting. */
//   allowNavigation: (navigate: () => void) => void;
// }
//
// const MODEL_LIST_QUERY = { deployed: true, limit: 100 } as const;
// const ENDPOINT_LIST_QUERY = { limit: 100 } as const;
//
// const monoSx = { fontFamily: "monospace" } as const;
//
// /**
//  * Adds or edits a model configuration that binds a Model: the Model, the model
//  * endpoint the agent calls, a name and the variable names the platform
//  * injects. A Model binding takes no guardrails or resilience settings.
//  */
// /** Grey placeholder text for an empty select. */
// const placeholder = (text: string) => (
//   <Typography component="span" color="text.disabled">
//     {text}
//   </Typography>
// );
//
// export function ModelConfigForm({
//   orgId,
//   projectId,
//   agentId,
//   existingConfig,
//   environmentNames,
//   isExternal,
//   existingNames,
//   backHref,
//   onDirtyChange,
//   allowNavigation,
// }: ModelConfigFormProps) {
//   const navigate = useNavigate();
//   const isEdit = !!existingConfig;
//   const saved = useMemo(() => modelBindingOf(existingConfig), [existingConfig]);
//
//   const [modelName, setModelName] = useState(saved?.modelName ?? "");
//   const [endpointName, setEndpointName] = useState(saved?.endpointName ?? "");
//   const [configName, setConfigName] = useState(existingConfig?.name ?? "");
//   const configNameEdited = useRef(isEdit);
//   const [envVarNames, setEnvVarNames] = useState<Record<string, string>>(() => {
//     if (existingConfig?.environmentVariables?.length) {
//       return Object.fromEntries(
//         existingConfig.environmentVariables.map((ev) => [ev.key, ev.name]),
//       );
//     }
//     return generateEnvVarNames("");
//   });
//   const envVarNamesEdited = useRef(isEdit);
//   const [submitted, setSubmitted] = useState(false);
//
//   const { data: modelList, isLoading: isLoadingModels, error: modelsError } = useListModels(
//     { orgName: orgId },
//     MODEL_LIST_QUERY,
//   );
//   const { data: endpointList } = useListModelEndpoints({ orgName: orgId }, ENDPOINT_LIST_QUERY);
//   const deployedModels = useMemo(() => modelList?.list ?? [], [modelList]);
//   const listedModel = deployedModels.find((m) => m.metadata.name === modelName);
//   // A bound Model that is no longer deployed is missing from the picker's list.
//   const { data: fetchedModel } = useGetModel({
//     orgName: orgId,
//     modelId: modelName && !listedModel && !isLoadingModels ? modelName : undefined,
//   });
//   const selectedModel: ModelDocument | undefined = listedModel ?? fetchedModel;
//   const modelOptions = useMemo(() => {
//     const name = fetchedModel?.metadata.name;
//     if (fetchedModel && !deployedModels.some((m) => m.metadata.name === name)) {
//       return [...deployedModels, fetchedModel];
//     }
//     return deployedModels;
//   }, [deployedModels, fetchedModel]);
//
//   const endpointNames = useMemo(() => endpointsOf(selectedModel), [selectedModel]);
//   const endpointDoc = endpointList?.list.find((e) => e.metadata.name === endpointName);
//   const endpointUrl = endpointUrlFor(endpointDoc, selectedModel);
//
//   // Keep the endpoint one the chosen Model is served on (openai by default).
//   useEffect(() => {
//     if (!selectedModel || endpointNames.includes(endpointName)) return;
//     setEndpointName(
//       endpointNames.includes(RESERVED_MODEL_ENDPOINT) ? RESERVED_MODEL_ENDPOINT : endpointNames[0],
//     );
//   }, [selectedModel, endpointNames, endpointName]);
//
//   // Name the configuration after the Model until the user renames it.
//   useEffect(() => {
//     if (configNameEdited.current || !modelName) return;
//     setConfigName(generateUniqueConfigName(modelName, "llm", existingNames));
//   }, [modelName, existingNames]);
//
//   // Variable names follow the configuration name until edited.
//   useEffect(() => {
//     if (envVarNamesEdited.current) return;
//     setEnvVarNames(generateEnvVarNames(configName));
//   }, [configName]);
//
//   const isDirty = isEdit
//     ? modelName !== saved?.modelName ||
//       endpointName !== saved?.endpointName ||
//       configName !== existingConfig?.name ||
//       (existingConfig?.environmentVariables ?? []).some(
//         (ev) => (envVarNames[ev.key] ?? ev.name) !== ev.name,
//       )
//     : !!modelName;
//   useEffect(() => {
//     onDirtyChange(isDirty);
//   }, [isDirty, onDirtyChange]);
//
//   const createConfig = useCreateAgentModelConfig();
//   const updateConfig = useUpdateAgentModelConfig();
//   const mutation = isEdit ? updateConfig : createConfig;
//   const modelChanged = isEdit && !!saved && modelName !== saved.modelName;
//
//   const nameError = submitted && !configName.trim() ? "Name is required" : undefined;
//   const modelError = submitted && !modelName ? "Select a model" : undefined;
//
//   const handleSave = () => {
//     setSubmitted(true);
//     if (!modelName || !endpointName || !configName.trim()) return;
//
//     const binding: EnvModelConfigRequest = { modelName, endpointName };
//     const envNames = environmentNames.length > 0 ? environmentNames : ["default"];
//     const envMappings = Object.fromEntries(envNames.map((env) => [env, binding]));
//     const environmentVariables = !isExternal
//       ? ENV_VAR_KEYS.map((key) => ({ key, name: (envVarNames[key] ?? "").trim() })).filter(
//           (ev) => ev.name.length > 0,
//         )
//       : [];
//     const body = {
//       name: configName.trim(),
//       envMappings,
//       environmentVariables: environmentVariables.length > 0 ? environmentVariables : undefined,
//     };
//
//     if (isEdit && existingConfig) {
//       updateConfig.mutate(
//         {
//           params: {
//             orgName: orgId,
//             projName: projectId,
//             agentName: agentId,
//             configId: existingConfig.uuid,
//           },
//           body,
//         },
//         { onSuccess: () => allowNavigation(() => navigate(backHref)) },
//       );
//       return;
//     }
//     createConfig.mutate(
//       {
//         params: { orgName: orgId, projName: projectId, agentName: agentId },
//         body: { ...body, type: "llm" as const },
//       },
//       {
//         onSuccess: (data) => {
//           // The key is shown once: hand it to the view page as the provider flow does.
//           const authInfoByEnv: Record<string, unknown> = {};
//           for (const [env, mapping] of Object.entries(data.envMappings ?? {})) {
//             const authInfo = mapping.configuration?.authInfo;
//             if (authInfo) authInfoByEnv[env] = authInfo;
//           }
//           allowNavigation(() =>
//             navigate(
//               generatePath(
//                 absoluteRouteMap.children.org.children.projects.children.agents.children.configure
//                   .children.llmProviders.children.view.path,
//                 { orgId, projectId, agentId, configId: data.uuid },
//               ),
//               { state: { authInfoByEnv } },
//             ),
//           );
//         },
//       },
//     );
//   };
//
//   const envVarDescriptions: Record<EnvVarKey, string> = {
//     url: "The endpoint's base URL on this environment's AI gateway",
//     apikey:
//       "An API key AMP issues to this agent on the endpoint it calls. It calls every model that " +
//       "endpoint serves and shows in the endpoint's API keys.",
//   };
//
//   const endpointLabel = (name: string) => {
//     const doc = endpointList?.list.find((e) => e.metadata.name === name);
//     const context = doc?.spec.context;
//     const suffix = name === RESERVED_MODEL_ENDPOINT ? " (default)" : "";
//     return context ? `${name} · ${context}${suffix}` : `${name}${suffix}`;
//   };
//
//   return (
//     <Stack spacing={3}>
//       {mutation.isError && (
//         <Alert severity="error" icon={<AlertTriangle size={18} />} onClose={() => mutation.reset()}>
//           {describeConfigSaveError(mutation.error) ||
//             (isEdit
//               ? "Failed to update the configuration. Please try again."
//               : "Failed to create the configuration. Please try again.")}
//         </Alert>
//       )}
//
//       <Stack spacing={2}>
//         <Stack spacing={0.5}>
//           <Typography variant="subtitle1">Model</Typography>
//           <Typography variant="body2" color="text.secondary">
//             Only models deployed on an AI gateway are listed. The agent reaches the model on that
//             gateway.
//           </Typography>
//         </Stack>
//
//         {modelsError ? (
//           <Alert severity="error">Couldn&apos;t load the organization&apos;s models.</Alert>
//         ) : isLoadingModels ? (
//           <Skeleton variant="rounded" height={56} />
//         ) : modelOptions.length === 0 ? (
//           <ListingTable.Container>
//             <ListingTable.EmptyState
//               illustration={<Cpu size={48} />}
//               title="No deployed models"
//               description="Deploy a model to an AI gateway first, or use an LLM service provider."
//             />
//           </ListingTable.Container>
//         ) : (
//           <Grid container spacing={2}>
//             <Grid size={{ xs: 12, md: 6, xl: 4 }}>
//               <TextInput
//                 select
//                 label="Model"
//                 id="model-config-model"
//                 value={modelName}
//                 slotProps={{
//                   select: {
//                     displayEmpty: true,
//                     renderValue: (value) => {
//                       const m = modelOptions.find((o) => o.metadata.name === value);
//                       return m ? modelOptionLabel(m) : placeholder("Select a model");
//                     },
//                   },
//                 }}
//                 onChange={(e) => setModelName(e.target.value)}
//                 error={Boolean(modelError)}
//                 helperText={modelError}
//               >
//                 {modelOptions.map((m) => (
//                   <MenuItem key={m.metadata.name} value={m.metadata.name}>
//                     {modelOptionLabel(m)}
//                     {m === fetchedModel && !listedModel ? " (not deployed)" : ""}
//                   </MenuItem>
//                 ))}
//               </TextInput>
//             </Grid>
//             {/* Models are served on the default endpoint, picked for the agent. Only a Model
//                 served on more than one, from before, asks which. */}
//             {endpointNames.length > 1 && (
//               <Grid size={{ xs: 12, md: 6, xl: 4 }}>
//                 <TextInput
//                   select
//                   label="Endpoint"
//                   id="model-config-endpoint"
//                   value={selectedModel && endpointNames.includes(endpointName) ? endpointName : ""}
//                   slotProps={{
//                     select: {
//                       displayEmpty: true,
//                       renderValue: (value) =>
//                         value
//                           ? endpointLabel(String(value))
//                           : placeholder(selectedModel ? "Select an endpoint" : "Select a model first"),
//                     },
//                   }}
//                   onChange={(e) => setEndpointName(e.target.value)}
//                   disabled={!selectedModel}
//                   helperText="Endpoints this model is served on."
//                 >
//                   {endpointNames.map((name) => (
//                     <MenuItem key={name} value={name}>
//                       {endpointLabel(name)}
//                     </MenuItem>
//                   ))}
//                 </TextInput>
//               </Grid>
//             )}
//           </Grid>
//         )}
//
//         {selectedModel && endpointName && (
//           <Typography variant="body2" color="text.secondary">
//             The agent calls{" "}
//             <Box component="code" sx={monoSx}>
//               {endpointUrl ?? endpointDoc?.spec.context ?? endpointName}
//             </Box>{" "}
//             and sends{" "}
//             <Box component="code" sx={monoSx}>
//               &quot;model&quot;: &quot;{selectedModel.spec.modelName}&quot;
//             </Box>
//             .
//           </Typography>
//         )}
//
//         {modelChanged && (
//           <Alert severity="warning">
//             Changing the model issues this agent a new API key for it and revokes the current
//             one.
//           </Alert>
//         )}
//         {isEdit && (
//           <Typography variant="body2" color="text.secondary">
//             This configuration calls a model. To use an LLM service provider instead, delete it
//             and add a new configuration.
//           </Typography>
//         )}
//       </Stack>
//
//       {(modelName || isEdit) && (
//         <Stack spacing={1}>
//           <ConfigNameSection
//             value={configName}
//             onChange={(value) => {
//               configNameEdited.current = true;
//               setConfigName(value);
//             }}
//             description="A name for this model configuration."
//             placeholder="e.g. support-llm"
//           />
//           {nameError && (
//             <Typography variant="caption" color="error">
//               {nameError}
//             </Typography>
//           )}
//         </Stack>
//       )}
//
//       {(modelName || isEdit) && !isExternal && (
//         <Box>
//           <Typography variant="subtitle1" sx={{ mb: 1 }}>
//             Environment variable names
//           </Typography>
//           <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
//             The platform injects the values at runtime. Edit only if your code uses different
//             names.
//           </Typography>
//           <ListingTable.Container>
//             <ListingTable density="compact">
//               <ListingTable.Head>
//                 <ListingTable.Row>
//                   <ListingTable.Cell>Variable name</ListingTable.Cell>
//                   <ListingTable.Cell>Value at runtime</ListingTable.Cell>
//                 </ListingTable.Row>
//               </ListingTable.Head>
//               <ListingTable.Body>
//                 {ENV_VAR_KEYS.map((key) => (
//                   <ListingTable.Row key={key}>
//                     <ListingTable.Cell>
//                       <TextInput
//                         maxLength={INPUT_LIMITS.KEY}
//                         value={envVarNames[key] ?? ""}
//                         onChange={(e) => {
//                           envVarNamesEdited.current = true;
//                           setEnvVarNames((prev) => ({ ...prev, [key]: e.target.value }));
//                         }}
//                         copyable
//                         copyTooltipText={`Copy ${envVarNames[key] ?? key}`}
//                         size="small"
//                       />
//                     </ListingTable.Cell>
//                     <ListingTable.Cell>
//                       <Typography variant="body2" color="text.secondary">
//                         {envVarDescriptions[key]}
//                       </Typography>
//                     </ListingTable.Cell>
//                   </ListingTable.Row>
//                 ))}
//               </ListingTable.Body>
//             </ListingTable>
//           </ListingTable.Container>
//         </Box>
//       )}
//
//       <Box sx={{ display: "flex", gap: 1, justifyContent: "flex-start" }}>
//         <Button variant="outlined" onClick={() => allowNavigation(() => navigate(backHref))}>
//           Cancel
//         </Button>
//         <Button
//           variant="contained"
//           onClick={handleSave}
//           disabled={mutation.isPending || !modelName || (isEdit && !isDirty)}
//         >
//           {mutation.isPending ? "Saving…" : isEdit ? "Save" : "Add configuration"}
//         </Button>
//       </Box>
//     </Stack>
//   );
// }
//
// export default ModelConfigForm;
