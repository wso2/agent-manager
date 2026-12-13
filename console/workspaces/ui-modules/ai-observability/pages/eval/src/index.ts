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

import { EvalMonitorsComponent } from "./EvalMonitors.Component";
import { CreateMonitorComponent } from "./CreateMonitor.Component";
import { ViewMonitorComponent } from "./ViewMonitor.Component";
import { EditMonitorComponent } from "./EditMonitor.Component";
import { CompareMonitorComponent } from "./CompareMonitor.Component";
import { EvalEvaluatorsOrganization } from "./EvalEvaluators.Organization";
import { CreateEvaluatorOrganization } from "./CreateEvaluator.Organization";
import { ViewEvaluatorOrganization } from "./ViewEvaluator.Organization";
import { EditEvaluatorOrganization } from "./EditEvaluator.Organization";

import type { EvalPageMetadata } from '@agent-management-platform/types';
import { MonitorCheck, Code } from "@wso2/oxygen-ui-icons-react";

export const metaData: EvalPageMetadata = {
  pages: {
    organization: {
      evalEvaluators: {
        component: EvalEvaluatorsOrganization,
        icon: Code,
        title: "Evaluators",
        description:
          "Manage built-in and custom evaluators for agent evaluation.",
        path: "/eval/evaluators",
      },
      createEvaluator: {
        component: CreateEvaluatorOrganization,
        icon: Code,
        title: "Create Evaluator",
        description: "Wizard for creating a custom evaluator.",
        path: "/eval/evaluators/create",
      },
      viewEvaluator: {
        component: ViewEvaluatorOrganization,
        icon: Code,
        title: "View Evaluator",
        description: "Detail page for an evaluator.",
        path: "/eval/evaluators/view",
      },
      editEvaluator: {
        component: EditEvaluatorOrganization,
        icon: Code,
        title: "Edit Evaluator",
        description: "Edit an existing custom evaluator.",
      },
      evalMonitors: {
        component: EvalMonitorsComponent,
        icon: MonitorCheck,
        title: "Monitors",
        description:
          "Monitor runtime eval signals once data sources are connected.",
        path: "/eval/monitors",
      },
      createMonitor: {
        component: CreateMonitorComponent,
        icon: MonitorCheck,
        title: "Create Monitor",
        description: "Wizard for registering a new eval monitor.",
        path: "/eval/monitors/create",
      },
      viewMonitor: {
        component: ViewMonitorComponent,
        icon: MonitorCheck,
        title: "View Monitor",
        description: "Detail page for an eval monitor.",
        path: "/eval/monitors/view",
      },
      editMonitor: {
        component: EditMonitorComponent,
        icon: MonitorCheck,
        title: "Edit Monitor",
        description: "Wizard for editing an existing eval monitor.",
      },
      compareMonitor: {
        component: CompareMonitorComponent,
        icon: MonitorCheck,
        title: "Compare Monitors",
        description: "Side-by-side comparison of two eval monitors.",
      },
    },
  },
};
export {
  EvalMonitorsComponent,
  CreateMonitorComponent,
  ViewMonitorComponent,
  EditMonitorComponent,
  CompareMonitorComponent,
  EvalEvaluatorsOrganization,
  CreateEvaluatorOrganization,
  ViewEvaluatorOrganization,
  EditEvaluatorOrganization,
};

export default EvalMonitorsComponent;
export { EnvMonitorsSection } from './overview/EnvMonitorsSection';
