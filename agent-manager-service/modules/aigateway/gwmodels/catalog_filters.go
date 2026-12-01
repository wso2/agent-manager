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

package gwmodels

import (
	"fmt"
)

// CatalogListFilters contains filter criteria for catalog queries
type CatalogListFilters struct {
	// OrganizationName is the organization identifier (required)
	OrganizationName string

	// Kind filters by catalog resource type (optional)
	// Valid values: "LlmProvider", "agent", "mcp"
	Kind string

	// Name filters by provider/agent name (optional)
	// Supports partial matching
	Name string

	// EnvironmentUUID filters LLM providers by deployment environment (optional)
	// Only applies when Kind == "LlmProvider"
	EnvironmentUUID string

	// GatewayHosting narrows the environment filter to gateways with this hosting (optional)
	GatewayHosting string

	// Pagination
	Limit  int
	Offset int
}

// Validate validates the filter parameters
func (f *CatalogListFilters) Validate() error {
	if f.OrganizationName == "" {
		return fmt.Errorf("organization name is required")
	}

	if f.Limit < 0 {
		return fmt.Errorf("limit must be non-negative")
	}

	if f.Offset < 0 {
		return fmt.Errorf("offset must be non-negative")
	}

	// Validate name length to prevent DoS attacks via excessive pattern matching
	if len(f.Name) > 255 {
		return fmt.Errorf("name filter exceeds maximum length of 255 characters")
	}

	// Validate kind if provided
	if f.Kind != "" {
		validKinds := map[string]bool{
			CatalogKindLLMProvider: true,
			CatalogKindAgent:       true,
			CatalogKindMCP:         true,
			CatalogKindMCPProxy:    true,
			CatalogKindMCPMapping:  true,
		}
		if !validKinds[f.Kind] {
			return fmt.Errorf("invalid kind: %s", f.Kind)
		}
	}

	if f.GatewayHosting != "" && f.GatewayHosting != GatewayHostingManaged && f.GatewayHosting != GatewayHostingSelfHosted {
		return fmt.Errorf("invalid gateway hosting: %s", f.GatewayHosting)
	}

	return nil
}

// HasEnvironmentFilter returns true if environment filtering is requested
func (f *CatalogListFilters) HasEnvironmentFilter() bool {
	return f.EnvironmentUUID != ""
}

// HasNameFilter returns true if name filtering is requested
func (f *CatalogListFilters) HasNameFilter() bool {
	return f.Name != ""
}
