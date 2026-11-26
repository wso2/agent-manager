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

import { Button, Skeleton, Stack } from "@wso2/oxygen-ui";
import { AlertTriangle } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useParams } from "react-router-dom";
import {
  extractServerErrorMessage,
  useGetIdp,
  useGetSettings,
} from "@agent-management-platform/api-client";
import {
  LoadErrorNotice,
  PageLayout,
  StateNotice,
  useReturnTo,
} from "@agent-management-platform/views";
import { absoluteRouteMap, IDP_TYPE_PROVISION } from "@agent-management-platform/types";
import { IdpForm } from "./IdpForm";

function FormSkeleton() {
  return (
    <Stack spacing={2.5} sx={{ maxWidth: { xl: "66%" } }}>
      <Skeleton variant="rounded" height={40} sx={{ maxWidth: { md: "50%" } }} />
      <Skeleton variant="rounded" height={72} />
      <Skeleton variant="rounded" height={72} />
      <Skeleton variant="rounded" height={40} />
      <Skeleton variant="rounded" height={40} />
    </Stack>
  );
}

/**
 * The add page (`identity-providers/add`) and the edit page
 * (`identity-providers/view/:idpId/edit`).
 * Both return to the page that opened them, else to the list or the identity provider's page.
 */
export function IdpEditor() {
  const { orgId = "", idpId } = useParams<{ orgId: string; idpId: string }>();
  const isEdit = Boolean(idpId);
  const listPath = generatePath(absoluteRouteMap.children.org.children.idps.path, {
    orgId,
  });
  const viewPath = idpId
    ? generatePath(absoluteRouteMap.children.org.children.idps.children.view.path, {
        orgId,
        idpId,
      })
    : listPath;
  const returnTo = useReturnTo(viewPath);
  const idp = useGetIdp({ orgName: orgId, idpId });
  const settings = useGetSettings();

  const body = () => {
    if (idp.isLoading || settings.isLoading) return <FormSkeleton />;
    if (isEdit && !idp.data) {
      return (
        <LoadErrorNotice
          entityLabel="identity provider"
          error={idp.error}
          onRetry={() => void idp.refetch()}
          backHref={listPath}
          backLabel="Back to identity providers"
        />
      );
    }
    // An identity server managed provider's form never offers a type, so it needs no settings.
    const needsSettings = !isEdit || idp.data?.type !== IDP_TYPE_PROVISION;
    if (!settings.data && needsSettings) {
      return (
        <StateNotice
          icon={AlertTriangle}
          tone="error"
          title="Couldn't load the providers"
          description={
            extractServerErrorMessage(settings.error) ??
            "The form needs the identity server products the platform supports."
          }
          actions={
            <Button variant="contained" onClick={() => void settings.refetch()}>
              Try again
            </Button>
          }
        />
      );
    }
    // Keyed so moving to another identity provider without leaving the page starts a fresh form.
    return (
      <IdpForm
        key={idp.data?.id ?? "new"}
        orgName={orgId}
        providers={settings.data?.identityProviderConfiguration ?? []}
        stored={idp.data}
        returnTo={returnTo}
      />
    );
  };

  const title = isEdit ? "Edit Identity Provider" : "Add Identity Provider";

  return (
    <PageLayout
      title={title}
      disableIcon
      backHref={returnTo}
      backLabel={isEdit ? "Back to identity provider" : "Back to identity providers"}
    >
      {body()}
    </PageLayout>
  );
}

export default IdpEditor;
