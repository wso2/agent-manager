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
	"errors"
	"sort"
	"strings"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

// planSpec turns the difference between the file's spec and the server's into
// a Change, so the three MCP kinds share one decision about when to write.
func planSpec(want, have map[string]any, resend bool) apply.Change {
	fields := apply.Diff(map[string]any{"spec": want}, map[string]any{"spec": have})
	sort.Strings(fields)
	switch {
	case len(fields) > 0:
		return apply.Change{Action: apply.Updated, Fields: fields}
	case resend:
		return apply.Change{Action: apply.Updated}
	}
	return apply.Change{Action: apply.Unchanged}
}

// mcpServerHandler applies McpServer documents. A server is an org-level
// resource keyed by its handle, so no project is sent.
type mcpServerHandler struct{ c *amsvc.ClientWithResponses }

// NewMcpServer returns the handler for McpServer documents. The upstream
// credential comes back redacted, which Diff already treats as unchanged, so
// re-applying a file does not rewrite the stored secret.
func NewMcpServer(c *amsvc.ClientWithResponses) apply.Handler { return &mcpServerHandler{c: c} }

func (h *mcpServerHandler) Kind() string { return apply.KindMcpServer }

func (h *mcpServerHandler) Plan(ctx context.Context, d apply.Doc, resend bool) (apply.Change, error) {
	resp, err := h.c.GetMCPServerWithResponse(ctx, d.Name)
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
	return planSpec(specOf(d), have, resend), nil
}

func (h *mcpServerHandler) Apply(ctx context.Context, d apply.Doc, c apply.Change) (apply.Result, error) {
	var doc amsvc.McpServerDocument
	if err := decodeInto(documentBody(d), &doc); err != nil {
		return apply.Result{}, err
	}
	if c.Action == apply.Created {
		resp, err := h.c.CreateMCPServerWithResponse(ctx, doc)
		if err != nil {
			return apply.Result{}, err
		}
		if !is2xx(resp.HTTPResponse) {
			return apply.Result{}, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON409, resp.JSON500))
		}
		return apply.Result{}, nil
	}
	resp, err := h.c.UpdateMCPServerWithResponse(ctx, d.Name, doc)
	if err != nil {
		return apply.Result{}, err
	}
	if !is2xx(resp.HTTPResponse) {
		return apply.Result{}, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON404, resp.JSON500))
	}
	return apply.Result{}, nil
}

func (h *mcpServerHandler) Delete(ctx context.Context, d apply.Doc, dryRun bool) (apply.Action, error) {
	if dryRun {
		resp, err := h.c.GetMCPServerWithResponse(ctx, d.Name)
		if err != nil {
			return "", err
		}
		if isNotFound(resp.HTTPResponse) {
			return apply.Absent, nil
		}
		if resp.JSON200 == nil {
			return "", serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON500))
		}
		return apply.WouldDelete, nil
	}
	resp, err := h.c.DeleteMCPServerWithResponse(ctx, d.Name)
	if err != nil {
		return "", err
	}
	if isNotFound(resp.HTTPResponse) {
		return apply.Absent, nil
	}
	if !is2xx(resp.HTTPResponse) {
		// A 409 means a proxy still fronts the server; the server's message
		// names it and is passed through unchanged.
		return "", serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON409, resp.JSON500))
	}
	return apply.Deleted, nil
}

// Settle is immediate: a server is a plain record that deploys nothing.
func (h *mcpServerHandler) Settle(context.Context, apply.Doc) (apply.Settled, error) {
	return apply.Settled{Done: true}, nil
}

// mcpProxyHandler applies McpProxy documents. A proxy is org-level and keyed
// by its handle; its endpoints are placed on gateways by their handles.
type mcpProxyHandler struct{ c *amsvc.ClientWithResponses }

// NewMcpProxy returns the handler for McpProxy documents.
func NewMcpProxy(c *amsvc.ClientWithResponses) apply.Handler { return &mcpProxyHandler{c: c} }

