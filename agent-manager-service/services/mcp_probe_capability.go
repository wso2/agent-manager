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

// ModuleMCPProber is mcp-probe/v1 over the core's MCP server probe: a module reads a URL with the same address
// checks and per-caller limit as the MCP server routes.
type ModuleMCPProber struct {
	probe *MCPServerProbe
}

// NewModuleMCPProber returns the capability over probe.
func NewModuleMCPProber(probe *MCPServerProbe) *ModuleMCPProber {
	return &ModuleMCPProber{probe: probe}
}

var _ mcpprobev1.Prober = (*ModuleMCPProber)(nil)

// Probe reads the MCP server at req.URL.
func (p *ModuleMCPProber) Probe(ctx context.Context, req mcpprobev1.Request) (mcpprobev1.Info, error) {
	info, err := p.probe.Fetch(ctx, req.Caller, req.URL, req.HeaderName, req.HeaderValue)
	switch {
	case errors.Is(err, utils.ErrTooManyMCPServerProbes):
		return mcpprobev1.Info{}, fmt.Errorf("%w: %w", mcpprobev1.ErrBusy, err)
	case errors.Is(err, ssrf.ErrInvalidURL):
		return mcpprobev1.Info{}, fmt.Errorf("%w: %w", mcpprobev1.ErrRefused, err)
	case errors.Is(err, utils.ErrMCPServerUnauthorized):
		return mcpprobev1.Info{}, fmt.Errorf("%w: %w", mcpprobev1.ErrUnauthorized, err)
	case errors.Is(err, utils.ErrMCPServerUnreachable):
		return mcpprobev1.Info{}, fmt.Errorf("%w: %w", mcpprobev1.ErrUnreachable, err)
	case err != nil:
		return mcpprobev1.Info{}, err
	}
	out := mcpprobev1.Info{SpecVersions: info.SupportedVersions}
	if out.Tools, err = jsonArray(info.Tools); err != nil {
		return mcpprobev1.Info{}, err
	}
	if out.Prompts, err = jsonArray(info.Prompts); err != nil {
		return mcpprobev1.Info{}, err
	}
	if out.Resources, err = jsonArray(info.Resources); err != nil {
		return mcpprobev1.Info{}, err
	}
	return out, nil
}

// jsonArray encodes items, with no items as an empty array.
func jsonArray(items []map[string]any) (json.RawMessage, error) {
	if items == nil {
		items = []map[string]any{}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return nil, fmt.Errorf("encode the MCP server's list: %w", err)
	}
	return raw, nil
}
