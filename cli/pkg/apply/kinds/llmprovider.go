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
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/apply/internal/apiutil"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
)

// llmProviderHandler applies LlmProvider documents. The provider is an
// org-level resource keyed by its handle, so no project is sent.
type llmProviderHandler struct{ c *amsvc.ClientWithResponses }

// NewLlmProvider returns the handler for LlmProvider documents. Upstream
// credentials come back redacted, which Diff already treats as unchanged, so
// re-applying a file does not rewrite the stored key.
func NewLlmProvider(c *amsvc.ClientWithResponses) apply.Handler {
	return &llmProviderHandler{c: c}
}

func (h *llmProviderHandler) Kind() string { return apply.KindLlmProvider }

func (h *llmProviderHandler) Plan(ctx context.Context, d apply.Doc, resend bool) (apply.Change, error) {
	resp, err := h.c.GetLLMProviderWithResponse(ctx, d.Name)
	if err != nil {
		return apply.Change{}, err
	}
	if isNotFound(resp.HTTPResponse) {
		return apply.Change{Action: apply.Created}, nil
	}
	if resp.JSON200 == nil {
		return apply.Change{}, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON500))
	}
	have, err := toMap(resp.JSON200.Spec)
	if err != nil {
		return apply.Change{}, err
	}
	fields := apply.Diff(map[string]any{"spec": specOf(d)}, map[string]any{"spec": have})
	sort.Strings(fields)
	switch {
	case len(fields) > 0:
		return apply.Change{Action: apply.Updated, Fields: fields}, nil
	case resend:
		return apply.Change{Action: apply.Updated}, nil
	}
	return apply.Change{Action: apply.Unchanged}, nil
}

func (h *llmProviderHandler) Apply(ctx context.Context, d apply.Doc, c apply.Change) (apply.Result, error) {
	var doc amsvc.LlmProviderDocument
	if err := decodeInto(documentBody(d), &doc); err != nil {
		return apply.Result{}, err
	}
	if c.Action == apply.Created {
		resp, err := h.c.CreateLLMProviderWithResponse(ctx, doc)
		if err != nil {
			return apply.Result{}, err
		}
		if !is2xx(resp.HTTPResponse) {
			return apply.Result{}, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON409, resp.JSON500))
		}
		return apply.Result{}, nil
	}
	resp, err := h.c.UpdateLLMProviderWithResponse(ctx, d.Name, doc)
	if err != nil {
		return apply.Result{}, err
	}
	if !is2xx(resp.HTTPResponse) {
		return apply.Result{}, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON404, resp.JSON500))
	}
	return apply.Result{}, nil
}

func (h *llmProviderHandler) Delete(ctx context.Context, d apply.Doc, dryRun bool) (apply.Action, error) {
	if dryRun {
		resp, err := h.c.GetLLMProviderWithResponse(ctx, d.Name)
		if err != nil {
			return "", err
		}
		if isNotFound(resp.HTTPResponse) {
			return apply.Absent, nil
		}
		if resp.JSON200 == nil {
			return "", serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON500))
		}
		return apply.Deleted, nil
	}
	resp, err := h.c.DeleteLLMProviderWithResponse(ctx, d.Name)
	if err != nil {
		return "", err
	}
	if isNotFound(resp.HTTPResponse) {
		return apply.Absent, nil
	}
	if !is2xx(resp.HTTPResponse) {
		// A 409 means proxies still use the provider; the server's message
		// says which, so it is passed through unchanged.
		return "", serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON403, apiutil.ConflictErr(resp.JSON409), resp.JSON500))
	}
	return apply.Deleted, nil
}

// Settle is immediate: a provider is a plain record. Its placement on
// gateways is settled by the LlmProviderGatewayConfig document.
func (h *llmProviderHandler) Settle(context.Context, apply.Doc) (apply.Settled, error) {
	return apply.Settled{Done: true}, nil
}

// gatewayConfigHandler applies LlmProviderGatewayConfig documents: the AI
// Gateway settings of an existing provider. The config has no lifecycle of its
// own, so it is only ever written, never created or deleted.
type gatewayConfigHandler struct {
	c *amsvc.ClientWithResponses
	// mu guards warned: the PUT's deploy warnings per provider, kept for
	// Settle. A gateway the PUT could not redeploy keeps its previous DEPLOYED
	// record, which Settle cannot tell from this write's, so a write that was
	// warned about is failed instead.
	mu     sync.Mutex
	warned map[string][]string
}

