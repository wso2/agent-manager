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

import type { PageMetadata } from '@agent-management-platform/types';
import { Box } from '@wso2/oxygen-ui-icons-react';
import { ProjectListing } from './ProjectListing/ProjectListing';
import { AgentListing } from './AgentListing/AgentListing';
import { AgentList } from './AgentListing/AgentList';
import { AgentProjectPicker } from './AgentListing/AgentProjectPicker';

export const metaData: PageMetadata = {
  title: 'Resource Listing',
  description: 'Organization and project level resource listings',
  icon: Box,
  path: '/listing',
  component: ProjectListing,
  levels: {
    organization: ProjectListing,
    project: AgentListing,
  },
};

export { ProjectListing, AgentListing, AgentList, AgentProjectPicker };

export default ProjectListing;
