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

import type { User, UserManager } from "oidc-client-ts";
import { createContext, useEffect, useState } from "react";
import { isLocalPath } from "../thunderid/backendSession";
import type { AuthProviderProps } from "../types";
import { createUserManager } from "./userManager";

export type OIDCState = {
  manager: UserManager;
  user: User | null;
  isLoading: boolean;
  /** The page a completed redirect sign-in asked to return to, a same-origin path. */
  returnPath?: string;
};

export const OIDCContext = createContext<OIDCState | null>(null);

const isCallback = (): boolean => {
  const params = new URLSearchParams(window.location.search);
  return params.has("code") && params.has("state");
};

const savedReturnPath = (user: User): string | undefined => {
  const returnTo = (user.state as { returnTo?: unknown } | undefined)?.returnTo;
  return isLocalPath(returnTo) ? returnTo : undefined;
};

/**
 * Signs the console in through any OpenID Connect provider. On the provider's
 * redirect back (?code=&state=) it completes the sign-in; otherwise it picks up
 * the session it kept. oidc-client-ts renews the tokens with a refresh token when
 * the provider gave one.
 */
export const AuthProvider = ({ children }: AuthProviderProps) => {
  const [manager] = useState(createUserManager);
  const [state, setState] = useState<Omit<OIDCState, "manager">>({ user: null, isLoading: true });

  useEffect(() => {
    let cancelled = false;
    const settle = (user: User | null, returnPath?: string) => {
      if (!cancelled) setState({ user, isLoading: false, returnPath });
    };
    const start = isCallback()
      ? manager.signinRedirectCallback().then((user) => settle(user, savedReturnPath(user)))
      : manager.getUser().then((user) => settle(user));
    // A failed callback or a lost session leaves the user signed out, and the
    // Login page starts sign-in again.
    start.catch(() => settle(null));

    const loaded = (user: User) => setState((current) => ({ ...current, user }));
    const unloaded = () => setState((current) => ({ ...current, user: null }));
    manager.events.addUserLoaded(loaded);
    manager.events.addUserUnloaded(unloaded);
    return () => {
      cancelled = true;
      manager.events.removeUserLoaded(loaded);
      manager.events.removeUserUnloaded(unloaded);
    };
  }, [manager]);

  return <OIDCContext.Provider value={{ manager, ...state }}>{children}</OIDCContext.Provider>;
};