func (h *mcpProxyHandler) Kind() string { return apply.KindMcpProxy }

// endpointsByID returns spec with spec.endpoints turned into a map keyed by
// endpoint id and each endpoint's gateways sorted. Diff compares lists whole,
// so without this a reordered list, or a default the server adds to an
// endpoint the file left alone, would look like drift. The second result
// lists the ids so a removed endpoint can still be noticed.
var errNoEndpointID = errors.New("endpoint without id")

func endpointsByID(spec map[string]any) (map[string]any, []string, error) {
	out := make(map[string]any, len(spec))
	for k, v := range spec {
		out[k] = v
	}
	list, ok := spec["endpoints"].([]any)
	if !ok {
		return out, nil, nil
	}
	byID := make(map[string]any, len(list))
	// Non-nil even when empty, so Plan can tell `endpoints: []` (which it
	// refuses) apart from no key at all.
	ids := []string{}
	for _, e := range list {
		em, ok := e.(map[string]any)
		id, _ := em["id"].(string)
		if !ok || id == "" {
			return nil, nil, errNoEndpointID
		}
		cp := make(map[string]any, len(em))
		for k, v := range em {
			cp[k] = v
		}
		if names := gatewayNames(cp); names != nil {
			sort.Strings(names)
			l := make([]any, len(names))
			for i, n := range names {
				l[i] = n
			}
			cp["gateways"] = l
		}
		byID[id] = cp
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out["endpoints"] = byID
	return out, ids, nil
}

func (h *mcpProxyHandler) Plan(ctx context.Context, d apply.Doc, resend bool) (apply.Change, error) {
	want := specOf(d)
	if s, _ := want["mcpServer"].(string); s == "" {
		return apply.Change{}, clierr.Newf(clierr.Validation,
			"McpProxy %q must set spec.mcpServer to the handle of the McpServer it fronts", d.Name)
	}
	w, wantIDs, err := endpointsByID(want)
	if err != nil {
		return apply.Change{}, clierr.Newf(clierr.Validation, "McpProxy %q: every endpoint needs a non-empty id", d.Name)
	}
	if wantIDs != nil && len(wantIDs) == 0 {
		// The server refuses a proxy with no endpoints on create and update;
		// to take a proxy off every gateway, give its endpoints empty gateways.
		return apply.Change{}, clierr.Newf(clierr.Validation,
			"McpProxy %q: spec.endpoints needs at least one endpoint; to undeploy an endpoint, set its gateways to []", d.Name)
	}
	resp, err := h.c.GetMCPProxyWithResponse(ctx, d.Name)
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
	hv, haveIDs, herr := endpointsByID(have)
	if herr != nil {
		// A stored endpoint without an id cannot be keyed; compare the
		// server's list whole, which differs from the keyed file side.
		hv, haveIDs = have, nil
	}
	ch := planSpec(w, hv, resend)
	if !sameStrings(wantIDs, haveIDs) && wantIDs != nil {
		// An endpoint the file dropped (or added) is a change to the list.
		ch.Action = apply.Updated
		if !contains(ch.Fields, "spec.endpoints") {
			ch.Fields = append(ch.Fields, "spec.endpoints")
			sort.Strings(ch.Fields)
		}
	}
	return ch, nil
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func contains(l []string, s string) bool {
	for _, v := range l {
		if v == s || strings.HasPrefix(v, s+".") {
			return true
		}
	}
	return false
}

func (h *mcpProxyHandler) Apply(ctx context.Context, d apply.Doc, c apply.Change) (apply.Result, error) {
	var doc amsvc.McpProxyDocument
	if err := decodeInto(documentBody(d), &doc); err != nil {
		return apply.Result{}, err
	}
	if c.Action == apply.Created {
		resp, err := h.c.CreateMCPProxyWithResponse(ctx, doc)
		if err != nil {
			return apply.Result{}, err
		}
		if !is2xx(resp.HTTPResponse) {
			return apply.Result{}, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON409, resp.JSON500))
		}
		return apply.Result{}, nil
	}
	resp, err := h.c.UpdateMCPProxyWithResponse(ctx, d.Name, doc)
	if err != nil {
		return apply.Result{}, err
	}
	if !is2xx(resp.HTTPResponse) {
		return apply.Result{}, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON404, resp.JSON409, resp.JSON500))
	}
	return apply.Result{}, nil
}

