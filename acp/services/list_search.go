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

package services

import (
	"strings"

	"github.com/wso2/agent-manager/acp/models"
)

// searchTerm is a list's search text as it is matched: trimmed and lower case.
// Empty means no search.
func searchTerm(search string) string {
	return strings.ToLower(strings.TrimSpace(search))
}

// containsTerm reports whether any field contains term, ignoring case. term is
// already lower case (searchTerm).
func containsTerm(term string, fields ...string) bool {
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), term) {
			return true
		}
	}
	return false
}

// filterBySearch keeps the items match accepts; with no search it returns items as they are.
func filterBySearch[T any](items []T, search string, match func(term string, item T) bool) []T {
	term := searchTerm(search)
	if term == "" {
		return items
	}
	kept := make([]T, 0, len(items))
	for _, item := range items {
		if match(term, item) {
			kept = append(kept, item)
		}
	}
	return kept
}

// projectMatches matches a project by its name or display name.
func projectMatches(term string, p *models.ProjectResponse) bool {
	return containsTerm(term, p.Name, p.DisplayName)
}

// agentMatches matches an agent by its name, display name or a label written key:value.
func agentMatches(term string, a *models.AgentResponse) bool {
	if containsTerm(term, a.Name, a.DisplayName) {
		return true
	}
	for k, v := range a.Labels {
		if containsTerm(term, k+":"+v) {
			return true
		}
	}
	return false
}
