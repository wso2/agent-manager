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

import { UserManager, type UserManagerSettings, WebStorageStateStore } from "oidc-client-ts";
import { type AppConfig, globalConfig } from "@agent-management-platform/types";

type OIDCConfig = {
  authConfig: Pick<
    AppConfig["authConfig"],
    "baseUrl" | "clientId" | "scopes" | "afterSignInUrl" | "afterSignOutUrl"
  >;
  authExtraParams?: string;
};

/** Extra authorize parameters from query-string form, or undefined for none. */
function extraParams(value: string | undefined): Record<string, string> | undefined {
  const params = new URLSearchParams(value?.trim() ?? "");
  const entries = Array.from(params.entries());
  return entries.length > 0 ? Object.fromEntries(entries) : undefined;
}

/**
 * The OIDC client's settings: the authorization code flow with PKCE against the
 * configured issuer, whose endpoints come from its discovery document. Tokens are
 * kept in localStorage, as the ThunderID SDK keeps them, so tabs share a sign-in.
 * The library's own renewal is off: without a refresh token it renews in a hidden
 * iframe at the redirect URI, which loads the whole console. AuthProvider renews
 * with the refresh token instead, once for every caller.
 */
export function userManagerSettings(config: OIDCConfig): UserManagerSettings {
  const { authConfig } = config;
  const scopes = authConfig.scopes ?? ["openid", "profile", "email"];
  return {
    authority: authConfig.baseUrl ?? "",
    client_id: authConfig.clientId ?? "",
    redirect_uri: authConfig.afterSignInUrl ?? `${window.location.origin}/login`,
    post_logout_redirect_uri: authConfig.afterSignOutUrl ?? `${window.location.origin}/login`,
    response_type: "code",
    scope: (Array.isArray(scopes) ? scopes : [scopes]).join(" "),
    loadUserInfo: true,
    automaticSilentRenew: false,
    userStore: new WebStorageStateStore({ store: window.localStorage }),
    extraQueryParams: extraParams(config.authExtraParams),
  };
}

/** The console's one UserManager, from the runtime config. */
export function createUserManager(): UserManager {
  return new UserManager(userManagerSettings(globalConfig));
}
