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

import { ErrorResponse, type User, type UserManager } from "oidc-client-ts";
import { createContext, useCallback, useEffect, useRef, useState } from "react";
import { isLocalPath } from "../thunderid/backendSession";
import type { AuthProviderProps } from "../types";
import { createUserManager } from "./userManager";

type Session = {
  user: User | null;
  /** The page a completed redirect sign-in asked to return to, a same-origin path. */
  returnPath?: string;
  /** Why the last redirect sign-in failed, or could not start. */
  signInError?: string;
};

export type OIDCState = Session & {
  manager: UserManager;
  isLoading: boolean;
  /**
   * Renews the tokens with the refresh token. staleToken is the access token
   * the caller found expiring: if another tab has replaced it meanwhile, that
   * tab's tokens are used. Callers share one renewal, in this tab and across
   * tabs, as a provider that rotates refresh tokens refuses a reused one. A
   * refusal by the provider signs the user out; a failure that may pass, such
   * as a network error, keeps the session.
   */
  renew: (staleToken?: string) => Promise<User | null>;
  /** Records why sign-in could not start. */
  fail: (error: unknown) => void;
  /** Shows a session read from storage, such as one another tab renewed. */
  adopt: (user: User) => void;
  /** Runs fn under the tabs' renewal lock, so no renewal stores tokens meanwhile. */
  exclusive: <T>(fn: () => Promise<T>) => Promise<T>;
};

export const OIDCContext = createContext<OIDCState | null>(null);

/** Drops ?code, ?state or ?error, so a reload doesn't replay them. */
const clearQuery = () => window.history.replaceState(window.history.state, "", window.location.pathname);

/** The page the sign-in state asked to return to, when it is on this site. */
const savedReturnPath = (state: unknown): string | undefined => {
  const returnTo = (state as { returnTo?: unknown } | undefined)?.returnTo;
  return isLocalPath(returnTo) ? returnTo : undefined;
};

export const messageOf = (error: unknown): string =>
  error instanceof Error && error.message ? error.message : "Sign-in could not be completed.";

/** Picks up the session: the provider's redirect back, the error it sent, or the session kept. */
function startSession(manager: UserManager): Promise<Session> {
  const params = new URLSearchParams(window.location.search);
  // The callback also reads an error the provider sent, and with it the page
  // the sign-in was returning to, so Try again goes there.
  if (params.has("state") && (params.has("code") || params.has("error"))) {
    return manager
      .signinRedirectCallback()
      .then((user) => ({ user, returnPath: savedReturnPath(user.state) }))
      .catch((error: unknown) => {
        clearQuery();
        const returnPath =
          error instanceof ErrorResponse ? savedReturnPath(error.state) : undefined;
        return { user: null, returnPath, signInError: messageOf(error) };
      });
  }
  if (params.has("error")) {
    clearQuery();
    const signInError = params.get("error_description") || params.get("error") || undefined;
    return Promise.resolve({ user: null, signInError });
  }
  return manager
    .getUser()
    .then((user) => ({ user }))
    .catch(() => ({ user: null }));
}

/**
 * Errors with which the provider refuses the refresh token or the client for
 * good. Anything else, such as temporarily_unavailable, a server_error or a
 * network failure, may pass, so the session is kept.
 */
const REFUSALS = new Set(["invalid_grant", "invalid_client", "unauthorized_client", "login_required"]);

const isRefusal = (error: unknown): boolean =>
  error instanceof ErrorResponse && REFUSALS.has(error.error ?? "");

/**
 * Runs fn while holding the tabs' shared renewal lock. Browsers offer Web
 * Locks only to secure contexts (HTTPS or localhost); a console served over
 * plain HTTP on another address runs fn unlocked, where renew only guards
 * against signing out a session another tab renewed, and two tabs renewing at
 * once can still collide.
 */
function acrossTabs<T>(fn: () => Promise<T>): Promise<T> {
  const locks = (navigator as Navigator & { locks?: LockManager }).locks;
  return locks ? (locks.request("acp-oidc-renew", fn) as Promise<T>) : fn();
}

/**
 * Signs the console in through any OpenID Connect provider. On the provider's
 * redirect back it completes the sign-in, or keeps the error it sent;
 * otherwise it picks up the session it kept. It renews the tokens with a
 * refresh token when the provider gave one, and signs the user out when the
 * tokens expire without one.
 */
export const AuthProvider = ({ children }: AuthProviderProps) => {
  const [manager] = useState(createUserManager);
  const [state, setState] = useState<Session & { isLoading: boolean }>({
    user: null,
    isLoading: true,
  });
  // A code can be redeemed once: StrictMode runs the effect twice, so both
  // runs share this start.
  const started = useRef<Promise<Session> | null>(null);
  const renewing = useRef<Promise<User | null> | null>(null);

  const adopt = useCallback((user: User) => {
    setState((current) =>
      current.user?.access_token === user.access_token ? current : { ...current, user },
    );
  }, []);

  const renew = useCallback(
    (staleToken?: string): Promise<User | null> => {
      // The access token this renewal set out to replace.
      let replacing = staleToken;
      // The renewal and the decision to sign out after a refusal happen
      // under one lock, so no tab stores new tokens in between.
      renewing.current ??= acrossTabs(async () => {
        const stored = await manager.getUser();
        if (stored && !stored.expired && stored.access_token !== staleToken) {
          adopt(stored);
          return stored;
        }
        // Without a refresh token signinSilent would load the provider's page
        // in a hidden frame; another tab may have signed out meanwhile.
        if (!stored?.refresh_token) return null;
        replacing = stored?.access_token ?? staleToken;
        try {
          return await manager.signinSilent();
        } catch (error: unknown) {
          if (!isRefusal(error)) return null;
          // A refusal of the old refresh token mustn't sign out tokens another
          // tab has stored meanwhile (possible only without the shared lock).
          const current = await manager.getUser();
          if (!current || current.access_token === replacing) await manager.removeUser();
          return null;
        }
      })
        .catch(() => null)
        .finally(() => {
          renewing.current = null;
        });
      return renewing.current;
    },
    [manager, adopt],
  );

  const fail = useCallback((error: unknown) => {
    setState((current) => ({ ...current, isLoading: false, signInError: messageOf(error) }));
  }, []);

  useEffect(() => {
    let cancelled = false;
    started.current ??= startSession(manager);
    void started.current.then((session) => {
      if (!cancelled) setState({ ...session, isLoading: false });
    });

    const loaded = (user: User) => setState((current) => ({ ...current, user }));
    const unloaded = () => setState((current) => ({ ...current, user: null }));
    const expiring = () => {
      void manager.getUser().then((user) => {
        if (user?.refresh_token) void renew(user.access_token);
      });
    };
    // Without a refresh token the session is over: signing out sends the user
    // to sign in again, instead of leaving pages whose calls all fail. The
    // timer may be an old session's, so a session still valid is kept.
    const expired = () => {
      void manager.getUser().then((user) => {
        if (user && !user.expired) adopt(user);
        else if (!user?.refresh_token) void manager.removeUser();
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
  }, [manager, renew, adopt]);

  return (
    <OIDCContext.Provider value={{ manager, renew, fail, adopt, exclusive: acrossTabs, ...state }}>
      {children}
    </OIDCContext.Provider>
  );
};
