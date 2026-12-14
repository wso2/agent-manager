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

import { Box, Button, CircularProgress } from "@wso2/oxygen-ui";
import { AlertTriangle } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useParams } from "react-router-dom";
import {
  extractServerErrorMessage,
  useGetIdentityProvider,
  useGetSettings,
} from "@agent-management-platform/api-client";
import {
  LoadErrorNotice,
  PageLayout,
  StateNotice,
  useReturnTo,
} from "@agent-management-platform/views";
import { absoluteRouteMap, IDENTITY_PROVIDER_TYPE_PROVISION } from "@agent-management-platform/types";
import { IdentityProviderForm } from "./IdentityProviderForm";

function FormLoading() {
  return (
    <Box display="flex" justifyContent="center" alignItems="center" minHeight={320}>
      <CircularProgress aria-label="Loading identity provider form" />
    </Box>
  );
}

/**
 * The add page (`identity-providers/add`) and the edit page
 * (`identity-providers/view/:identityProviderId/edit`).
 * Both return to the page that opened them, else to the list or the identity provider's page.
 */
export function IdentityProviderEditor() {
  const { orgId = "", identityProviderId } = useParams<{ orgId: string; identityProviderId: string }>();
  const isEdit = Boolean(identityProviderId);
  const listPath = generatePath(absoluteRouteMap.children.org.children.idps.path, {
    orgId,
  });
  const viewPath = identityProviderId
    ? generatePath(absoluteRouteMap.children.org.children.idps.children.view.path, {
        orgId,
        identityProviderId,
      })
    : listPath;
  const returnTo = useReturnTo(viewPath);
  const idp = useGetIdentityProvider({ orgName: orgId, identityProviderId });
  const settings = useGetSettings();

  const body = () => {
    if (idp.isLoading || settings.isLoading) return <FormLoading />;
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
    // An identity server managed identity provider's form never offers a type, so it needs no
    // settings.
    const needsSettings = !isEdit || idp.data?.type !== IDENTITY_PROVIDER_TYPE_PROVISION;
    if (!settings.data && needsSettings) {
      return (
        <StateNotice
          icon={AlertTriangle}
          tone="error"
          title="Couldn't load the identity provider types"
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
      <IdentityProviderForm
        key={idp.data?.id ?? "new"}
        orgName={orgId}
        types={settings.data?.identityProviderConfiguration ?? []}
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

export default IdentityProviderEditor;
