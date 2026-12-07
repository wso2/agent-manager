// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package models

// Annotation keys on an LLM proxy's gateway deployment. The gateway reads each into the request's shared context
// (project, agent, environment), where budgets, cost and analytics can use them.
const (
	AnnotationProjectID     = "gateway.api-platform.wso2.com/project-id"
	AnnotationAgentID       = "gateway.api-platform.choreolabs.com/agent-id"
	AnnotationEnvironmentID = "gateway.api-platform.choreolabs.com/environment-id"
)
