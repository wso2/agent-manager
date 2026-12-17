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
//   Alert,
//   AlertTitle,
//   Box,
//   Button,
//   Form,
//   Grid,
//   MenuItem,
//   Stack,
//   Typography,
// } from "@wso2/oxygen-ui";
// import { MessageSquare } from "@wso2/oxygen-ui-icons-react";
// import { useNavigate } from "react-router-dom";
// import {
//   modelEndpointDocument,
//   useCreateModelEndpoint,
//   useUpdateModelEndpoint,
// } from "@agent-management-platform/api-client";
// import {
//   PolicyListSection,
//   useUnsavedChangesGuard,
// } from "@agent-management-platform/shared-component";
// import {
//   FormGridSpacer,
//   PageLayout,
//   SelectionCard,
//   selectionGridSx,
//   TextInput,
//   useReturnTo,
// } from "@agent-management-platform/views";
// import {
//   RESERVED_MODEL_ENDPOINT,
//   type AffectedBinding,
//   type EndpointModelIssue,
//   type ModelEndpointDocument,
// } from "@agent-management-platform/types";
// import {
//   gatewayLabel,
//   useEndpoints,
//   useModelsAccess,
//   usePlacementGateways,
// } from "../hooks/useModelsData";
// import { currentGatewayIds, gatewayHandles } from "../utils/deploymentStatus";
// import {
//   CLIENT_FORMATS,
//   CONTEXT_MAX,
//   defaultTransformers,
//   DESCRIPTION_MAX,
//   DISPLAY_NAME_MAX,
//   emptyEndpointForm,
//   endpointFormFromDocument,
//   endpointSpecFromForm,
//   gatewayOrigin,
//   IDENTIFIER_MAX,
//   RESERVED_CONTEXT,
//   hasRequiredEndpointFields,
//   validateEndpointForm,
//   type EndpointFormErrors,
//   type EndpointFormValues,
// } from "../utils/endpointForm";
// import { toIdentifier } from "../utils/modelForm";
// import { removeSelection, upsertSelection } from "../utils/policies";
// import {
//   isForceableEdit,
//   NAME_TAKEN_CODES,
//   plural,
//   refusalFromError,
//   refusalTitle,
//   type Refusal,
// } from "../utils/refusals";
// import { endpointPath, endpointsPath } from "../utils/paths";
// import { AffectedAgentsDialog } from "../subComponents/AffectedAgentsDialog";
// import { DeploySection } from "../subComponents/DeploySection";
// import { ModelsRefusalDialog } from "../subComponents/ModelsRefusalDialog";
// import { RefusalAlert } from "../subComponents/RefusalAlert";
// import { TransformersSection } from "./subComponents/TransformersSection";
//
// export interface EndpointFormProps {
//   orgId: string;
//   endpoint?: ModelEndpointDocument;
// }
//
// const shortField = { xs: 12, md: 6, xl: 4 } as const;
// const longField = { xs: 12, xl: 8 } as const;
//
// /** Create and edit page for a model endpoint. */
// export function EndpointForm({ orgId, endpoint }: EndpointFormProps) {
//   const isEdit = Boolean(endpoint);
//   const navigate = useNavigate();
//   const { canDeploy } = useModelsAccess();
//   const returnTo = useReturnTo(
//     endpoint ? endpointPath(orgId, endpoint.metadata.name) : endpointsPath(orgId),
//   );
//
//   const [initial] = useState(() =>
//     endpoint ? endpointFormFromDocument(endpoint) : emptyEndpointForm(),
//   );
//   const [values, setValues] = useState<EndpointFormValues>(initial);
//   const [errors, setErrors] = useState<EndpointFormErrors>({});
//   const [submitted, setSubmitted] = useState(false);
//   const [identifierEdited, setIdentifierEdited] = useState(isEdit);
//   const [submitRefusal, setSubmitRefusal] = useState<Refusal>();
//   const [affected, setAffected] = useState<AffectedBinding[]>();
//   const [unservable, setUnservable] = useState<EndpointModelIssue[]>();
//
//   const placement = usePlacementGateways(orgId);
//   const { byName } = useEndpoints(orgId);
//   const placedOn = endpoint
//     ? currentGatewayIds(endpoint.spec.gateways, endpoint.status, placement.gateways)
//     : [];
//   const [deploy, setDeploy] = useState(!isEdit);
//   const [gatewayIds, setGatewayIds] = useState<string[]>([]);
//   const [gatewaysValid, setGatewaysValid] = useState(true);
//   const [gatewayError, setGatewayError] = useState<string>();
//
//   const { mutateAsync: createEndpoint, isPending: creating } = useCreateModelEndpoint({
//     showError: false,
//   });
//   const { mutateAsync: updateEndpoint, isPending: updating } = useUpdateModelEndpoint({
//     showError: false,
//   });
//   const isPending = creating || updating;
//
//   const isDirty =
//     JSON.stringify(values) !== JSON.stringify(initial) ||
//     deploy !== !isEdit;
//   const { allowNavigation } = useUnsavedChangesGuard(isDirty && !isPending);
//
//   // The gateway's host, read from the reserved endpoint's URL on the chosen (or first) gateway,
//   // for the URL change a context edit makes.
//   const reservedUrls = byName.get(RESERVED_MODEL_ENDPOINT)?.status?.baseUrls ?? [];
//   const hostGateway = placedOn[0] ?? gatewayIds[0];
//   const hostUrl = (reservedUrls.find((u) => u.gatewayId === hostGateway) ?? reservedUrls[0])?.url;
//   const origin = hostUrl ? gatewayOrigin(hostUrl, RESERVED_CONTEXT) : undefined;
//
//   const update = (next: EndpointFormValues) => {
//     setValues(next);
//     if (submitted) setErrors(validateEndpointForm(next, { isEdit }));
//   };
//   const setField = <K extends keyof EndpointFormValues>(key: K, value: EndpointFormValues[K]) =>
//     update({ ...values, [key]: value });
//
//   const describeBinding = () => {
//     if (!endpoint) return undefined;
//     const changes: string[] = [];
//     if (values.context.trim() !== endpoint.spec.context) {
//       const host = origin ?? "";
//       changes.push(`URL changes from ${host}${endpoint.spec.context} to ${host}${values.context.trim()}.`);
//     }
//     if (values.inboundFormat !== (endpoint.spec.inboundFormat ?? "openai")) {
//       changes.push("Client format changes.");
//     }
//     if (values.securityEnabled !== (endpoint.spec.security?.enabled !== false)) {
//       changes.push(values.securityEnabled ? "API keys are now required." : "API keys are turned off.");
//     }
//     return changes.join(" ") || undefined;
//   };
//
//   const save = async (force = false) => {
//     const gateways =
//       canDeploy && deploy && placedOn.length === 0 && gatewayIds.length
//         ? gatewayHandles(gatewayIds, placement.gateways)
//         : undefined;
//     const body = modelEndpointDocument(
//       values.identifier.trim(),
//       endpointSpecFromForm(values, gateways),
//     );
//     setSubmitRefusal(undefined);
//     try {
//       if (endpoint) {
//         await updateEndpoint({
//           params: { orgName: orgId, endpointId: endpoint.metadata.name },
//           body,
//           force,
//         });
//         setAffected(undefined);
//         allowNavigation(() => navigate(returnTo));
//       } else {
//         const created = await createEndpoint({ params: { orgName: orgId }, body });
//         allowNavigation(() =>
//           navigate(endpointPath(orgId, created?.metadata?.name ?? body.metadata.name), {
//             replace: true,
//           }),
//         );
//       }
//     } catch (err) {
//       const refusal = refusalFromError(err);
//       setAffected(undefined);
//       if (endpoint && !force && isForceableEdit(refusal) && refusal.kind === "bindings") {
//         setAffected(refusal.bindings);
//         return;
//       }
//       if (refusal.code === "MODEL_ENDPOINT_UNSERVABLE" && refusal.kind === "models") {
//         setUnservable(refusal.models);
//         return;
//       }
//       if (NAME_TAKEN_CODES.includes(refusal.code)) {
//         setErrors((prev) => ({ ...prev, identifier: refusal.message }));
//       }
//       if (refusal.code === "CONTEXT_IN_USE" || refusal.code === "RESERVED_ENDPOINT") {
//         setErrors((prev) => ({ ...prev, context: refusal.message }));
//       }
//       setSubmitRefusal(refusal);
//       window.scrollTo?.({ top: 0, behavior: "smooth" });
//     }
//   };
//
//   const handleSubmit = (e: React.FormEvent) => {
//     e.preventDefault();
//     setSubmitted(true);
//     const next = validateEndpointForm(values, { isEdit });
//     setErrors(next);
//     const needsGateway =
//       canDeploy &&
//       deploy &&
//       placedOn.length === 0 &&
//       placement.gateways.length > 0 &&
//       (gatewayIds.length === 0 || !gatewaysValid);
//     setGatewayError(needsGateway ? "Choose a gateway, or clear Deploy." : undefined);
//     if (Object.keys(next).length || needsGateway) return;
//     void save();
//   };
//
//   return (
//     <PageLayout
//       title={isEdit ? "Edit endpoint" : "Add endpoint"}
//       avatar={null}
//       backHref={returnTo}
//       backLabel={isEdit ? "Back to endpoint" : "Back to Model endpoints"}
//       description={
//         endpoint
//           ? `${endpoint.spec.displayName} · ${endpoint.metadata.name}. Changes to the base path, ` +
//             "client format or API keys that break agents using it ask you first. Changes that " +
//             "would leave it unable to serve its models are refused."
//           : undefined
//       }
//     >
//       <form onSubmit={handleSubmit} noValidate>
//         <Stack spacing={3}>
//           {submitRefusal && (
//             <RefusalAlert
//               title={refusalTitle(
//                 submitRefusal.code,
//                 isEdit ? "Couldn't save the endpoint" : "Couldn't create the endpoint",
//               )}
//               refusal={submitRefusal}
//               onClose={() => setSubmitRefusal(undefined)}
//             />
//           )}
//
//           <Form.Section>
//             <Form.Header>Basic details</Form.Header>
//             <Grid container spacing={2}>
//               <Grid size={shortField}>
//                 <TextInput
//                   id="endpoint-display-name"
//                   label="Display name"
//                   size="small"
//                   placeholder="e.g. Partner Model Endpoint"
//                   value={values.displayName}
//                   maxLength={DISPLAY_NAME_MAX}
//                   hideCharacterCount={values.displayName.length < DISPLAY_NAME_MAX - 10}
//                   onChange={(e) => {
//                     const displayName = e.target.value;
//                     update({
//                       ...values,
//                       displayName,
//                       ...(identifierEdited ? {} : { identifier: toIdentifier(displayName) }),
//                     });
//                   }}
//                   error={Boolean(errors.displayName)}
//                   helperText={errors.displayName}
//                   disabled={isPending}
//                 />
//               </Grid>
//               <Grid size={shortField}>
//                 <TextInput
//                   id="endpoint-identifier"
//                   label="Identifier"
//                   size="small"
//                   placeholder="e.g. partners"
//                   value={values.identifier}
//                   maxLength={IDENTIFIER_MAX}
//                   hideCharacterCount={values.identifier.length < IDENTIFIER_MAX - 5}
//                   onChange={(e) => {
//                     setIdentifierEdited(true);
//                     setField("identifier", e.target.value);
//                   }}
//                   error={Boolean(errors.identifier)}
//                   helperText={
//                     errors.identifier ??
//                     (isEdit ? "Can't be changed." : "Can't be changed later.")
//                   }
//                   disabled={isPending || isEdit}
//                 />
//               </Grid>
//               <FormGridSpacer />
//               <Grid size={longField}>
//                 <TextInput
//                   id="endpoint-context"
//                   label="Context path"
//                   size="small"
//                   placeholder="e.g. /partners/v1"
//                   value={values.context}
//                   maxLength={CONTEXT_MAX}
//                   hideCharacterCount={values.context.length < CONTEXT_MAX - 20}
//                   onChange={(e) => setField("context", e.target.value)}
//                   error={Boolean(errors.context)}
//                   helperText={errors.context}
//                   disabled={isPending}
//                 />
//               </Grid>
//               <Grid size={shortField}>
//                 <TextInput
//                   id="endpoint-version"
//                   label="Version"
//                   size="small"
//                   placeholder="e.g. v1.0"
//                   value={values.version}
//                   onChange={(e) => setField("version", e.target.value)}
//                   error={Boolean(errors.version)}
//                   helperText={errors.version}
//                   disabled={isPending}
//                 />
//               </Grid>
//               <Grid size={longField}>
//                 <TextInput
//                   id="endpoint-description"
//                   label="Description (optional)"
//                   size="small"
//                   multiline
//                   minRows={2}
//                   placeholder="e.g. Endpoint for partner applications"
//                   value={values.description}
//                   maxLength={DESCRIPTION_MAX}
//                   hideCharacterCount={values.description.length < DESCRIPTION_MAX - 100}
//                   onChange={(e) => setField("description", e.target.value)}
//                   disabled={isPending}
//                 />
//               </Grid>
//             </Grid>
//           </Form.Section>
//
//           <Form.Section>
//             <Form.Header>Client format</Form.Header>
//             <Typography variant="body2" color="text.secondary">
//               The API shape your clients send. Errors and the model list are returned in the same
//               format. Chat only for now; providers that speak another format need a transformer
//               (below).
//             </Typography>
//             <Box role="radiogroup" aria-label="Client format" sx={{ ...selectionGridSx(3), mt: 1 }}>
//               {CLIENT_FORMATS.map((f) => (
//                 <SelectionCard
//                   key={f.value}
//                   icon={<MessageSquare size={18} />}
//                   title={f.label}
//                   description={`${f.description} ${f.paths[0]}`}
//                   fullDescription={`${f.description} ${f.paths.join(", ")}`}
//                   selected={values.inboundFormat === f.value}
//                   disabled={isPending}
//                   onSelect={() =>
//                     update({
//                       ...values,
//                       inboundFormat: f.value,
//                       // A format change starts from that format's defaults, unless edited.
//                       transformers:
//                         values.inboundFormat === f.value
//                           ? values.transformers
//                           : defaultTransformers(f.value),
//                     })
//                   }
//                 />
//               ))}
//             </Box>
//           </Form.Section>
//
//           <Form.Section>
//             <Form.Header>Authentication</Form.Header>
//             <Grid container spacing={2}>
//               <Grid size={shortField}>
//                 <TextInput
//                   select
//                   id="endpoint-security"
//                   label="Security"
//                   size="small"
//                   value={values.securityEnabled ? "api-key" : "none"}
//                   onChange={(e) => setField("securityEnabled", e.target.value === "api-key")}
//                   slotProps={{ select: { SelectDisplayProps: { "aria-label": "Security" } } }}
//                   helperText={
//                     values.securityEnabled
//                       ? "Callers send a model API key in the Authorization header."
//                       : undefined
//                   }
//                   disabled={isPending}
//                 >
//                   <MenuItem value="api-key">API key</MenuItem>
//                   <MenuItem value="none">None</MenuItem>
//                 </TextInput>
//               </Grid>
//             </Grid>
//             {!values.securityEnabled && (
//               <Alert severity="warning" sx={{ mt: 1 }}>
//                 Anyone who can reach the gateway can call the models on this endpoint.
//               </Alert>
//             )}
//           </Form.Section>
//
//           <PolicyListSection
//             title="Endpoint policies (optional)"
//             description="Run first for every model on this endpoint. A limit here is shared by all of them."
//             addButtonLabel="Add policy"
//             drawerAddTitle="Add policy"
//             drawerEditTitle="Edit policy"
//             policies={values.policies}
//             onAdd={(p) => setField("policies", upsertSelection(values.policies, p))}
//             onEdit={(p) => setField("policies", upsertSelection(values.policies, p))}
//             onRemove={(name, version) =>
//               setField("policies", removeSelection(values.policies, name, version))
//             }
//             onReorder={(next) => setField("policies", next)}
//           />
//
//           <TransformersSection
//             format={values.inboundFormat}
//             transformers={values.transformers}
//             errors={errors}
//             disabled={isPending}
//             onChange={(next) => setField("transformers", next)}
//             onReset={() => setField("transformers", defaultTransformers(values.inboundFormat))}
//           />
//
//           {canDeploy && (
//             <DeploySection
//               orgId={orgId}
//               label={isEdit ? "Deploy after saving" : "Deploy after creating"}
//               help="Deploy the endpoint to the gateways its models run on."
//               checked={deploy}
//               onCheckedChange={setDeploy}
//               gateways={placement.gateways}
//               gatewayIds={gatewayIds}
//               onGatewayIdsChange={(ids) => {
//                 setGatewayIds(ids);
//                 setGatewayError(undefined);
//               }}
//               onValidityChange={setGatewaysValid}
//               gatewayError={gatewayError}
//               isLoading={placement.isLoading}
//               disabled={isPending}
//               placedNote={
//                 isEdit && placedOn.length
//                   ? `Deployed on ${placedOn
//                       .map((id) => gatewayLabel(placement.byId.get(id), id))
//                       .join(", ")}. Saving redeploys it there. To undeploy it, use the endpoint's page.`
//                   : undefined
//               }
//             />
//           )}
//
//           {submitted && Object.keys(errors).length > 0 && (
//             <Alert severity="error">
//               <AlertTitle>Some fields need attention</AlertTitle>
//               Fix the fields marked above, then save again.
//             </Alert>
//           )}
//
//           <Box display="flex" justifyContent="flex-start" gap={1}>
//             <Button
//               variant="outlined"
//               onClick={() => allowNavigation(() => navigate(returnTo))}
//               disabled={isPending}
//             >
//               Cancel
//             </Button>
//             <Button
//               type="submit"
//               variant="contained"
//               disabled={isPending || !hasRequiredEndpointFields(values, { isEdit })}
//             >
//               {isPending
//                 ? isEdit
//                   ? "Saving..."
//                   : "Creating..."
//                 : isEdit
//                   ? "Save changes"
//                   : "Create endpoint"}
//             </Button>
//           </Box>
//         </Stack>
//       </form>
//
//       <AffectedAgentsDialog
//         open={Boolean(affected)}
//         bindings={affected ?? []}
//         intro={`Their model configurations call models on ${endpoint?.metadata.name ?? "this endpoint"}. Saving changes what they call:`}
//         outro={
//           "Their operators must update these agents, or their calls fail after the change. The " +
//           "same check runs when you change the client format or turn API keys on or off."
//         }
//         describe={describeBinding}
//         isPending={isPending}
//         onCancel={() => setAffected(undefined)}
//         onConfirm={() => void save(true)}
//       />
//       <ModelsRefusalDialog
//         open={Boolean(unservable)}
//         title={`Can't save: ${endpoint?.metadata.name ?? "the endpoint"} would stop serving ${plural(
//           unservable?.length ?? 0,
//           "model",
//         )}`}
//         intro="With this change, the gateway can't send these models' requests from this endpoint to their providers:"
//         models={unservable ?? []}
//         hint="Restore the transformer you removed, or change the model's targets or endpoints so it no longer needs one here, then save again."
//         onClose={() => setUnservable(undefined)}
//       />
//     </PageLayout>
//   );
// }
