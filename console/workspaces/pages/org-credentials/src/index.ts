/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { KeyRound } from "@wso2/oxygen-ui-icons-react";
import type { PageMetadata } from "@agent-management-platform/types";
import { CredentialsOrganization } from "./Credentials.Organization";

export const metaData: PageMetadata = {
  title: "Credentials",
  description: "The organization's OAuth2 clients and LLM service providers' API keys",
  icon: KeyRound,
  path: "/credentials",
  component: CredentialsOrganization,
  levels: {
    organization: CredentialsOrganization,
  },
};

export { CredentialsOrganization };

export default CredentialsOrganization;
