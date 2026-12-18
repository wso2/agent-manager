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
import { decodeJWT } from "../jwt";
import type { UserInfo } from "../types";

const text = (value: unknown): string | undefined => (typeof value === "string" ? value : undefined);

/**
 * What the console knows about the signed-in user. The access token's claims say
 * what the API will allow, as they do on the ThunderID path: scope, and the
 * organization (ouId, ouHandle). The person's name and email come from the ID
 * token and userinfo, which oidc-client-ts merges into the profile.
 */
export function userInfoFromUser(user: User): UserInfo {
  const claims = decodeJWT(user.access_token)?.payload ?? {};
  const { profile } = user;
  return {
    ...claims,
    sub: text(profile.sub) ?? text(claims.sub),
    displayName: text(profile.name),
    givenName: text(profile.given_name),
    familyName: text(profile.family_name),
    email: text(profile.email),
    username: text(profile.preferred_username),
  } as UserInfo;
}
