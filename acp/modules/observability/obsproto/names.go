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

package obsproto

// NamesLookup is the body of a names.lookup: an organization's project and
// agent, by name. ID is the lookup's, which its answer names.
type NamesLookup struct {
	ID      string `json:"id"`
	OrgID   string `json:"orgId"`
	Project string `json:"project"`
	Agent   string `json:"agent"`
}

// NamesFound is the body of a names.found: the IDs the lookup with ID asked
// for, or Error.
type NamesFound struct {
	ID        string `json:"id"`
	ProjectID string `json:"projectId,omitempty"`
	AgentID   string `json:"agentId,omitempty"`
	// Error is NamesNotFound or NamesUnavailable when there are no IDs.
	Error string `json:"error,omitempty"`
}

// NamesFound errors.
const (
	// NamesNotFound is a project or agent the organization doesn't have, or
	// an organization the plane doesn't serve.
	NamesNotFound = "not_found"
	// NamesUnavailable is a lookup that failed; it may be asked again.
	NamesUnavailable = "unavailable"
)
