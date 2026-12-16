/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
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
  useGetKeyManager,
  useGetSettings,
} from "@agent-management-platform/api-client";
import {
  LoadErrorNotice,
  PageLayout,
  StateNotice,
  useReturnTo,
} from "@agent-management-platform/views";
import { absoluteRouteMap, KEY_MANAGER_TYPE_PROVISION } from "@agent-management-platform/types";
import { KeyManagerForm } from "./KeyManagerForm";

function FormLoading() {
  return (
    <Box display="flex" justifyContent="center" alignItems="center" minHeight={320}>
      <CircularProgress aria-label="Loading key manager form" />
    </Box>
  );
}

/**
 * The add page (`key-managers/add`) and the edit page
 * (`key-managers/view/:keyManagerId/edit`).
 * Both return to the page that opened them, else to the list or the key manager's page.
 */
export function KeyManagerEditor() {
  const { orgId = "", keyManagerId } = useParams<{ orgId: string; keyManagerId: string }>();
  const isEdit = Boolean(keyManagerId);
  const listPath = generatePath(absoluteRouteMap.children.org.children.keyManagers.path, {
    orgId,
  });
  const viewPath = keyManagerId
    ? generatePath(absoluteRouteMap.children.org.children.keyManagers.children.view.path, {
        orgId,
        keyManagerId,
      })
    : listPath;
  const returnTo = useReturnTo(viewPath);
  const km = useGetKeyManager({ orgName: orgId, keyManagerName: keyManagerId });
  const settings = useGetSettings({ orgName: orgId });

  const body = () => {
    if (km.isLoading || settings.isLoading) return <FormLoading />;
    if (isEdit && !km.data) {
      return (
        <LoadErrorNotice
          entityLabel="key manager"
          error={km.error}
          onRetry={() => void km.refetch()}
          backHref={listPath}
          backLabel="Back to key managers"
        />
      );
    }
    // An identity server managed key manager's form never offers a type, so it needs no
    // settings.
    const needsSettings = !isEdit || km.data?.type !== KEY_MANAGER_TYPE_PROVISION;
    if (!settings.data && needsSettings) {
      return (
        <StateNotice
          icon={AlertTriangle}
          tone="error"
          title="Couldn't load the key manager types"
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
    // Keyed so moving to another key manager without leaving the page starts a fresh form.
    return (
      <KeyManagerForm
        key={km.data?.name ?? "new"}
        orgName={orgId}
        types={settings.data?.keyManagerConfiguration ?? []}
        stored={km.data}
        returnTo={returnTo}
      />
    );
  };

  const title = isEdit ? "Edit Key Manager" : "Add Key Manager";

  return (
    <PageLayout
      title={title}
      disableIcon
      backHref={returnTo}
      backLabel={isEdit ? "Back to key manager" : "Back to key managers"}
    >
      {body()}
    </PageLayout>
  );
}

export default KeyManagerEditor;
