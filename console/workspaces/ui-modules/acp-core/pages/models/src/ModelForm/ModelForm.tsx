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

import { useState } from "react";
import { Alert, AlertTitle, Box, Button, Form, Grid, Stack } from "@wso2/oxygen-ui";
import { useNavigate } from "react-router-dom";
import { modelDocument, useModelPoliciesCatalog } from "@agent-management-platform/api-client";
import {
  comparableModelForm,
  DeploySection,
  DESCRIPTION_MAX,
  DISPLAY_NAME_MAX,
  emptyModelForm,
  emptyTarget,
  filterModelPolicies,
  gatewayHandles,
  hasRequiredModelFields,
  IDENTIFIER_MAX,
  MODEL_NAME_MAX,
  type ModelFormErrors,
  type ModelFormValues,
  modelGatewayConfigFromForm,
  ModelNotDeployedAlert,
  modelPath,
  modelsPath,
  modelSpecFromForm,
  NAME_TAKEN_CODES,
  policyLabel,
  PolicyListSection,
  type PolicySelection,
  rateLimitSummary,
  type Refusal,
  RefusalAlert,
  refusalFromError,
  refusalTitle,
  removeSelection,
  type TargetFormValue,
  toIdentifier,
  upsertSelection,
  useCreateModelFlow,
  useModelsAccess,
  usePlacementGateways,
  useProviders,
  useUnsavedChangesGuard,
  validateModelForm,
} from "@agent-management-platform/shared-component";
import {
  FormGridSpacer,
  PageLayout,
  TextInput,
  useIsUIModuleInstalled,
  useReturnTo,
} from "@agent-management-platform/views";
import { TargetsSection } from "./subComponents/TargetsSection";

const withLabel = (p: PolicySelection): PolicySelection => ({ ...p, displayName: policyLabel(p) });

export interface ModelFormProps {
  orgId: string;
}

const shortField = { xs: 12, md: 6, xl: 4 } as const;
const longField = { xs: 12, xl: 8 } as const;

/**
 * The Add model page. Once created, a Model's name and description change on its Edit page, and
 * its targets, routing and endpoints on its tabs. Its policies and where it is deployed are the
 * AI Gateway's: asked for here only while the gateway is on, saved to the Model's gateway config
 * after the Model is created, and changed later on the gateway's tabs.
 */
