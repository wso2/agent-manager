/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

import { type AuthMode, globalConfig } from '@agent-management-platform/types';

import { AuthProvider as FileAuthProvider } from './file/FileAuthContext';
import { useAuthHooks as useFileAuthHooks } from './file/hooks/authHooks';
import { AuthProvider as NoAuthAuthProvider } from './no-auth/AuthProvider';
import { useAuthHooks as useNoAuthHooks } from './no-auth/hooks/authHooks';
import { AuthProvider as OIDCAuthProvider, useAuthHooks as useOIDCAuthHooks } from './oidc';
import { AuthProvider as ThunderIDAuthProvider } from './thunderid/AuthProvider';
import { useAuthHooks as useThunderIDAuthHooks } from './thunderid/hooks/authHooks';

/**
 * The provider this console signs in with.
 *
 * With nothing configured this falls back to 'thunder', matching the service,
 * which falls back to 'idp' (config_loader.go). The two have to agree: a
 * console on 'file' against a service on 'idp' renders a credential form whose
 * POST answers 404, and nothing in that error names the mismatch.
 *
 * 'thunder' is the fallback rather than 'file' because it is the inert choice
 * — it asks nothing of the host, where file mode refuses to start without a
 * user file. The shipped stack does not rely on this: compose sets AUTH_MODE
 * explicitly on both services, so the product still signs in from a file.
 *
 * `disableAuth` is still honoured when authMode is unset, so a deployment that
 * predates the mode setting keeps the behaviour it had. New deployments should
 * set authMode, which names what it selects rather than what it switches off.
 */
export const authMode: AuthMode = (() => {
  const configured = globalConfig?.authMode;
  // The compose stack gives both services one AUTH_MODE, and the API spells
  // the identity-provider mode "idp". Accepting it here keeps that single
  // value correct for both; without it, AUTH_MODE=idp matched nothing, fell
  // through to the default, and left the console asking for credentials the
  // API would not accept.
  if (configured === 'idp') {
    return globalConfig?.authProvider === 'oidc' ? 'oidc' : 'thunder';
  }
  if (configured === 'file' || configured === 'none' || configured === 'thunder' || configured === 'oidc') {
    return configured;
  }
  return globalConfig?.disableAuth ? 'none' : 'thunder';
})();

/** True when sign-in is a credential form this console renders itself. */
export const isFileAuthMode = authMode === 'file';

/**
 * True when ThunderID's admin API is there: idp sign-in through a ThunderID,
 * which holds users, groups, roles, profiles and agent identities. Another
 * OpenID Connect provider ('oidc') signs users in but has none of these.
 */
export const hasIdentityAdmin = authMode === 'thunder';

const providers = {
  file: FileAuthProvider,
  none: NoAuthAuthProvider,
  oidc: OIDCAuthProvider,
  thunder: ThunderIDAuthProvider,
} as const;

const hooks = {
  file: useFileAuthHooks,
  none: useNoAuthHooks,
  oidc: useOIDCAuthHooks,
  thunder: useThunderIDAuthHooks,
} as const;

export const AuthProvider = providers[authMode];
export const useAuthHooks = hooks[authMode];

export { LoginForm } from './file/LoginForm/LoginForm';

export {
  backendEndpoints,
  backendFetch,
  fetchWithBackendToken,
  isBackendAuthConfig,
  resolveAuthConfig,
} from './thunderid/backendSession';
