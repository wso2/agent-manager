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

// Package mcpprobev1 is the mcp.probe/v1 capability: the core asks an MCP server what it offers, as its
// fetch-server-info route does for the console.
package mcpprobev1

import (
	"context"
	"encoding/json"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// ID is the capability. The core provides it; a module looks it up when it probes.
var ID = modkit.Cap[Prober]("mcp.probe/v1")

// Offers is what an MCP server answered: its tools/list, prompts/list and resources/list, each a JSON array (empty
// when the list is), and the MCP versions it supports. A list request that failed is nil.
type Offers struct {
	Tools, Prompts, Resources json.RawMessage
	SpecVersions              []string
}

// Prober asks MCP servers what they offer.
type Prober interface {
	// Probe calls the server at url, sending value in header when header is not empty. Like the console's probe, it
	// refuses a URL that isn't publicly reachable, bounds its calls, and refuses when too many probes are running.
	Probe(ctx context.Context, orgID, url, header, value string) (Offers, error)
}