// NewLlmProviderGatewayConfig returns the handler for
// LlmProviderGatewayConfig documents. Deleting one keeps it, because the
// settings go away with their provider.
func NewLlmProviderGatewayConfig(c *amsvc.ClientWithResponses) apply.Handler {
	return &gatewayConfigHandler{c: c, warned: map[string][]string{}}
}

func (h *gatewayConfigHandler) Kind() string { return apply.KindLlmProviderGatewayConfig }

// readOnlyGatewayFields are returned by the server but never sent or compared.
var readOnlyGatewayFields = []string{"warnings"}

// replacedGatewayFields are the settings a PUT replaces whole: one the body
// leaves out is cleared on the server (gwconv.ApplyLLMProviderGatewayConfig),
// not kept. The value is what a read shows once it is cleared; nil means the
// read omits it or returns it empty. gateways is not here: an absent list
// leaves the placement alone.
var replacedGatewayFields = map[string]any{
	"context":       "/",
	"inCatalog":     true,
	"vhost":         nil,
	"resilience":    nil,
	"accessControl": nil,
	"rateLimiting":  nil,
	"policies":      nil,
	"security":      nil,
}

// clearedGatewayFields lists the settings the server holds that the file
// leaves out, which the PUT will reset. Plan reports them so it predicts what
// the write does, and so they are reset whether or not another field changed.
func clearedGatewayFields(want, have map[string]any) []string {
	var out []string
	for k, reset := range replacedGatewayFields {
		if _, ok := want[k]; ok {
			continue
		}
		hv := have[k]
		if reset == nil {
			if !emptyValue(hv) {
				out = append(out, "spec."+k)
			}
			continue
		}
		if hv != nil && !reflect.DeepEqual(hv, reset) {
			out = append(out, "spec."+k)
		}
	}
	return out
}

// gatewaySpec is the file's spec without read-only fields.
func gatewaySpec(d apply.Doc) map[string]any {
	out := map[string]any{}
	for k, v := range specOf(d) {
		out[k] = v
	}
	for _, k := range readOnlyGatewayFields {
		delete(out, k)
	}
	return out
}

// sortedGateways returns m with spec.gateways sorted, since the server does
// not promise the order the file used and Diff compares lists whole.
func sortedGateways(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	names := gatewayNames(m)
	if names == nil {
		return out
	}
	sort.Strings(names)
	list := make([]any, len(names))
	for i, n := range names {
		list[i] = n
	}
	out["gateways"] = list
	return out
}

