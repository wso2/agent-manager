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
import {
  modelDocument,
  useCreateModel,
  useLLMPoliciesCatalog,
  useUpdateModel,
} from "@agent-management-platform/api-client";
import {
  PolicyListSection,
  type PolicySelection,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import { FormGridSpacer, PageLayout, TextInput, useReturnTo } from "@agent-management-platform/views";
import type { AffectedBinding, ModelDocument } from "@agent-management-platform/types";
import {
  gatewayLabel,
  useEndpoints,
  useModelsAccess,
  usePlacementGateways,
  useProviders,
} from "../hooks/useModelsData";
import { currentGatewayIds } from "../utils/deploymentStatus";
import {
  comparableModelForm,
  DESCRIPTION_MAX,
  DISPLAY_NAME_MAX,
  emptyModelForm,
  emptyTarget,
  IDENTIFIER_MAX,
  modelFormFromDocument,
  modelSpecFromForm,
  toIdentifier,
  hasRequiredModelFields,
  validateModelForm,
  type ModelFormErrors,
  type ModelFormValues,
  type TargetFormValue,
} from "../utils/modelForm";
import {
  filterModelPolicies,
  policyLabel,
  rateLimitSummary,
  removeSelection,
  upsertSelection,
} from "../utils/policies";

const withLabel = (p: PolicySelection): PolicySelection => ({ ...p, displayName: policyLabel(p) });
import {
  isForceableEdit,
  NAME_TAKEN_CODES,
  refusalFromError,
  refusalTitle,
  type Refusal,
} from "../utils/refusals";
import { modelPath, modelsPath } from "../utils/paths";
import { AffectedAgentsDialog } from "../subComponents/AffectedAgentsDialog";
import { DeploySection } from "../subComponents/DeploySection";
import { RefusalAlert } from "../subComponents/RefusalAlert";
import { EndpointsSection } from "./subComponents/EndpointsSection";
import { RoutingSection } from "./subComponents/RoutingSection";
import { TargetsSection } from "./subComponents/TargetsSection";

export interface ModelFormProps {
  orgId: string;
  /** The Model to edit; absent on create. */
  model?: ModelDocument;
}

const shortField = { xs: 12, md: 6, xl: 4 } as const;
const longField = { xs: 12, xl: 8 } as const;

/** Create and edit page for a Model. */
export function ModelForm({ orgId, model }: ModelFormProps) {
  const isEdit = Boolean(model);
  const navigate = useNavigate();
  const { canDeploy } = useModelsAccess();
  const listHref = modelsPath(orgId);
  const returnTo = useReturnTo(model ? modelPath(orgId, model.metadata.name) : listHref);

  // Frozen at mount: a refetch of the Model must not move the baseline under the user.
  const [initial] = useState(() => (model ? modelFormFromDocument(model) : emptyModelForm()));
  const [values, setValues] = useState<ModelFormValues>(initial);
  const [errors, setErrors] = useState<ModelFormErrors>({});
  const [submitted, setSubmitted] = useState(false);
  const [submitRefusal, setSubmitRefusal] = useState<Refusal>();
  const [affected, setAffected] = useState<AffectedBinding[]>();
  const [identifierEdited, setIdentifierEdited] = useState(isEdit);

  const { providers, isLoading: providersLoading } = useProviders(orgId);
  // The picker only fetches its catalog when it isn't filtered, so supply it here.
  const {
    data: policyCatalog,
    isLoading: policyCatalogLoading,
    error: policyCatalogError,
  } = useLLMPoliciesCatalog(orgId);
  const { endpoints, isLoading: endpointsLoading } = useEndpoints(orgId);
  const placement = usePlacementGateways(orgId);

  // Edit keeps the placement unless the Model isn't placed yet; moves happen on its page.
  const placedOn = model ? currentGatewayIds(model.spec.gateways, model.status) : [];
  const [deploy, setDeploy] = useState(!isEdit);
  const [gatewayIds, setGatewayIds] = useState<string[]>([]);
  const [gatewaysValid, setGatewaysValid] = useState(true);
  const [gatewayError, setGatewayError] = useState<string>();

  const { mutateAsync: createModel, isPending: creating } = useCreateModel({ showError: false });
  const { mutateAsync: updateModel, isPending: updating } = useUpdateModel({ showError: false });
  const isPending = creating || updating;

  const isDirty =
    JSON.stringify(comparableModelForm(values)) !== JSON.stringify(comparableModelForm(initial)) ||
    deploy !== !isEdit;
  const { allowNavigation } = useUnsavedChangesGuard(isDirty && !isPending);

  const update = (next: ModelFormValues) => {
    setValues(next);
    if (submitted) setErrors(validateModelForm(next, { isEdit }));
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

  const describeBinding = (b: AffectedBinding) => {
    if (!model) return undefined;
    const changes: string[] = [];
    const newName = values.modelName.trim();
    if (newName !== model.spec.modelName) {
      changes.push(`Model name: sends "${model.spec.modelName}", must send "${newName}".`);
    }
    if (b.endpoint && !values.endpoints.includes(b.endpoint)) {
      changes.push(`Its endpoint ${b.endpoint} no longer serves this model.`);
    }
    return changes.join(" ") || undefined;
  };

  const save = async (force = false) => {
    const gateways =
      canDeploy && deploy && placedOn.length === 0 && gatewayIds.length ? gatewayIds : undefined;
    const body = modelDocument(values.identifier.trim(), modelSpecFromForm(values, gateways));
    setSubmitRefusal(undefined);
    try {
      if (model) {
        await updateModel({
          params: { orgName: orgId, modelId: model.metadata.name },
          body,
          force,
        });
        setAffected(undefined);
        allowNavigation(() => navigate(returnTo));
      } else {
        const created = await createModel({ params: { orgName: orgId }, body });
        allowNavigation(() =>
          navigate(modelPath(orgId, created?.metadata?.name ?? body.metadata.name), {
            replace: true,
          }),
        );
      }
    } catch (err) {
      const refusal = refusalFromError(err);
      if (model && !force && isForceableEdit(refusal) && refusal.kind === "bindings") {
        setAffected(refusal.bindings);
        return;
      }
      setAffected(undefined);
      if (NAME_TAKEN_CODES.includes(refusal.code)) {
        setErrors((prev) => ({
          ...prev,
          identifier: refusal.message,
        }));
      }
      setSubmitRefusal(refusal);
      window.scrollTo?.({ top: 0, behavior: "smooth" });
    }
  };

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    setSubmitted(true);
    const next = validateModelForm(values, { isEdit });
    setErrors(next);
    const needsGateway =
      canDeploy &&
      deploy &&
      placedOn.length === 0 &&
      placement.gateways.length > 0 &&
      (gatewayIds.length === 0 || !gatewaysValid);
    setGatewayError(needsGateway ? "Choose a gateway, or clear Deploy." : undefined);
    if (Object.keys(next).length || needsGateway) return;
    void save();
  };

  const placedNote =
    isEdit && placedOn.length
      ? `Deployed on ${placedOn
          .map((id) => gatewayLabel(placement.byId.get(id), id))
          .join(", ")}. Move or undeploy it from the model's page.`
      : undefined;

  return (
    <PageLayout
      title={isEdit ? "Edit model" : "Add model"}
      avatar={null}
      backHref={returnTo}
      backLabel={isEdit ? "Back to model" : "Back to models"}
      description={
        isEdit && model
          ? `${model.spec.displayName} · ${model.metadata.name}. Changes that break agents using ` +
            "this model ask you first."
          : undefined
      }
    >
      <form onSubmit={handleSubmit} noValidate>
        <Stack spacing={3}>
          {submitRefusal && (
            <RefusalAlert
              title={refusalTitle(submitRefusal.code, isEdit ? "Couldn't save the model" : "Couldn't create the model")}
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
                  helperText={
                    errors.identifier ??
                    (isEdit ? "Can't be changed." : "Can't be changed later.")
                  }
                  disabled={isPending || isEdit}
                />
              </Grid>
              <FormGridSpacer />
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
            <RoutingSection
              targets={values.targets}
              router={values.router}
              weights={values.weights}
              suspendDuration={values.suspendDuration}
              errors={errors}
              disabled={isPending}
              onRouterChange={(router) => setField("router", router)}
              onWeightChange={(key, weight) =>
                setField("weights", { ...values.weights, [key]: weight })
              }
              onSuspendDurationChange={(value) => setField("suspendDuration", value)}
            />
          )}

          <EndpointsSection
            endpoints={endpoints}
            isLoading={endpointsLoading}
            selected={values.endpoints}
            error={errors.endpoints}
            disabled={isPending}
            onChange={(selected) => setField("endpoints", selected)}
          />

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
            onAdd={(p) => setField("policies", upsertSelection(values.policies, p))}
            onEdit={(p) => setField("policies", upsertSelection(values.policies, p))}
            onRemove={(name, version) =>
              setField("policies", removeSelection(values.policies, name, version))
            }
            onReorder={(next) => setField("policies", next)}
          />

          <PolicyListSection
            title="Fault policies (optional)"
            description=""
            collapsible
            addButtonLabel="Add fault policy"
            drawerAddTitle="Add fault policy"
            drawerEditTitle="Edit fault policy"
            policyNoun="fault policy"
            policies={values.faultPolicies}
            onAdd={(p) => setField("faultPolicies", upsertSelection(values.faultPolicies, p))}
            onEdit={(p) => setField("faultPolicies", upsertSelection(values.faultPolicies, p))}
            onRemove={(name, version) =>
              setField("faultPolicies", removeSelection(values.faultPolicies, name, version))
            }
          />

          {canDeploy && (
            <DeploySection
              orgId={orgId}
              label={isEdit ? "Deploy after saving" : "Deploy after creating"}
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
              placedNote={placedNote}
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
              disabled={isPending || !hasRequiredModelFields(values, { isEdit })}
            >
              {isPending
                ? isEdit
                  ? "Saving..."
                  : "Creating..."
                : isEdit
                  ? "Save changes"
                  : "Create model"}
            </Button>
          </Box>
        </Stack>
      </form>

      <AffectedAgentsDialog
        open={Boolean(affected)}
        bindings={affected ?? []}
        intro={`Their model configurations use ${model?.spec.modelName ?? "this model"}. Saving changes what they call:`}
        outro={
          "Their operators must update these agents, or their calls fail after the change. To " +
          "rename without breaking agents, add a new model, switch the configurations to it, " +
          "then delete this one."
        }
        describe={describeBinding}
        isPending={isPending}
        onCancel={() => setAffected(undefined)}
        onConfirm={() => void save(true)}
      />
    </PageLayout>
  );
}