export function ModelForm({ orgId }: ModelFormProps) {
  const navigate = useNavigate();
  const { canDeploy, canWriteGateway } = useModelsAccess();
  // undefined while detection runs; the gateway sections wait for true.
  const gatewayOn = useIsUIModuleInstalled("ai-gateway") === true;
  const returnTo = useReturnTo(modelsPath(orgId));

  const [initial] = useState(emptyModelForm);
  const [values, setValues] = useState<ModelFormValues>(initial);
  const [errors, setErrors] = useState<ModelFormErrors>({});
  const [submitted, setSubmitted] = useState(false);
  const [submitRefusal, setSubmitRefusal] = useState<Refusal>();
  const [identifierEdited, setIdentifierEdited] = useState(false);

  const { providers, isLoading: providersLoading } = useProviders(orgId);
  // The picker only fetches its catalog when it isn't filtered, so supply it here.
  const {
    data: policyCatalog,
    isLoading: policyCatalogLoading,
    error: policyCatalogError,
  } = useModelPoliciesCatalog(orgId);
  // A new Model is served on the default endpoint, which each gateway provisions; other
  // endpoints are picked on the Model's Model endpoints tab.
  const placement = usePlacementGateways(orgId);

  const [deploy, setDeploy] = useState(true);
  const [gatewayIds, setGatewayIds] = useState<string[]>([]);
  const [gatewaysValid, setGatewaysValid] = useState(true);
  const [gatewayError, setGatewayError] = useState<string>();

  const flow = useCreateModelFlow(orgId);
  const isPending = flow.isSubmitting;

  const isDirty =
    JSON.stringify(comparableModelForm(values)) !== JSON.stringify(comparableModelForm(initial)) ||
    (gatewayOn && !deploy);
  const { allowNavigation } = useUnsavedChangesGuard(isDirty && !isPending);

  const update = (next: ModelFormValues) => {
    // A taken-name refusal is stale once the names it was about change.
    if (
      submitRefusal &&
      NAME_TAKEN_CODES.includes(submitRefusal.code) &&
      (next.identifier !== values.identifier || next.modelName !== values.modelName)
    ) {
      setSubmitRefusal(undefined);
    }
    setValues(next);
    if (submitted) setErrors(validateModelForm(next));
  };
  const setField = <K extends keyof ModelFormValues>(key: K, value: ModelFormValues[K]) =>
    update({ ...values, [key]: value });

  // The identifier follows the name until the user types their own.
  const setDisplayName = (displayName: string) =>
    update({
      ...values,
      displayName,
      ...(identifierEdited ? {} : { identifier: toIdentifier(displayName) }),
    });

  const setTarget = (index: number, next: TargetFormValue) =>
    setField(
      "targets",
      values.targets.map((t, i) => (i === index ? next : t)),
    );
  const addTarget = () => {
    const target = emptyTarget();
    update({
      ...values,
      targets: [...values.targets, target],
      // New targets start with weight 1; the first keeps whatever it had.
      weights: {
        ...values.weights,
        ...(values.targets.length === 1 && !values.weights[values.targets[0].key]
          ? { [values.targets[0].key]: "1" }
          : {}),
        [target.key]: "1",
      },
    });
  };
  const removeTarget = (index: number) =>
    setField(
      "targets",
      values.targets.filter((_, i) => i !== index),
    );

  // The policy lists stay as they were sent while the Model is being created.
  const unlessPending =
    <A extends unknown[]>(fn: (...args: A) => void) =>
    (...args: A) => {
      if (!isPending) fn(...args);
    };

  // With Deploy on, Create waits for the gateways: a submit before them would create the Model
  // without the deployment asked for.
  const awaitingGateways = gatewayOn && canDeploy && deploy && placement.isLoading;

  const openModel = (name: string) =>
    allowNavigation(() => navigate(modelPath(orgId, name), { replace: true }));

  const save = async () => {
    const gateways =
      gatewayOn && canDeploy && deploy && gatewayIds.length
        ? gatewayHandles(gatewayIds, placement.gateways)
        : undefined;
    const hasGatewaySettings =
      gatewayOn && (values.policies.length > 0 || values.faultPolicies.length > 0 || !!gateways);
    const body = modelDocument(values.identifier.trim(), modelSpecFromForm(values));
    setSubmitRefusal(undefined);
    try {
      const outcome = await flow.submit(
        body,
        hasGatewaySettings ? modelGatewayConfigFromForm(values, gateways) : undefined,
      );
      if (outcome.deployed) openModel(outcome.model.metadata.name);
      else window.scrollTo?.({ top: 0, behavior: "smooth" });
    } catch (err) {
      const refusal = refusalFromError(err);
      if (NAME_TAKEN_CODES.includes(refusal.code)) {
        // A taken model name is on the Model name field when one was typed, else the identifier.
        const field =
          refusal.code === "MODEL_NAME_IN_USE" && values.modelName.trim()
            ? "modelName"
            : "identifier";
        setErrors((prev) => ({ ...prev, [field]: refusal.message }));
      }
      setSubmitRefusal(refusal);
      window.scrollTo?.({ top: 0, behavior: "smooth" });
    }
  };

  const retry = async () => {
    const outcome = await flow.retryDeploy();
    if (outcome?.deployed) openModel(outcome.model.metadata.name);
  };

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (awaitingGateways) return;
    setSubmitted(true);
    const next = validateModelForm(values);
    setErrors(next);
    const needsGateway =
      gatewayOn &&
      canDeploy &&
      deploy &&
      placement.gateways.length > 0 &&
      (gatewayIds.length === 0 || !gatewaysValid);
    setGatewayError(needsGateway ? "Choose a gateway, or clear Deploy." : undefined);
    if (Object.keys(next).length || needsGateway) return;
    void save();
  };

  return (
    <PageLayout
      title="Add model"
      avatar={null}
      backHref={returnTo}
      backLabel="Back to Model catalog"
    >
      <form onSubmit={handleSubmit} noValidate>
        <Stack spacing={3}>
          {flow.notDeployed && (
            <ModelNotDeployedAlert
              notDeployed={flow.notDeployed}
              onRetry={() => void retry()}
              isRetrying={isPending}
              onContinue={() => openModel(flow.notDeployed?.model.metadata.name ?? "")}
            />
          )}
          {submitRefusal && (
            <RefusalAlert
              title={refusalTitle(submitRefusal.code, "Couldn't create the model")}
              refusal={submitRefusal}
              onClose={() => setSubmitRefusal(undefined)}
            />
          )}

          <Form.Section>
            <Form.Header>Basic details</Form.Header>
            <Grid container spacing={2}>
              <Grid size={shortField}>
                <TextInput
                  id="model-display-name"
                  label="Name"
                  size="small"
                  placeholder="e.g. Support Router"
                  value={values.displayName}
                  maxLength={DISPLAY_NAME_MAX}
                  hideCharacterCount={values.displayName.length < DISPLAY_NAME_MAX - 10}
                  onChange={(e) => setDisplayName(e.target.value)}
                  error={Boolean(errors.displayName)}
                  helperText={errors.displayName}
                  disabled={isPending}
                />
              </Grid>
              <Grid size={shortField}>
                <TextInput
                  id="model-identifier"
                  label="Identifier"
                  size="small"
                  placeholder="e.g. support-router"
                  value={values.identifier}
                  maxLength={IDENTIFIER_MAX}
                  hideCharacterCount={values.identifier.length < IDENTIFIER_MAX - 5}
                  onChange={(e) => {
                    setIdentifierEdited(true);
                    setField("identifier", e.target.value);
                  }}
                  error={Boolean(errors.identifier)}
                  helperText={errors.identifier ?? "Can't be changed later."}
                  disabled={isPending}
                />
              </Grid>
              <FormGridSpacer />
              <Grid size={shortField}>
                <TextInput
                  id="model-name"
                  label="Model name (optional)"
                  size="small"
                  placeholder={values.identifier.trim() || "e.g. gpt-4o"}
                  value={values.modelName}
                  maxLength={MODEL_NAME_MAX}
                  hideCharacterCount={values.modelName.length < MODEL_NAME_MAX - 20}
                  onChange={(e) => setField("modelName", e.target.value)}
                  error={Boolean(errors.modelName)}
                  helperText={
                    errors.modelName ??
                    "What clients send in the model field. Leave empty to use the identifier."
                  }
                  disabled={isPending}
                />
              </Grid>
              <Grid size={shortField}>
                <TextInput
                  id="model-version"
                  label="Version"
                  size="small"
                  placeholder="e.g. v1.0"
                  value={values.version}
                  onChange={(e) => setField("version", e.target.value)}
                  error={Boolean(errors.version)}
                  helperText={errors.version}
                  disabled={isPending}
                />
              </Grid>
              <FormGridSpacer columns={8} />
              <Grid size={longField}>
                <TextInput
                  id="model-description"
                  label="Description (optional)"
                  size="small"
                  multiline
                  minRows={2}
                  placeholder="e.g. Splits support traffic across three providers"
                  value={values.description}
                  maxLength={DESCRIPTION_MAX}
                  hideCharacterCount={values.description.length < DESCRIPTION_MAX - 100}
                  onChange={(e) => setField("description", e.target.value)}
                  disabled={isPending}
                />
              </Grid>
            </Grid>
          </Form.Section>

          <TargetsSection
            orgId={orgId}
            targets={values.targets}
            providers={providers}
            providersLoading={providersLoading}
            errors={errors}
            disabled={isPending}
            onChange={setTarget}
            onAdd={addTarget}
            onRemove={removeTarget}
          />

          {values.targets.length > 1 && (
            <Alert severity="info">
              Requests go to the targets in turn (round robin). Change how they&apos;re routed on
              the model&apos;s Routing tab once it&apos;s created.
            </Alert>
          )}

          {/* Policies are saved to the gateway config, which needs model_gateway_write. */}
          {gatewayOn && canWriteGateway && (
            <PolicyListSection
              title="Model policies (optional)"
              description="Add guardrails, rate limits or other policies to this model."
              addButtonLabel="Add policy"
              drawerAddTitle="Add policy"
              filterPolicies={filterModelPolicies}
              catalogData={policyCatalog}
              isLoadingCatalog={policyCatalogLoading}
              catalogError={policyCatalogError}
              getPolicySummary={rateLimitSummary}
              drawerEditTitle="Edit policy"
              policies={values.policies.map(withLabel)}
              readOnly={isPending}
              onAdd={unlessPending((p) => setField("policies", upsertSelection(values.policies, p)))}
              onEdit={unlessPending((p) =>
                setField("policies", upsertSelection(values.policies, p)),
              )}
              onRemove={unlessPending((name, version) =>
                setField("policies", removeSelection(values.policies, name, version)),
              )}
              onReorder={unlessPending((next) => setField("policies", next))}
            />
          )}

          {gatewayOn && canWriteGateway && (
            <PolicyListSection
              title="Fault policies (optional)"
              description=""
              collapsible
              addButtonLabel="Add fault policy"
              drawerAddTitle="Add fault policy"
              drawerEditTitle="Edit fault policy"
              policyNoun="fault policy"
              policies={values.faultPolicies}
              readOnly={isPending}
              onAdd={unlessPending((p) =>
                setField("faultPolicies", upsertSelection(values.faultPolicies, p)),
              )}
              onEdit={unlessPending((p) =>
                setField("faultPolicies", upsertSelection(values.faultPolicies, p)),
              )}
              onRemove={unlessPending((name, version) =>
                setField("faultPolicies", removeSelection(values.faultPolicies, name, version)),
              )}
            />
          )}

          {gatewayOn && canDeploy && (
            <DeploySection
              orgId={orgId}
              label="Deploy after creating"
              help={
                "Providers used for models only are deployed with the model. A provider with its " +
                "own route must already be on the gateway."
              }
              checked={deploy}
              onCheckedChange={setDeploy}
              gateways={placement.gateways}
              gatewayIds={gatewayIds}
              onGatewayIdsChange={(ids) => {
                setGatewayIds(ids);
                setGatewayError(undefined);
              }}
              onValidityChange={setGatewaysValid}
              gatewayError={gatewayError}
              isLoading={placement.isLoading}
              disabled={isPending}
            />
          )}

          {submitted && Object.keys(errors).length > 0 && (
            <Alert severity="error">
              <AlertTitle>Some fields need attention</AlertTitle>
              Fix the fields marked above, then save again.
            </Alert>
          )}

          <Box display="flex" justifyContent="flex-start" gap={1}>
            <Button
              variant="outlined"
              onClick={() => allowNavigation(() => navigate(returnTo))}
              disabled={isPending}
            >
              Cancel
            </Button>
            <Button
              type="submit"
              variant="contained"
              disabled={
                isPending ||
                awaitingGateways ||
                !!flow.notDeployed ||
                !hasRequiredModelFields(values)
              }
            >
              {isPending ? "Creating..." : "Create model"}
            </Button>
          </Box>
        </Stack>
      </form>
    </PageLayout>
  );
}
