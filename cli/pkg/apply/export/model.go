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

package export

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/apply/internal/apiutil"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

// Model exports a Model as one Model document. Its AI Gateway settings (its
// policies and the gateways it is placed on) come from a second route and go
// in spec.gatewayConfig, the place apply reads them from. A Model holds no
// secret of its own; a credential in a policy param becomes a placeholder.
func Model(ctx context.Context, c *amsvc.ClientWithResponses, handle string) (Result, error) {
	resp, err := c.GetModelWithResponse(ctx, handle)
	if err != nil {
		return Result{}, err
	}
	if resp.JSON200 == nil {
		return Result{}, apiutil.ServerErr(resp.HTTPResponse, apiutil.FirstErr(resp.JSON401, resp.JSON404, resp.JSON500))
	}
	doc, err := document(resp.JSON200, "")
	if err != nil {
		return Result{}, err
	}
	res := Result{}
	if resp.JSON200.Status != nil {
		res.Warnings = appendManaged(res.Warnings, "Model", handle, resp.JSON200.Status.Managed)
	}
	col := newCollector()
	gw, err := c.GetModelGatewayConfigWithResponse(ctx, handle)
	if err != nil {
		return Result{}, err
	}
	var cfg any
	if gw.JSON200 != nil {
		cfg = gw.JSON200
	}
	if err := addGatewayConfig(doc, &res, gw.HTTPResponse, cfg,
		apiutil.FirstErr(gw.JSON401, gw.JSON403, gw.JSON404, gw.JSON500), handle, col, "deployments"); err != nil {
		return Result{}, err
	}
	if spec, ok := specOf(doc)["gatewayConfig"].(map[string]any); ok {
		scrubPolicies(spec["faultPolicies"], handle, col)
	}
	res.Docs = []Doc{doc}
	res.Placeholders = col.sorted()
	return res, nil
}

// ModelEndpoint exports a model endpoint as one ModelEndpoint document, with
// its AI Gateway settings (security, transformers, policies, placement) in
// spec.gatewayConfig. The built-in `openai` endpoint is refused: every gateway
// that serves Models provisions it, and apply refuses a document naming it.
// API keys are not exported: the server returns them masked. A key is created
// on the endpoint's API keys tab in the console, or through the REST API, as
// `amctl api -X POST /model-endpoints/<name>/api-keys -f name=<key name>`.
func ModelEndpoint(ctx context.Context, c *amsvc.ClientWithResponses, handle string) (Result, error) {
	resp, err := c.GetModelEndpointWithResponse(ctx, handle)
	if err != nil {
		return Result{}, err
	}
	if resp.JSON200 == nil {
		return Result{}, apiutil.ServerErr(resp.HTTPResponse, apiutil.FirstErr(resp.JSON401, resp.JSON404, resp.JSON500))
	}
	st := resp.JSON200.Status
	if handle == apply.BuiltInModelEndpoint || (st != nil && st.BuiltIn != nil && *st.BuiltIn) {
		return Result{}, clierr.Newf(clierr.Validation,
			"model endpoint %q is the built-in one, which each gateway that serves Models provisions; it cannot be exported or applied", handle)
	}
	doc, err := document(resp.JSON200, "")
	if err != nil {
		return Result{}, err
	}
	res := Result{}
	if st != nil {
		res.Warnings = appendManaged(res.Warnings, "model endpoint", handle, st.Managed)
	}
	col := newCollector()
	gw, err := c.GetModelEndpointGatewayConfigWithResponse(ctx, handle)
	if err != nil {
		return Result{}, err
	}
	var cfg any
	if gw.JSON200 != nil {
		cfg = gw.JSON200
	}
	if err := addGatewayConfig(doc, &res, gw.HTTPResponse, cfg,
		apiutil.FirstErr(gw.JSON401, gw.JSON403, gw.JSON404, gw.JSON500), handle, col, "deployments", "baseUrls"); err != nil {
		return Result{}, err
	}
	if spec, ok := specOf(doc)["gatewayConfig"].(map[string]any); ok {
		scrubTransformers(spec["transformers"], handle, col)
	}
	res.Docs = []Doc{doc}
	res.Placeholders = col.sorted()
	return res, nil
}

// addGatewayConfig puts a gateway config read into the document's
// spec.gatewayConfig, without warnings and the other read-only fields given. A
// 404 leaves it out; a 501 (the AI Gateway is off) leaves it out with a warning.
func addGatewayConfig(doc Doc, res *Result, resp *http.Response, cfg any, errBody *amsvc.ErrorResponse,
	handle string, col *collector, readOnly ...string) error {
	switch {
	case apiutil.IsNotFound(resp):
		return nil
	case apiutil.IsNotImplemented(resp):
		res.Warnings = append(res.Warnings, disabledWarning([]string{"gateway config"}))
		return nil
	case cfg == nil:
		return apiutil.ServerErr(resp, errBody)
	}
	m, err := apiutil.ToMap(cfg)
	if err != nil {
		return err
	}
	// warnings report a past deploy attempt; deployments and base URLs are
	// observed state. None are settings.
	delete(m, "warnings")
	for _, k := range readOnly {
		delete(m, k)
	}
	scrubPolicies(m["policies"], handle, col)
	if len(m) > 0 {
		specOf(doc)["gatewayConfig"] = m
	}
	return nil
}

// scrubTransformers replaces credentials in the params of each transformer
// with placeholders, named after the transformer type.
func scrubTransformers(list any, owner string, c *collector) {
	items, _ := list.([]any)
	for _, it := range items {
		m, _ := it.(map[string]any)
		typ, _ := m["type"].(string)
		if params, ok := m["params"].(map[string]any); ok {
			scrubParams(params, owner+"_"+typ, c)
		}
	}
}

// appendManaged warns that a module manages the resource: apply may change
// only the fields it names, and cannot delete it.
func appendManaged(warnings []string, noun, handle string, m *amsvc.ManagedStatus) []string {
	if m == nil {
		return warnings
	}
	by := m.ManagerDisplayName
	if by == "" {
		by = m.Manager
	}
	if m.SourceLabel != "" {
		by += " (" + m.SourceLabel + ")"
	}
	editable := "none"
	if len(m.EditableFields) > 0 {
		editable = strings.Join(m.EditableFields, ", ")
	}
	return append(warnings, fmt.Sprintf("%s %s is managed by %s; apply can change only its editable fields (%s) and cannot delete it",
		noun, handle, by, editable))
}
