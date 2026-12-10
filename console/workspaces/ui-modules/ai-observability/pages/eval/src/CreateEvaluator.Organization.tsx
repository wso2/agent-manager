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

import React, { useCallback } from "react";
import { generatePath, Navigate, useNavigate, useParams } from "react-router-dom";
import {
  useFeatureAccess,
  useResourceAccess,
} from "@agent-management-platform/feature-management";
import {
  absoluteRouteMap,
  type CreateCustomEvaluatorRequest,
} from "@agent-management-platform/types";
import { useCreateCustomEvaluator } from "@agent-management-platform/api-client";
import { PageLayout } from "@agent-management-platform/views";
import {
  EvaluatorForm,
  type EvaluatorFormValues,
} from "./subComponents/EvaluatorForm";
import { SectionErrorBoundary } from "./subComponents/SectionErrorBoundary";

export const CreateEvaluatorOrganization: React.FC = () => {
  const { orgId } = useParams<{
    orgId: string;
  }>();
  const navigate = useNavigate();
  const { canWrite } = useResourceAccess("evaluator");
  const canWriteCode = useFeatureAccess("evaluator_write_code");

  const {
    mutate: createEvaluator,
    isPending,
    error,
  } = useCreateCustomEvaluator({
    orgName: orgId!,
  });

  const evaluatorsRouteMap = absoluteRouteMap.children.org.children.evaluators;

  const backHref = generatePath(evaluatorsRouteMap.path, { orgId });

  const handleSubmit = useCallback(
    (
      values: EvaluatorFormValues,
      allowNavigation: (action: () => void) => void,
    ) => {
      const body: CreateCustomEvaluatorRequest = {
        displayName: values.displayName,
        description: values.description,
        type: values.type,
        level: values.level,
        source: values.source,
        tags: values.tags,
        configSchema: values.configSchema,
      };
      createEvaluator(body, {
        onSuccess: () => {
          allowNavigation(() => navigate(backHref));
        },
      });
    },
    [createEvaluator, navigate, backHref],
  );

  if (!canWrite) {
    return <Navigate to={backHref} replace />;
  }

  return (
    <PageLayout
      title="Create Evaluator"
      backLabel="Back to evaluators"
      backHref={backHref}
      disableIcon
    >
      <SectionErrorBoundary fallbackMessage="The evaluator form failed to render. Click Retry to try again.">
        <EvaluatorForm
          onSubmit={handleSubmit}
          isSubmitting={isPending}
          serverError={error}
          submitLabel="Create evaluator"
          allowCode={canWriteCode}
        />
      </SectionErrorBoundary>
    </PageLayout>
  );
};
