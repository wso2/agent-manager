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

/* eslint-disable max-len */
// [model-endpoint-pages] Creating and editing model endpoints is held for the next cut: the
// gateways provision the default endpoint, and these pages are not routed. Written for the merged
// Model document (security, transformers and placement in the spec); on restore, save the core
// fields with useCreateModelEndpoint/useUpdateModelEndpoint and the rest with
// useUpdateModelEndpointGatewayConfig. Uncomment to restore.

export {};

// import { useState } from "react";
// import {
//   Box,
//   Button,
//   Form,
//   IconButton,
//   ListingTable,
//   Stack,
//   Tooltip,
//   Typography,
// } from "@wso2/oxygen-ui";
// import { Plus, Trash } from "@wso2/oxygen-ui-icons-react";
// import {
//   getTransformerPoliciesCatalogUrl,
//   useTransformerPoliciesCatalog,
//   type GuardrailDefinition,
// } from "@agent-management-platform/api-client";
// import { PolicySelectorDrawer } from "@agent-management-platform/shared-component";
// import type {
//   ModelEndpointInboundFormat,
//   ModelEndpointTransformer,
// } from "@agent-management-platform/types";
// import {
//   isDefaultTransformerSet,
//   templateLabel,
//   transformerEntryFor,
// } from "../../utils/endpointForm";
//
// export interface TransformersSectionProps {
//   format: ModelEndpointInboundFormat;
//   transformers: ModelEndpointTransformer[];
//   errors: Partial<Record<string, string>>;
//   disabled?: boolean;
//   onChange: (next: ModelEndpointTransformer[]) => void;
//   onReset: () => void;
// }
//
// /** "v0" for hub version "0.10": an endpoint names a transformer by its major version. */
// export const transformerMajorVersion = (version: string) =>
//   `v${version.replace(/^v/i, "").split(".")[0]}`;
//
// /** Which providers an entry converts for: a template ("Anthropic"), or one named provider. */
// const appliesTo = (t: ModelEndpointTransformer) =>
//   t.provider ? `${t.provider} (provider)` : templateLabel(t.template ?? "");
//
// /**
//  * Converters from the endpoint's format to a provider's: the defaults, plus any added from the
//  * policy hub's LLM Transformation policies. Each transformer is for one provider template, so
//  * picking it is enough; an endpoint has one per template.
//  */
// export function TransformersSection({
//   format,
//   transformers,
//   errors,
//   disabled = false,
//   onChange,
//   onReset,
// }: TransformersSectionProps) {
//   const [picking, setPicking] = useState(false);
//   const hubConfigured = Boolean(getTransformerPoliciesCatalogUrl());
//   // Loaded with the section: the table names each transformer as the picker does.
//   const catalog = useTransformerPoliciesCatalog();
//   const hubByName = new Map((catalog.data?.data ?? []).map((p) => [p.name, p]));
//   /** The hub's display name and version for a saved entry, when its major version matches. */
//   const shown = (t: ModelEndpointTransformer) => {
//     const hub = hubByName.get(t.type);
//     return hub && t.version === transformerMajorVersion(hub.version)
//       ? { name: hub.displayName || hub.name, version: hub.version }
//       : { name: t.type, version: t.version ?? "—" };
//   };
//   const isDefault = isDefaultTransformerSet(format, transformers);
//
//   // Only the transformers AMP knows the template of can be placed on the endpoint.
//   const placeable = (policies: GuardrailDefinition[]) =>
//     policies.filter((p) => transformerEntryFor(p.name, transformerMajorVersion(p.version)));
//   // A template already converted for can't take a second transformer.
//   const usedTemplates = new Set(transformers.map((t) => t.template).filter(Boolean));
//   const taken = (catalog.data?.data ?? [])
//     .filter((p) => {
//       const entry = transformerEntryFor(p.name, transformerMajorVersion(p.version));
//       return entry?.template && usedTemplates.has(entry.template);
//     })
//     .map((p) => p.name);
//
//   const pick = (policy: GuardrailDefinition) => {
//     const entry = transformerEntryFor(policy.name, transformerMajorVersion(policy.version));
//     if (entry) onChange([...transformers, entry]);
//     setPicking(false);
//   };
//
//   return (
//     <Form.Section>
//       <Form.Header>Provider transformers</Form.Header>
//       <Typography variant="body2" color="text.secondary">
//         Convert requests from this endpoint&apos;s format to a provider&apos;s, and responses
//         back. Each transformer is for one type of provider.
//         {format === "openai" ? " OpenAI providers need none on an OpenAI endpoint." : ""}
//       </Typography>
//       <Stack spacing={1.5} sx={{ mt: 1 }}>
//         {transformers.length === 0 ? (
//           <Typography variant="body2" color="text.secondary">
//             No transformers: only providers that speak this format can serve its models.
//           </Typography>
//         ) : (
//           <ListingTable.Container>
//             <ListingTable>
//               <ListingTable.Head>
//                 <ListingTable.Row>
//                   <ListingTable.Cell>Provider type</ListingTable.Cell>
//                   <ListingTable.Cell>Transformer</ListingTable.Cell>
//                   <ListingTable.Cell>Version</ListingTable.Cell>
//                   <ListingTable.Cell align="right">Actions</ListingTable.Cell>
//                 </ListingTable.Row>
//               </ListingTable.Head>
//               <ListingTable.Body>
//                 {transformers.map((t, i) => {
//                   const { name, version } = shown(t);
//                   return (
//                     <ListingTable.Row key={`${t.provider ?? ""}|${t.template ?? ""}|${i}`}>
//                       <ListingTable.Cell>
//                         {appliesTo(t)}
//                         {errors[`transformers.${i}`] && (
//                           <Typography variant="caption" color="error" component="div">
//                             {errors[`transformers.${i}`]}
//                           </Typography>
//                         )}
//                       </ListingTable.Cell>
//                       <ListingTable.Cell>
//                         <Tooltip title={t.type} placement="top">
//                           <Typography variant="body2">{name}</Typography>
//                         </Tooltip>
//                       </ListingTable.Cell>
//                       <ListingTable.Cell>{version}</ListingTable.Cell>
//                       <ListingTable.Cell align="right">
//                         <Tooltip title="Remove">
//                           <IconButton
//                             size="small"
//                             aria-label={`Remove ${t.provider ?? t.template} transformer`}
//                             onClick={() => onChange(transformers.filter((_, j) => j !== i))}
//                             disabled={disabled}
//                           >
//                             <Trash size={16} />
//                           </IconButton>
//                         </Tooltip>
//                       </ListingTable.Cell>
//                     </ListingTable.Row>
//                   );
//                 })}
//               </ListingTable.Body>
//             </ListingTable>
//           </ListingTable.Container>
//         )}
//         <Box display="flex" gap={1} flexWrap="wrap">
//           <Button
//             variant="outlined"
//             startIcon={<Plus size={16} />}
//             onClick={() => setPicking(true)}
//             disabled={disabled}
//           >
//             Add transformer
//           </Button>
//           {format === "openai" && !isDefault && (
//             <Button variant="text" onClick={onReset} disabled={disabled}>
//               Reset to default transformers
//             </Button>
//           )}
//         </Box>
//       </Stack>
//
//       <PolicySelectorDrawer
//         open={picking}
//         onClose={() => setPicking(false)}
//         onSubmit={pick}
//         selectOnly
//         catalogData={catalog.data ?? { count: 0, data: [] }}
//         isLoadingCatalog={hubConfigured && catalog.isLoading}
//         catalogError={catalog.error ?? undefined}
//         filterPolicies={placeable}
//         disabledPolicyNames={taken}
//         title="Transformers"
//         subtitle="From the policy hub's LLM Transformation policies. Already added ones are ticked."
//         policyNoun="transformer"
//         loadingLabel="Loading transformers..."
//         searchPlaceholder="Search transformers"
//         catalogErrorLabel="Failed to load transformers from the policy hub."
//         emptyCatalogTitle="No transformers available"
//         emptyCatalogDescription={
//           hubConfigured
//             ? "The policy hub lists no LLM Transformation policies."
//             : "The policy hub isn't configured, so no transformers can be listed."
//         }
//       />
//     </Form.Section>
//   );
// }
