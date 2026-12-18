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

import { WebStorageStateStore } from "oidc-client-ts";
import { describe, expect, it } from "vitest";
import { userManagerSettings } from "./userManager";

const config = {
  authConfig: {
    baseUrl: "http://oidc.acp.localhost:8090/acp",
    clientId: "acp-console-client",
    scopes: ["openid", "profile", "acp:project:read"],
    afterSignInUrl: "http://localhost:9000/login",
    afterSignOutUrl: "http://localhost:9000/login",
  },
  authExtraParams: "",
};

describe("userManagerSettings", () => {
  it("signs in with the authorization code flow against the configured issuer", () => {
    const settings = userManagerSettings(config);

    expect(settings).toMatchObject({
      authority: "http://oidc.acp.localhost:8090/acp",
      client_id: "acp-console-client",
      redirect_uri: "http://localhost:9000/login",
      post_logout_redirect_uri: "http://localhost:9000/login",
      scope: "openid profile acp:project:read",
      response_type: "code",
      loadUserInfo: true,
      automaticSilentRenew: false,
    });
    expect(settings.userStore).toBeInstanceOf(WebStorageStateStore);
    expect(settings.extraQueryParams).toBeUndefined();
  });

  it("adds the extra authorize parameters", () => {
    const settings = userManagerSettings({ ...config, authExtraParams: "audience=acp&x=1" });

    expect(settings.extraQueryParams).toEqual({ audience: "acp", x: "1" });
  });
});
