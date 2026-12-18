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

import type { User } from "oidc-client-ts";
import { describe, expect, it } from "vitest";
import { userInfoFromUser } from "./claims";

const b64 = (value: unknown) => Buffer.from(JSON.stringify(value)).toString("base64url");
const jwt = (payload: Record<string, unknown>) => `${b64({ alg: "RS256" })}.${b64(payload)}.sig`;

const user = (accessToken: string, profile: Record<string, unknown>) =>
  ({ access_token: accessToken, profile }) as unknown as User;

describe("userInfoFromUser", () => {
  it("takes the organization and scopes from the access token, and the person from the ID token", () => {
    const info = userInfoFromUser(
      user(jwt({ scope: "openid amp:project:read", ouId: "7b0d5c2e-3f41-4e8a-9c6d-2a1b8e4f5d10", ouHandle: "default" }), {
        sub: "admin",
        name: "Admin User",
        given_name: "Admin",
        family_name: "User",
        email: "admin@example.com",
        preferred_username: "admin",
      }),
    );

    expect(info).toMatchObject({
      scope: "openid amp:project:read",
      ouId: "7b0d5c2e-3f41-4e8a-9c6d-2a1b8e4f5d10",
      ouHandle: "default",
      sub: "admin",
      displayName: "Admin User",
      givenName: "Admin",
      familyName: "User",
      email: "admin@example.com",
      username: "admin",
    });
  });

  it("gives no scope or organization for an access token that is not a JWT", () => {
    const info = userInfoFromUser(user("opaque-token", { sub: "admin" }));

    expect(info.scope).toBeUndefined();
    expect(info.ouHandle).toBeUndefined();
    expect(info.sub).toBe("admin");
  });
});
