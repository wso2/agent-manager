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

import { useCallback, useContext, useMemo } from "react";
import { globalConfig, withBasePath } from "@agent-management-platform/types";
import type { AuthHooks, UserInfo } from "../../types";
import { userInfoFromUser } from "../claims";
import { OIDCContext } from "../AuthProvider";

/** Set by a sign-out that only ended the console's session. */
const REAUTHENTICATE = "acp.oidc.reauthenticate";

/** The sign-out URL's parameter that carries the marker when storage refuses it. */
const REAUTHENTICATE_PARAM = "reauthenticate";

/** The marker, kept here when a sign-in that took it failed and storage refused it back. */
let markedInMemory = false;

/** Takes the sign-out marker, from this tab's storage, memory or the sign-out URL. */
const readMarker = (): boolean => {
  const inURL = new URLSearchParams(window.location.search).get(REAUTHENTICATE_PARAM) === "1";
  const inMemory = markedInMemory;
  markedInMemory = false;
  try {
    const marked = window.sessionStorage.getItem(REAUTHENTICATE) !== null;
    if (marked) window.sessionStorage.removeItem(REAUTHENTICATE);
    return marked || inMemory || inURL;
  } catch {
    return inMemory || inURL;
  }
};

/** Leaves the sign-out marker; false when storage refuses it. */
const writeMarker = (): boolean => {
  try {
    window.sessionStorage.setItem(REAUTHENTICATE, "1");
    return true;
  } catch {
    return false;
  }
};

/** The sign-out URL, carrying the marker itself when storage could not. */
const signOutURL = (stored: boolean): string => {
  const url = globalConfig.authConfig.afterSignOutUrl ?? withBasePath("/login");
  if (stored) return url;
  // In the query, before any fragment, where readMarker looks for it.
  const hashAt = url.indexOf("#");
  const [base, hash] = hashAt < 0 ? [url, ""] : [url.slice(0, hashAt), url.slice(hashAt)];
  return `${base}${base.includes("?") ? "&" : "?"}${REAUTHENTICATE_PARAM}=1${hash}`;
};

export const useAuthHooks = (): AuthHooks => {
  const context = useContext(OIDCContext);
  if (!context) throw new Error("useAuthHooks needs the OIDC AuthProvider");
  const { manager, user, isLoading, returnPath, signInError } = context;
  const { renew, fail, adopt, exclusive } = context;

  // An expired token with a refresh token is renewed; without one the session is over.
  const isAuthenticated = !!user && (!user.expired || !!user.refresh_token);
  const userInfo = useMemo(() => (user ? userInfoFromUser(user) : ({} as UserInfo)), [user]);

  const getToken = useCallback(async (): Promise<string> => {
    const current = await manager.getUser();
    if (!current) return "";
    if (!current.expired) {
      // Another tab may have renewed it: show its claims and scopes too.
      adopt(current);
      return current.access_token;
    }
    if (!current.refresh_token) return "";
    const renewed = await renew(current.access_token);
    return renewed?.access_token ?? "";
  }, [manager, renew, adopt]);

  const login = useCallback(
    (returnTo?: string) => {
      // After a sign-out the provider could not end, its session would sign
      // the user straight back in; ask it for the sign-in form instead.
      const reauthenticate = readMarker();
      const request = reauthenticate ? { state: { returnTo }, prompt: "login" } : { state: { returnTo } };
      // Discovery or the redirect can fail before the user leaves; the Login
      // page shows why, with Try again, which still needs the marker.
      manager.signinRedirect(request).catch((error: unknown) => {
        if (reauthenticate && !writeMarker()) markedInMemory = true;
        fail(error);
      });
    },
    [manager, fail],
  );

  const logout = useCallback(async () => {
    const endSession = await manager.metadataService.getEndSessionEndpoint().catch(() => undefined);
    // The stored session is removed under the renewal lock, so a renewal in
    // another tab cannot store it back afterwards. The redirect runs outside
    // it: a navigation the user stops would otherwise hold the lock.
    const idToken = await exclusive(async () => {
      const current = await manager.getUser();
      await manager.removeUser();
      return current?.id_token;
    });
    if (endSession) {
      await manager.signoutRedirect({ id_token_hint: idToken });
      return;
    }
    window.location.assign(signOutURL(writeMarker()));
  }, [manager, exclusive]);

  const trySignInSilently = useCallback(async (): Promise<unknown> => {
    if (!user?.refresh_token) return false;
    return renew(user.access_token);
  }, [renew, user]);

  return {
    isAuthenticated,
    userInfo,
    isLoadingUserInfo: isLoading,
    isLoadingIsAuthenticated: isLoading,
    // The claims are decoded from the token as soon as the user is known.
    isLoadingAccessToken: isLoading,
    getToken,
    login,
    logout,
    trySignInSilently,
    returnPath,
    signInError,
  };
};
