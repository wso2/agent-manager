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

import {
  isFileAuthMode,
  LoginForm,
  useAuthHooks,
} from "@agent-management-platform/auth";
import { withBasePath } from "@agent-management-platform/types";
import { FullPageLoader } from "@agent-management-platform/views";
import { useEffect, useMemo } from "react";
import { useLocation } from "react-router-dom";

export function Login() {
  const {
    isAuthenticated,
    login,
    userInfo,
    isLoadingUserInfo,
    isLoadingIsAuthenticated,
    returnPath,
  } = useAuthHooks();

  const { state } = useLocation();
  const from = state?.from?.pathname || "/";

  const isOAuthCallback = useMemo(
    () => new URLSearchParams(window.location.search).has("code"),
    [],
  );

  const safeRedirectPath = useMemo(() => {
    if (!from || typeof from !== "string") {
      return "/";
    }

    try {
      const resolvedUrl = new URL(from, window.location.origin);

      if (resolvedUrl.origin === window.location.origin) {
        return `${resolvedUrl.pathname}${resolvedUrl.search}${resolvedUrl.hash}`;
      }
    } catch {
      // Ignore parsing errors and fall through to the default redirect.
      console.warn("Invalid redirect URL, falling back to default:", from);
    }

    return "/";
  }, [from]);

  useEffect(() => {
    if (isLoadingIsAuthenticated || isLoadingUserInfo) {
      return;
    }

    if (isAuthenticated || userInfo?.sub) {
      // `from` is router-relative; a hard navigation bypasses the basename.
      // After a redirect sign-in the router state is gone; a client that kept
      // the page to come back to says so.
      window.location.assign(withBasePath(returnPath ?? safeRedirectPath));
      return;
    }

    // File mode has nowhere to send the user: the credential form below is the
    // sign-in surface, so calling login() would only reload the page under
    // their typing.
    if (!isOAuthCallback && !isFileAuthMode) {
      login(safeRedirectPath);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    isAuthenticated,
    isLoadingIsAuthenticated,
    isLoadingUserInfo,
    isOAuthCallback,
    returnPath,
    safeRedirectPath,
    userInfo,
    // login, comment out to avoid infinite re-render
  ]);

  // The loader stands in for a redirect that is already under way. In file
  // mode no redirect is coming, so showing one would be a lie that never ends.
  if (isFileAuthMode && !isAuthenticated) {
    return <LoginForm />;
  }

  return <FullPageLoader />;
}
