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

package gwsvc

import (
	"context"
	"sync/atomic"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/mcpprobev1"
)

// MCPProbe is the gateway's way to mcp.probe/v1, which the core provides. Activate points it at the module's
// Runtime; until then, or when the Runtime has none, Probe reports that there is no prober.
type MCPProbe struct {
	lookup atomic.Pointer[func() (mcpprobev1.Prober, bool)]
}

// NewMCPProbe returns a probe with nothing to look up yet.
func NewMCPProbe() *MCPProbe { return &MCPProbe{} }

// Use sets how the prober is looked up.
func (p *MCPProbe) Use(lookup func() (mcpprobev1.Prober, bool)) { p.lookup.Store(&lookup) }

// Probe asks the MCP server through the capability; ok is false without one.
func (p *MCPProbe) Probe(ctx context.Context, orgID, url, header, value string) (offers mcpprobev1.Offers, ok bool, err error) {
	if p == nil {
		return mcpprobev1.Offers{}, false, nil
	}
	lookup := p.lookup.Load()
	if lookup == nil {
		return mcpprobev1.Offers{}, false, nil
	}
	prober, found := (*lookup)()
	if !found {
		return mcpprobev1.Offers{}, false, nil
	}
	offers, err = prober.Probe(ctx, orgID, url, header, value)
	return offers, true, err
}
