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
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/mcpprobev1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// moduleMCPProbe is mcp.probe/v1: the console's probe, with its checks and limits, for a module.
type moduleMCPProbe struct {
	probe *MCPServerProbe
}

// NewModuleMCPProbe returns the mcp.probe/v1 the core gives modules, probing through probe.
func NewModuleMCPProbe(probe *MCPServerProbe) mcpprobev1.Prober {
	return moduleMCPProbe{probe: probe}
}

func (m moduleMCPProbe) Probe(ctx context.Context, orgID, url, header, value string) (mcpprobev1.Offers, error) {
	// A module's probes share a slot count per organization, apart from the console's per-user ones.
	info, err := m.probe.Fetch(ctx, "module:"+orgID, url, header, value)
	if err != nil {
		return mcpprobev1.Offers{}, probeError(err)
	}
	out := mcpprobev1.Offers{SpecVersions: info.SupportedVersions}
	for _, l := range []struct {
		dst    *json.RawMessage
		list   []map[string]any
		listed bool
	}{
		{&out.Tools, info.Tools, info.Listed.Tools},
		{&out.Prompts, info.Prompts, info.Listed.Prompts},
		{&out.Resources, info.Resources, info.Listed.Resources},
	} {
		// A list the server didn't answer stays nil; an answered one is an array, even an empty one.
		if !l.listed {
			continue
		}
		if l.list == nil {
			l.list = []map[string]any{}
		}
		raw, err := json.Marshal(l.list)
		if err != nil {
			return mcpprobev1.Offers{}, fmt.Errorf("encode the MCP server's lists: %w", err)
		}
		*l.dst = raw
	}
	return out, nil
}

// probeError wraps a failed probe in the contract's error for it, keeping the core's error in the chain.
func probeError(err error) error {
	switch {
	case errors.Is(err, utils.ErrTooManyMCPServerProbes):
		return fmt.Errorf("%w: %w", mcpprobev1.ErrBusy, err)
	case errors.Is(err, ssrf.ErrInvalidURL):
		return fmt.Errorf("%w: %w", mcpprobev1.ErrRefused, err)
	case errors.Is(err, utils.ErrMCPServerUnauthorized):
		return fmt.Errorf("%w: %w", mcpprobev1.ErrUnauthorized, err)
	case errors.Is(err, utils.ErrMCPServerUnreachable):
		return fmt.Errorf("%w: %w", mcpprobev1.ErrUnreachable, err)
	default:
		return err
	}
}