func (h *mcpProxyHandler) Delete(ctx context.Context, d apply.Doc, dryRun bool) (apply.Action, error) {
	if dryRun {
		resp, err := h.c.GetMCPProxyWithResponse(ctx, d.Name)
		if err != nil {
			return "", err
		}
		if isNotFound(resp.HTTPResponse) {
			return apply.Absent, nil
		}
		if resp.JSON200 == nil {
			return "", serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON500))
		}
		return apply.WouldDelete, nil
	}
	resp, err := h.c.DeleteMCPProxyWithResponse(ctx, d.Name)
	if err != nil {
		return "", err
	}
	if isNotFound(resp.HTTPResponse) {
		return apply.Absent, nil
	}
	if !is2xx(resp.HTTPResponse) {
		// A 409 means agents still use the proxy; the server's message says
		// which and is passed through unchanged.
		return "", serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON409, resp.JSON500))
	}
	return apply.Deleted, nil
}

// fileGateways returns every gateway handle the file's endpoints name.
func fileGateways(spec map[string]any) []string {
	var out []string
	list, _ := spec["endpoints"].([]any)
	for _, e := range list {
		if em, ok := e.(map[string]any); ok {
			out = append(out, gatewayNames(em)...)
		}
	}
	return out
}

// Settle waits until every gateway the file names has an entry in
// status.gateways (matched on its gatewayName, the gateway handle) that is
// DEPLOYED or FAILED, and fails if any of those FAILED. Placements for gateways
// the file does not name are ignored.
func (h *mcpProxyHandler) Settle(ctx context.Context, d apply.Doc) (apply.Settled, error) {
	named := fileGateways(specOf(d))
	if len(named) == 0 {
		return apply.Settled{Done: true}, nil
	}
	resp, err := h.c.GetMCPProxyWithResponse(ctx, d.Name)
	if err != nil {
		return apply.Settled{}, err
	}
	if resp.JSON200 == nil {
		return apply.Settled{}, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON404, resp.JSON500))
	}
	byName := map[string]amsvc.DeploymentSummaryStatus{}
	if st := resp.JSON200.Status; st != nil && st.Gateways != nil {
		for _, p := range *st.Gateways {
			byName[p.GatewayName] = p.Status
		}
	}
	var failed []string
	for _, name := range named {
		switch byName[name] {
		case amsvc.DeploymentSummaryStatusDEPLOYED:
		case amsvc.DeploymentSummaryStatusFAILED:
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

// mcpScopeHandler applies McpProxyScope documents. A scope lives under the
// proxy named by Doc.Owner and is identified there by its action, which is the
// document's metadata.name (spec.scope is the derived "<proxy>:<action>").
type mcpScopeHandler struct{ c *amsvc.ClientWithResponses }

// NewMcpProxyScope returns the handler for McpProxyScope documents.
func NewMcpProxyScope(c *amsvc.ClientWithResponses) apply.Handler { return &mcpScopeHandler{c: c} }

func (h *mcpScopeHandler) Kind() string { return apply.KindMcpProxyScope }

// scopeSpec returns a spec with its tools sorted, since the server does not
// promise the order the file used and Diff compares lists whole. The derived
// spec.scope is dropped from the file side's comparison by the caller.
func scopeSpec(spec map[string]any) map[string]any {
	out := make(map[string]any, len(spec))
	for k, v := range spec {
		out[k] = v
	}
	var tools []string
	switch t := spec["tools"].(type) {
	case []string:
		tools = append(tools, t...)
	case []any:
		for _, v := range t {
			if s, ok := v.(string); ok {
				tools = append(tools, s)
			}
		}
	default:
		return out
	}
	sort.Strings(tools)
	l := make([]any, len(tools))
	for i, s := range tools {
		l[i] = s
	}
	out["tools"] = l
	return out
}

// find lists the owner's scopes and returns the one named d.Name. found is
// false when it is absent, and also when the proxy itself does not exist
// (a dry run before the proxy is created).
func (h *mcpScopeHandler) find(ctx context.Context, d apply.Doc) (have map[string]any, found bool, err error) {
	resp, err := h.c.ListMCPProxyScopesWithResponse(ctx, d.Owner)
	if err != nil {
		return nil, false, err
	}
	if isNotFound(resp.HTTPResponse) {
		return nil, false, nil
	}
	if resp.JSON200 == nil {
		return nil, false, serverErr(resp.HTTPResponse, firstErr(resp.JSON404))
	}
	for _, s := range resp.JSON200.List {
		if s.Metadata.Name == d.Name {
			m, err := toMap(s.Spec)
			return m, true, err
		}
	}
	return nil, false, nil
}

func (h *mcpScopeHandler) Plan(ctx context.Context, d apply.Doc, resend bool) (apply.Change, error) {
	if d.Owner == "" {
		return apply.Change{}, clierr.Newf(clierr.Validation, "McpProxyScope %q has no McpProxy to belong to", d.Name)
	}
	have, found, err := h.find(ctx, d)
	if err != nil {
		return apply.Change{}, err
	}
	if !found {
		return apply.Change{Action: apply.Created}, nil
	}
	return planSpec(scopeSpec(specOf(d)), scopeSpec(have), resend), nil
}

func (h *mcpScopeHandler) Apply(ctx context.Context, d apply.Doc, c apply.Change) (apply.Result, error) {
	var doc amsvc.McpProxyScopeDocument
	if err := decodeInto(documentBody(d), &doc); err != nil {
		return apply.Result{}, err
	}
	if c.Action == apply.Created {
		resp, err := h.c.CreateMCPProxyScopeWithResponse(ctx, d.Owner, doc)
		if err != nil {
			return apply.Result{}, err
		}
		if !is2xx(resp.HTTPResponse) {
			return apply.Result{}, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON404, resp.JSON409))
		}
		return apply.Result{}, nil
	}
	resp, err := h.c.UpdateMCPProxyScopeWithResponse(ctx, d.Owner, d.Name, doc)
	if err != nil {
		return apply.Result{}, err
	}
	if !is2xx(resp.HTTPResponse) {
		return apply.Result{}, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON404))
	}
	return apply.Result{}, nil
}

func (h *mcpScopeHandler) Delete(ctx context.Context, d apply.Doc, dryRun bool) (apply.Action, error) {
	if dryRun {
		_, found, err := h.find(ctx, d)
		if err != nil {
			return "", err
		}
		if !found {
			return apply.Absent, nil
		}
		return apply.WouldDelete, nil
	}
	resp, err := h.c.DeleteMCPProxyScopeWithResponse(ctx, d.Owner, d.Name)
	if err != nil {
		return "", err
	}
	if isNotFound(resp.HTTPResponse) {
		return apply.Absent, nil
	}
	if !is2xx(resp.HTTPResponse) {
		return "", serverErr(resp.HTTPResponse, firstErr(resp.JSON404))
	}
	return apply.Deleted, nil
}

// Settle is immediate: a scope is a plain record on the proxy.
func (h *mcpScopeHandler) Settle(context.Context, apply.Doc) (apply.Settled, error) {
	return apply.Settled{Done: true}, nil
}
