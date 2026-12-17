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

import { TracesComponent } from './Traces.Component';
import type { PageMetadata } from '@agent-management-platform/types';
import { Workflow } from '@wso2/oxygen-ui-icons-react';

export const metaData: PageMetadata = {
  title: 'Traces',
  description: 'A page component for Traces',
  icon: Workflow,
  path: '/traces',
  component: TracesComponent,
  levels: {
    component: TracesComponent,
  },
};

export { 
  TracesComponent,
};

export default TracesComponent;
export { EnvObservabilitySection } from './overview/EnvObservabilitySection';
export { SetupAgentStepsPanel } from './setupAgent/SetupAgentStepsPanel';
export { ObservabilityPlane } from './ObservabilityPlane/ObservabilityPlane';
export { ConfigureInstrumentationButton } from './overview/ConfigureInstrumentationButton';