// gatewayNames returns spec.gateways as strings, or nil when absent.
func gatewayNames(spec map[string]any) []string {
	switch t := spec["gateways"].(type) {
	case []string:
		return append([]string(nil), t...)
	case []any:
		out := make([]string, 0, len(t))
		for _, v := range t {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func (h *gatewayConfigHandler) Plan(ctx context.Context, d apply.Doc, resend bool) (apply.Change, error) {
	want := gatewaySpec(d)
	resp, err := h.c.GetLLMProviderGatewayConfigWithResponse(ctx, d.Name)
	if err != nil {
		return apply.Change{}, err
	}
	var fields []string
	if isNotFound(resp.HTTPResponse) {
		// The provider sorts first, so it is only missing in a dry run, where
		// the settings would be written in full once it exists.
		for k := range want {
			fields = append(fields, "spec."+k)
		}
		sort.Strings(fields)
		return apply.Change{Action: apply.Updated, Fields: fields}, nil
	}
	if resp.JSON200 == nil {
		return apply.Change{}, serverErr(resp.HTTPResponse, firstErr(resp.JSON401, resp.JSON403, resp.JSON500))
	}
	have, err := toMap(resp.JSON200)
	if err != nil {
		return apply.Change{}, err
	}
	for _, k := range readOnlyGatewayFields {
		delete(have, k)
	}
	fields = apply.Diff(map[string]any{"spec": sortedGateways(want)}, map[string]any{"spec": sortedGateways(have)})
	fields = append(fields, clearedGatewayFields(want, have)...)
	sort.Strings(fields)
	switch {
	case len(fields) > 0:
		return apply.Change{Action: apply.Updated, Fields: fields}, nil
	case resend:
		return apply.Change{Action: apply.Updated}, nil
	}
	return apply.Change{Action: apply.Unchanged}, nil
}

func (h *gatewayConfigHandler) Apply(ctx context.Context, d apply.Doc, _ apply.Change) (apply.Result, error) {
	var body amsvc.LlmProviderGatewayConfig
	if err := decodeInto(gatewaySpec(d), &body); err != nil {
		return apply.Result{}, err
	}
	resp, err := h.c.UpdateLLMProviderGatewayConfigWithResponse(ctx, d.Name, body)
	if err != nil {
		return apply.Result{}, err
	}
	if !is2xx(resp.HTTPResponse) {
		return apply.Result{}, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON403, resp.JSON404, resp.JSON409, resp.JSON500))
	}
	// The settings are saved even when a gateway fails to take the provider;
	// the server reports those gateways as warnings.
	if resp.JSON200 != nil && resp.JSON200.Warnings != nil && len(*resp.JSON200.Warnings) > 0 {
		h.mu.Lock()
		h.warned[d.Name] = *resp.JSON200.Warnings
		h.mu.Unlock()
		return apply.Result{Detail: "warnings: " + strings.Join(*resp.JSON200.Warnings, "; ")}, nil
	}
	return apply.Result{}, nil
}

// Delete keeps the settings: they are removed together with their provider.
func (h *gatewayConfigHandler) Delete(context.Context, apply.Doc, bool) (apply.Action, error) {
	return apply.Kept, nil
}

// Settle waits until every gateway the file names has a live deployment of
// the provider that is DEPLOYED or FAILED, and fails if any FAILED. A write
// whose PUT warned that a gateway could not be (un)deployed fails at once:
// that gateway's current record predates the write.
func (h *gatewayConfigHandler) Settle(ctx context.Context, d apply.Doc) (apply.Settled, error) {
	h.mu.Lock()
	warned := h.warned[d.Name]
	h.mu.Unlock()
	if len(warned) > 0 {
		return apply.Settled{Done: true, Failed: true, Detail: strings.Join(warned, "; ")}, nil
	}
	names := gatewayNames(gatewaySpec(d))
	if len(names) == 0 {
		return apply.Settled{Done: true}, nil
	}
	resp, err := h.c.GetLLMProviderDeploymentsWithResponse(ctx, d.Name, &amsvc.GetLLMProviderDeploymentsParams{})
	if err != nil {
		return apply.Settled{}, err
	}
	if resp.JSON200 == nil {
		return apply.Settled{}, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON404, resp.JSON500))
	}
	// Deployments name their gateway by UUID, the file by handle.
	byGateway := map[string]amsvc.LLMDeploymentResponse{}
	for _, dep := range *resp.JSON200 {
		if dep.Status == amsvc.LLMDeploymentResponseStatusARCHIVED {
			continue
		}
		id := dep.GatewayId.String()
		if cur, ok := byGateway[id]; !ok || dep.CreatedAt.After(cur.CreatedAt) {
			byGateway[id] = dep
		}
	}
	var failed []string
	for _, name := range names {
		gw, err := h.c.GetGatewayWithResponse(ctx, name)
		if err != nil {
			return apply.Settled{}, err
		}
		if isNotFound(gw.HTTPResponse) {
			// The gateway is a prerequisite the file names; polling cannot
			// make it appear, so fail now instead of waiting out the timeout.
			return apply.Settled{Done: true, Failed: true, Detail: fmt.Sprintf("gateway %q not found", name)}, nil
		}
		if gw.JSON200 == nil {
			return apply.Settled{}, serverErr(gw.HTTPResponse, firstErr(gw.JSON401, gw.JSON500))
		}
		if gw.JSON200.Metadata.Uid == nil {
			return apply.Settled{}, fmt.Errorf("server returned gateway %q without a uid", name)
		}
		dep, ok := byGateway[gw.JSON200.Metadata.Uid.String()]
		if !ok {
			return apply.Settled{}, nil
		}
		switch dep.Status {
		case amsvc.LLMDeploymentResponseStatusDEPLOYED:
		case amsvc.LLMDeploymentResponseStatusFAILED:
			failed = append(failed, name)
		default:
			return apply.Settled{}, nil
		}
	}
	if len(failed) > 0 {
		return apply.Settled{Done: true, Failed: true, Detail: "deployment failed on gateway " + strings.Join(failed, ", ")}, nil
	}
	return apply.Settled{Done: true}, nil
}
