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
// import { generatePath, Link as RouterLink, useLocation, useNavigate } from "react-router-dom";
// import {
//   Alert,
//   Avatar,
//   Box,
//   Button,
//   Card,
//   CardContent,
//   Chip,
//   Grid,
//   Link,
//   ListingTable,
//   Stack,
//   Typography,
// } from "@wso2/oxygen-ui";
// import { Cpu, Edit } from "@wso2/oxygen-ui-icons-react";
// import { PageLayout, TextInput } from "@agent-management-platform/views";
// import {
//   useGetModel,
//   useListModelEndpoints,
// } from "@agent-management-platform/api-client";
// import {
//   absoluteRouteMap,
//   type AgentModelConfigResponse,
// } from "@agent-management-platform/types";
// import { LLMProxyAPIKeysSection } from "../Configure/subComponents/LLMProxyAPIKeysSection";
// import { useModelsAvailable } from "../hooks/useModelsAvailable";
// import { endpointUrlFor, modelBindingOf, modelViewHref } from "./modelBinding";
//
// export interface ModelConfigViewProps {
//   orgId: string;
//   projectId: string;
//   agentId: string;
//   config: AgentModelConfigResponse;
//   /** Environment whose key the key section manages. */
//   envName: string;
//   isExternal: boolean;
//   canWrite: boolean;
//   backHref: string;
// }
//
// type AuthInfoEntry = { type: string; in: string; name: string; value?: string };
//
// const monoSx = { fontFamily: "monospace" } as const;
//
// const ENV_VAR_DESCRIPTIONS: Record<string, string> = {
//   url: "The endpoint's base URL on this environment's AI gateway",
//   apikey: "The API key AMP issued to this agent for the model",
// };
//
// /**
//  * A model configuration that binds a Model: which Model and endpoint the agent
//  * calls, where, and how it authenticates. Changing the Model or endpoint is on
//  * the edit page; the binding never turns into a provider one.
//  */
// export function ModelConfigView({
//   orgId,
//   projectId,
//   agentId,
//   config,
//   envName,
//   isExternal,
//   canWrite,
//   backHref,
// }: ModelConfigViewProps) {
//   const navigate = useNavigate();
//   const location = useLocation();
//   const modelsAvailable = useModelsAvailable();
//   const binding = modelBindingOf(config);
//   const mapping = Object.values(config.envMappings ?? {})[0]?.configuration;
//
//   const { data: model } = useGetModel({ orgName: orgId, modelId: binding?.modelName });
//   const { data: endpoints } = useListModelEndpoints({ orgName: orgId }, { limit: 100 });
//   const endpoint = endpoints?.list.find((e) => e.metadata.name === binding?.endpointName);
//   const url = mapping?.url || endpointUrlFor(endpoint, model);
//   const clientModelName = model?.spec.modelName ?? binding?.modelName ?? "";
//
//   // Set by the add page: the key is in the create response only.
//   const authInfoByEnv = (location.state as { authInfoByEnv?: Record<string, AuthInfoEntry> })
//     ?.authInfoByEnv;
//   const issuedKey = authInfoByEnv ? Object.values(authInfoByEnv)[0] : undefined;
//
//   const editHref = generatePath(
//     absoluteRouteMap.children.org.children.projects.children.agents.children.configure.children
//       .llmProviders.children.edit.path,
//     { orgId, projectId, agentId, configId: config.uuid },
//   );
//
//   const modelTitle = model?.spec.displayName || binding?.modelName;
//
//   return (
//     <PageLayout
//       title={config.name}
//       backHref={backHref}
//       disableIcon
//       backLabel="Back to configure"
//       actions={
//         canWrite ? (
//           <Button
//             variant="outlined"
//             size="small"
//             startIcon={<Edit size={16} />}
//             onClick={() => navigate(editHref)}
//           >
//             Edit configuration
//           </Button>
//         ) : undefined
//       }
//     >
//       <Stack spacing={3}>
//         {issuedKey?.value && (
//           <Alert severity="warning">
//             <Stack spacing={1.5}>
//               <Typography variant="body2" fontWeight={600}>
//                 Copy the API key now. You won&apos;t be able to see it again.
//               </Typography>
//               <TextInput
//                 label="API key"
//                 type="password"
//                 value={issuedKey.value}
//                 copyable
//                 copyTooltipText="Copy API key"
//                 slotProps={{ input: { readOnly: true } }}
//                 size="small"
//               />
//             </Stack>
//           </Alert>
//         )}
//
//         <Card variant="outlined">
//           <CardContent>
//             <Stack direction="row" spacing={2} alignItems="flex-start">
//               <Avatar sx={{ width: 36, height: 36, bgcolor: "action.selected", color: "text.primary" }}>
//                 <Cpu size={18} />
//               </Avatar>
//               <Stack spacing={1} sx={{ minWidth: 0, flexGrow: 1 }}>
//                 <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
//                   {modelsAvailable && binding ? (
//                     <Link
//                       component={RouterLink}
//                       to={modelViewHref(orgId, binding.modelName)}
//                       underline="hover"
//                       variant="h4"
//                     >
//                       {modelTitle}
//                     </Link>
//                   ) : (
//                     <Typography variant="h4">{modelTitle}</Typography>
//                   )}
//                   <Chip size="small" variant="outlined" label={`Model · ${clientModelName}`} />
//                 </Stack>
//                 <Grid container spacing={2}>
//                   <Grid size={{ xs: 12, md: 4 }}>
//                     <Typography variant="caption" color="text.secondary">
//                       Endpoint
//                     </Typography>
//                     <Typography variant="body2">
//                       {binding?.endpointName}
//                       {endpoint?.spec.context ? ` · ${endpoint.spec.context}` : ""}
//                     </Typography>
//                   </Grid>
//                   <Grid size={{ xs: 12, md: 8 }}>
//                     <Typography variant="caption" color="text.secondary">
//                       URL
//                     </Typography>
//                     <Typography variant="body2" sx={{ ...monoSx, wordBreak: "break-all" }}>
//                       {url ?? "Not available yet"}
//                     </Typography>
//                   </Grid>
//                 </Grid>
//                 <Typography variant="body2" color="text.secondary">
//                   The agent sends{" "}
//                   <Box component="code" sx={monoSx}>
//                     &quot;model&quot;: &quot;{clientModelName}&quot;
//                   </Box>{" "}
//                   with each request. The model&apos;s own targets, routing and policies apply; this
//                   configuration has no guardrails or resilience settings of its own.
//                 </Typography>
//               </Stack>
//             </Stack>
//           </CardContent>
//         </Card>
//
//         {!isExternal && (config.environmentVariables?.length ?? 0) > 0 && (
//           <Box>
//             <Typography variant="subtitle1" sx={{ mb: 1 }}>
//               Environment variable names
//             </Typography>
//             <ListingTable.Container>
//               <ListingTable density="compact">
//                 <ListingTable.Head>
//                   <ListingTable.Row>
//                     <ListingTable.Cell>Variable name</ListingTable.Cell>
//                     <ListingTable.Cell>Value at runtime</ListingTable.Cell>
//                   </ListingTable.Row>
//                 </ListingTable.Head>
//                 <ListingTable.Body>
//                   {config.environmentVariables.map((ev) => (
//                     <ListingTable.Row key={ev.key}>
//                       <ListingTable.Cell>
//                         <Typography component="code" variant="body2" sx={monoSx}>
//                           {ev.name}
//                         </Typography>
//                       </ListingTable.Cell>
//                       <ListingTable.Cell>
//                         <Typography variant="body2" color="text.secondary">
//                           {ENV_VAR_DESCRIPTIONS[ev.key] ?? ev.key}
//                         </Typography>
//                       </ListingTable.Cell>
//                     </ListingTable.Row>
//                   ))}
//                 </ListingTable.Body>
//               </ListingTable>
//             </ListingTable.Container>
//           </Box>
//         )}
//
//         {isExternal && (
//           <LLMProxyAPIKeysSection
//             orgName={orgId}
//             projName={projectId}
//             agentName={agentId}
//             configId={config.uuid}
//             envName={envName}
//             description={`The API key this agent sends to call ${clientModelName}. It is issued on the model endpoint the agent calls and shows in that endpoint's API keys. Only one key exists per configuration.`}
//             emptyDescription="Generate an API key for this agent to call the model."
//             keyDisplayName="Model endpoint API key"
//           />
//         )}
//
//         <Typography variant="body2" color="text.secondary">
//           This configuration calls a model. To use an LLM service provider instead, delete it and
//           add a new configuration.
//         </Typography>
//       </Stack>
//     </PageLayout>
//   );
// }
//
// export default ModelConfigView;
