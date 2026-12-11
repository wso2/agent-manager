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

package kinds

import (
	"context"
	"sort"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
)

// settingsHandler applies AgentGatewaySettings documents.
type settingsHandler struct{ c *amsvc.ClientWithResponses }

// NewGatewaySettings returns the handler for AgentGatewaySettings documents,
// which map onto the agent's deploy-settings endpoint. Settings exist as long
// as the agent does, so there is nothing to create or delete.
func NewGatewaySettings(c *amsvc.ClientWithResponses) apply.Handler {
	return &settingsHandler{c: c}
}

func (h *settingsHandler) Kind() string { return apply.KindAgentGatewaySettings }

// Plan compares the file's spec with the agent's current configuration. A 404
// (the agent does not exist yet, possible only in a dry run) plans every field.
func (h *settingsHandler) Plan(ctx context.Context, d apply.Doc, resend bool) (apply.Change, error) {
	spec := specOf(d)
	resp, err := h.c.GetAgentConfigurationsWithResponse(ctx, d.Owner, &amsvc.GetAgentConfigurationsParams{Project: d.Project})
	if err != nil {
		return apply.Change{}, err
	}
	if isNotFound(resp.HTTPResponse) {
		fields := make([]string, 0, len(spec))
		for k := range spec {
			fields = append(fields, "spec."+k)
		}
		sort.Strings(fields)
		return apply.Change{Action: apply.Updated, Fields: fields}, nil
	}
	if resp.JSON200 == nil {
		return apply.Change{}, serverErr(resp.HTTPResponse, firstErr(resp.JSON500))
	}
	have, err := toMap(resp.JSON200)
	if err != nil {
		return apply.Change{}, err
	}
	fields := apply.Diff(map[string]any{"spec": spec}, map[string]any{"spec": have})
	sort.Strings(fields)
	switch {
	case len(fields) > 0:
		return apply.Change{Action: apply.Updated, Fields: fields}, nil
	case resend:
		return apply.Change{Action: apply.Updated}, nil
	}
	return apply.Change{Action: apply.Unchanged}, nil
}

// Apply sends the file's spec as the deploy settings.
func (h *settingsHandler) Apply(ctx context.Context, d apply.Doc, _ apply.Change) (apply.Result, error) {
	var req amsvc.UpdateAgentDeploySettingsRequest
	if err := decodeInto(specOf(d), &req); err != nil {
		return apply.Result{}, err
	}
	resp, err := h.c.UpdateAgentDeploySettingsWithResponse(ctx, d.Owner, &amsvc.UpdateAgentDeploySettingsParams{Project: d.Project}, req)
	if err != nil {
		return apply.Result{}, err
	}
	if !is2xx(resp.HTTPResponse) {
		return apply.Result{}, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON404, resp.JSON500))
	}
	return apply.Result{}, nil
}

// Delete keeps the settings: they belong to the agent and go with it.
func (h *settingsHandler) Delete(context.Context, apply.Doc, bool) (apply.Action, error) {
	return apply.Kept, nil
}

// Settle reports done: the settings write is synchronous.
func (h *settingsHandler) Settle(context.Context, apply.Doc) (apply.Settled, error) {
	return apply.Settled{Done: true}, nil
}
