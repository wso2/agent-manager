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
  ThunderIDProvider,
  useThunderID,
} from "@thunderid/react";
import { useEffect, useState } from "react";
import { globalConfig } from "@agent-management-platform/types";
import type { AuthProviderProps } from "../types";
import {
  clearBrowserSignInSession,
  resolveAuthConfig,
  setBackendAccessTokenProvider,
} from "./backendSession";
import { dropStaleRefreshTimer } from "./browserSession";

const BackendAccessToken = () => {
  const { getAccessToken } = useThunderID();
  useEffect(() => {
    setBackendAccessTokenProvider(getAccessToken);
    return () => setBackendAccessTokenProvider(undefined);
  }, [getAccessToken]);
  return null;
};


export const AuthProvider = ({ children }: AuthProviderProps) => {
  const [authConfig] = useState(() => {
    const resolved = resolveAuthConfig(globalConfig.authConfig);
    if (resolved.endpoints?.backend) clearBrowserSignInSession(resolved.clientId);
    // Before the SDK starts, or it clears a timer of this page by a stale id.
    else dropStaleRefreshTimer(resolved.clientId);
    return resolved;
  });

  return (
    <ThunderIDProvider {...authConfig}>
      {authConfig.endpoints?.backend && <BackendAccessToken />}
      {children}
    </ThunderIDProvider>
  );
};
