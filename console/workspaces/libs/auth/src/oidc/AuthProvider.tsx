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
import { createContext, useCallback, useEffect, useRef, useState } from "react";
import { isLocalPath } from "../thunderid/backendSession";
import type { AuthProviderProps } from "../types";
import { createUserManager } from "./userManager";

export type OIDCState = {
  manager: UserManager;
  user: User | null;
  isLoading: boolean;
  /** The page a completed redirect sign-in asked to return to, a same-origin path. */
  returnPath?: string;
  /** Why the last redirect sign-in failed. */
  signInError?: string;
  /**
   * Renews the tokens with the refresh token. Callers that find the token
   * expired together share one renewal, as a provider that rotates refresh
   * tokens refuses a reused one. A failed renewal signs the user out.
   */
  renew: () => Promise<User | null>;
};

export const OIDCContext = createContext<OIDCState | null>(null);

/** Drops ?code, ?state or ?error, so a reload doesn't replay them. */
const clearQuery = () => window.history.replaceState(null, "", window.location.pathname);

const savedReturnPath = (user: User): string | undefined => {
  const returnTo = (user.state as { returnTo?: unknown } | undefined)?.returnTo;
  return isLocalPath(returnTo) ? returnTo : undefined;
};

const messageOf = (error: unknown): string =>
  error instanceof Error && error.message ? error.message : "Sign-in could not be completed.";

/**
 * Signs the console in through any OpenID Connect provider. On the provider's
 * redirect back it completes the sign-in, or keeps the error it sent;
 * otherwise it picks up the session it kept. It renews the tokens with a
 * refresh token when the provider gave one, and signs the user out when the
 * tokens expire without one.
 */
export const AuthProvider = ({ children }: AuthProviderProps) => {
  const [manager] = useState(createUserManager);
  const [state, setState] = useState<Omit<OIDCState, "manager" | "renew">>({
    user: null,
    isLoading: true,
  });
  const renewing = useRef<Promise<User | null> | null>(null);

  const renew = useCallback((): Promise<User | null> => {
    renewing.current ??= manager
      .signinSilent()
      .catch(async () => {
        await manager.removeUser();
        return null;
      })
      .finally(() => {
        renewing.current = null;
      });
    return renewing.current;
  }, [manager]);

  useEffect(() => {
    let cancelled = false;
    const settle = (next: Omit<OIDCState, "manager" | "renew" | "isLoading">) => {
      if (!cancelled) setState({ ...next, isLoading: false });
    };
    const params = new URLSearchParams(window.location.search);
    if (params.has("error")) {
      clearQuery();
      const signInError = params.get("error_description") || params.get("error") || undefined;
      settle({ user: null, signInError });
    } else if (params.has("code") && params.has("state")) {
      manager
        .signinRedirectCallback()
        .then((user) => settle({ user, returnPath: savedReturnPath(user) }))
        .catch((error: unknown) => {
          clearQuery();
          settle({ user: null, signInError: messageOf(error) });
        });
    } else {
      manager
        .getUser()
        .then((user) => settle({ user }))
        .catch(() => settle({ user: null }));
    }

    const loaded = (user: User) => setState((current) => ({ ...current, user }));
    const unloaded = () => setState((current) => ({ ...current, user: null }));
    const expiring = () => {
      void manager.getUser().then((user) => {
        if (user?.refresh_token) void renew();
      });
    };
    // Without a refresh token the session is over: signing out sends the user
    // to sign in again, instead of leaving pages whose calls all fail.
    const expired = () => {
      void manager.getUser().then((user) => {
        if (!user?.refresh_token) void manager.removeUser();
      });
    };
    manager.events.addUserLoaded(loaded);
    manager.events.addUserUnloaded(unloaded);
    manager.events.addAccessTokenExpiring(expiring);
    manager.events.addAccessTokenExpired(expired);
    return () => {
      cancelled = true;
      manager.events.removeUserLoaded(loaded);
      manager.events.removeUserUnloaded(unloaded);
      manager.events.removeAccessTokenExpiring(expiring);
      manager.events.removeAccessTokenExpired(expired);
    };
  }, [manager, renew]);

  return (
    <OIDCContext.Provider value={{ manager, renew, ...state }}>{children}</OIDCContext.Provider>
  );
};
