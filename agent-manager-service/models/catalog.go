// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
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

// CatalogAgent is an agent as the catalog shows it: the agent, its project's
// display name and who created it.
type CatalogAgent struct {
	Agent              *AgentResponse
	ProjectDisplayName string
	// CreatedBy is nil when the agent row names no creator. Display is empty
	// when the creator could not be resolved to a user.
	CreatedBy *AgentCreatedBy
}
