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

import React, { useCallback, useMemo, useState } from "react";
import { getErrorMessage } from "@agent-management-platform/shared-component";
import { Alert, Skeleton, Stack } from "@wso2/oxygen-ui";
import { PageLayout } from "@agent-management-platform/views";
import { generatePath, Navigate, useNavigate, useParams } from "react-router-dom";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import {
  absoluteRouteMap,
  type MonitorResponse,
  type UpdateMonitorRequest,
} from "@agent-management-platform/types";
import {
  useGetMonitor,
  useUpdateMonitor,
} from "@agent-management-platform/api-client";
import { MonitorFormWizard } from "./subComponents/MonitorFormWizard";
import type { CreateMonitorFormValues } from "./form/schema";
import {
  evaluatorsWithRules,
  sameChannels,
  splitAlertRules,
} from "./utils/monitorFormUtils";

/** The edit form's values of a saved monitor. */
function formValuesOf(monitorData: MonitorResponse): CreateMonitorFormValues {
  const toDate = (value?: string) => (value ? new Date(value) : null);
  const samplingRatePercent =
    monitorData.samplingRate !== undefined
      ? Math.min(100, Math.max(0, Math.round(monitorData.samplingRate * 100)))
      : undefined;
  const { evaluators, alertBelow } = splitAlertRules(monitorData.evaluators);

  return {
    displayName: monitorData.displayName ?? "",
    name: monitorData.name,
    description: monitorData.description ?? "",
    type: monitorData.type,
    traceStart: toDate(monitorData.traceStart),
    traceEnd: toDate(monitorData.traceEnd),
    intervalMinutes: monitorData.intervalMinutes ?? undefined,
    samplingRate: samplingRatePercent,
    evaluators,
    alertChannels: monitorData.alertChannels ?? [],
    alertBelow,
  };
}

export const EditMonitorComponent: React.FC = () => {
  const { orgId, projectId, agentId, envId, monitorId } = useParams<{
    agentId: string;
    orgId: string;
    projectId: string;
    envId: string;
    monitorId: string;
  }>();
  const navigate = useNavigate();
  const { canWrite } = useResourceAccess("monitor");

  const {
    data: monitorData,
    isLoading,
    error: fetchError,
  } = useGetMonitor({
    monitorName: monitorId ?? "",
    orgName: orgId ?? "",
    projName: projectId ?? "",
    agentName: agentId ?? "",
  });

  const {
    mutate: updateMonitor,
    isPending: isUpdating,
    error: updateError,
  } = useUpdateMonitor({
    monitorName: monitorId ?? "",
    orgName: orgId ?? "",
    projName: projectId ?? "",
    agentName: agentId ?? "",
  });

  const missingParamsMessage = useMemo(() => {
    if (!orgId) return "Organization is required to edit a monitor.";
    if (!projectId) return "Project context is required.";
    if (!agentId) return "Select an agent before editing a monitor.";
    if (!monitorId) return "Monitor identifier is missing.";
    return null;
  }, [agentId, monitorId, orgId, projectId]);

  const backHref = useMemo(() => {
    if (!orgId || !projectId || !agentId || !envId) {
      return "#";
    }
    return generatePath(
      absoluteRouteMap.children.org.children.projects.children.agents.children
        .environment.children.evaluation.children.monitor.path,
      { orgId, projectId, agentId, envId },
    );
  }, [agentId, orgId, projectId, envId]);

  // Built once per monitor, so a refetch, as when a run ends, keeps unsaved edits.
  const [initial, setInitial] = useState<{
    id: string;
    values: CreateMonitorFormValues;
  } | null>(null);
  if (monitorData && (!initial || monitorData.id !== initial.id)) {
    setInitial({ id: monitorData.id, values: formValuesOf(monitorData) });
  }
  const initialValues = initial?.values ?? null;

  const handleUpdateMonitor = useCallback(
    (
      values: CreateMonitorFormValues,
      allowNavigation: (action: () => void) => void,
    ) => {
      if (!orgId || !projectId || !agentId || !monitorId) {
        return;
      }

      const payload: UpdateMonitorRequest = {
        displayName: values.displayName.trim(),
        description: values.description?.trim() ?? "",
        // Each evaluator carries its rule; the whole list replaces the saved one.
        evaluators: evaluatorsWithRules(values),
        intervalMinutes: values.intervalMinutes ?? undefined,
        traceStart: values.traceStart?.toISOString(),
        traceEnd: values.traceEnd?.toISOString(),
        samplingRate:
          values.samplingRate !== undefined
            ? values.samplingRate / 100
            : undefined,
        // Sent only when changed, so an unrelated save isn't refused for a removed channel.
        alertChannels: sameChannels(
          values.alertChannels,
          monitorData?.alertChannels ?? [],
        )
          ? undefined
          : values.alertChannels,
      };

      updateMonitor(payload, {
        onSuccess: () => allowNavigation(() => navigate(backHref)),
      });
    },
    [
      agentId,
      backHref,
      monitorData?.alertChannels,
      monitorId,
      navigate,
      orgId,
      projectId,
      updateMonitor,
    ],
  );

  if (!canWrite) {
    return <Navigate to={backHref} replace />;
  }

  if (missingParamsMessage) {
    return (
      <PageLayout
        title="Edit Monitor"
        description="Update monitor configuration and evaluator settings."
        disableIcon
        backLabel="Back to monitors"
        backHref={backHref}
      >
        <Alert severity="error">{missingParamsMessage}</Alert>
      </PageLayout>
    );
  }

  if (isLoading) {
    return (
      <PageLayout
        title="Edit Monitor"
        description="Update monitor configuration and evaluator settings."
        disableIcon
        backLabel="Back to monitors"
        backHref={backHref}
      >
        <Stack spacing={3}>
          <Skeleton variant="rounded" height={60} />
          <Skeleton variant="rounded" height={360} />
        </Stack>
      </PageLayout>
    );
  }

  if (fetchError) {
    return (
      <PageLayout
        title="Edit Monitor"
        description="Update monitor configuration and evaluator settings."
        disableIcon
        backLabel="Back to monitors"
        backHref={backHref}
      >
        <Alert severity="error">{getErrorMessage(fetchError)}</Alert>
      </PageLayout>
    );
  }

  if (!initialValues) {
    return (
      <PageLayout
        title="Edit Monitor"
        disableIcon
        backLabel="Back to monitors"
        backHref={backHref}
      >
        <Alert severity="error">Unable to load monitor details.</Alert>
      </PageLayout>
    );
  }

  return (
    <MonitorFormWizard
      title={"Edit " + (monitorData?.displayName ?? "Monitor")}
      backHref={backHref}
      submitLabel="Save changes"
      initialValues={initialValues}
      onSubmit={handleUpdateMonitor}
      isSubmitting={isUpdating}
      serverError={updateError}
      isTypeEditable={false}
    />
  );
};

export default EditMonitorComponent;
