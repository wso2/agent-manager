/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License. You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied. See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import {
  hasSameOrigin,
  validateEndpointUrl,
} from "@agent-management-platform/shared-component";

export const MASKED_CREDENTIAL_VALUE = "••••••••••••";

export function hasUpstreamOriginChanged(params: {
  savedUrl: string;
  currentUrl: string;
  hasStoredCredential: boolean;
  isEditable: boolean;
}): boolean {
  return (
    params.isEditable &&
    params.hasStoredCredential &&
    validateEndpointUrl(params.currentUrl) === null &&
    !hasSameOrigin(params.savedUrl, params.currentUrl)
  );
}

export function nextCredentialStateForUrlChange(params: {
  savedUrl: string;
  nextUrl: string;
  hasStoredCredential: boolean;
  isEditable: boolean;
  isCredentialMasked: boolean;
  isCredentialEdited: boolean;
  credentialValue: string;
}): {
  credentialValue: string;
  isCredentialMasked: boolean;
  expandAdvanced: boolean;
} | null {
  if (
    !params.isEditable ||
    !params.hasStoredCredential ||
    validateEndpointUrl(params.nextUrl) !== null
  ) {
    return null;
  }
  if (!hasSameOrigin(params.savedUrl, params.nextUrl)) {
    if (
      !params.isCredentialEdited &&
      (params.isCredentialMasked || params.credentialValue === "")
    ) {
      return {
        credentialValue: "",
        isCredentialMasked: false,
        expandAdvanced: true,
      };
    }
    return null;
  }
  if (
    !params.isCredentialEdited &&
    !params.isCredentialMasked &&
    params.credentialValue === ""
  ) {
    return {
      credentialValue: MASKED_CREDENTIAL_VALUE,
      isCredentialMasked: true,
      expandAdvanced: false,
    };
  }
  return null;
}

export function getOriginChangeWarningMessage(params: {
  originChanged: boolean;
  effectiveAuthHeader: string;
  hasTypedCredential: boolean;
}): string | null {
  if (!params.originChanged) return null;
  if (params.effectiveAuthHeader && !params.hasTypedCredential) {
    return "Upstream server origin changed. For security, the stored authentication token was cleared and cannot be reused on a different host. Enter a new value below or uncheck the header to remove authentication before saving.";
  }
  if (params.effectiveAuthHeader && params.hasTypedCredential) {
    return "Upstream server origin changed. Saving will replace the previous server's stored authentication token with the new value entered below.";
  }
  return "Upstream server origin changed. Saving will remove the stored authentication token.";
}

export function getUpstreamAuthValidationError(params: {
  originChanged: boolean;
  hasStoredCredential: boolean;
  authEnabled: boolean;
  effectiveAuthHeader: string;
  typedCredential: string;
  isCredentialMasked: boolean;
  isCredentialEdited: boolean;
}): string | null {
  const needsValue =
    Boolean(params.effectiveAuthHeader) &&
    !params.typedCredential &&
    (params.originChanged ||
      !params.hasStoredCredential ||
      params.isCredentialEdited);
  const needsHeader =
    !params.effectiveAuthHeader &&
    params.authEnabled &&
    Boolean(params.typedCredential) &&
    !params.isCredentialMasked;

  if (needsValue) {
    return params.originChanged
      ? "Enter a new authentication value for the new host, or uncheck the header to remove authentication."
      : "Enter an authentication value, or uncheck the header to remove authentication.";
  }
  if (needsHeader) {
    return "Enter an authentication header name.";
  }
  return null;
}
