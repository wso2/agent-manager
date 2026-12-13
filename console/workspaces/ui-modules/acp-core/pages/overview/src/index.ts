/**
 * Copyright (c) (2025-2026), Choreo Labs LLC. (https://choreolabs.com).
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

import { OverviewComponent } from './Overview.Component';
import { ProjectOverview } from './ProjectOverview/ProjectOverview';
import { OrganizationOverview } from './OrganizationOverview/OrganizationOverview';
import { Home as HomePage } from './Home/Home';
import { EditProject } from './EditProject/EditProject';
import { EditAgent } from './AgentOverview/EditAgent';
import { ComingSoonPage, comingSoon } from '@agent-management-platform/views';
import type { PageMetadata } from '@agent-management-platform/types';
import { Home } from '@wso2/oxygen-ui-icons-react';

export const metaData: PageMetadata = {
  title: 'Overview',
  description: 'A page component for Overview',
  icon: Home,
  path: '/overview',
  component: OverviewComponent,
  levels: {
    component: OverviewComponent,
    project: ProjectOverview,
    organization: OrganizationOverview,
  },
};

export {
  HomePage,
  OverviewComponent,
  ProjectOverview,
  OrganizationOverview,
  EditProject,
  EditAgent,
  ComingSoonPage,
  comingSoon,
};

export default OverviewComponent;
