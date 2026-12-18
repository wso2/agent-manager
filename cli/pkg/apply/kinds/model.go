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
	"net/http"
	"reflect"
	"sort"
	"strings"
	"sync"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/apply/internal/apiutil"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
)

// coreRead is what a GET of an org-level core resource (a Model or a model
// endpoint) returned: its spec on a 200, else the error body.
type coreRead struct {
	resp    *http.Response
	errBody *amsvc.ErrorResponse
	spec    any
}

// coreWrite is the outcome of a create, update or delete.
type coreWrite struct {
	resp    *http.Response
	errBody *amsvc.ErrorResponse
}

// coreHandler applies an org-level resource of the core that is keyed by its
// handle and replaced whole by a PUT: a Model or a model endpoint. The calls
// differ only in route and type, so each kind supplies them.
type coreHandler struct {
	kind   string
	get    func(context.Context, string) (coreRead, error)
	create func(context.Context, apply.Doc) (coreWrite, error)
	update func(context.Context, apply.Doc) (coreWrite, error)
	remove func(context.Context, string) (coreWrite, error)
	// want is the file's spec as the server would read it back, for Diff.
	want func(apply.Doc) map[string]any
	// placement reads the gateways the resource is placed on: a write
	// redeploys it there, so Settle waits for them.
	placement *placementHandler
}

// NewModel returns the handler for Model documents. A Model is org-level and
// keyed by its handle; the server refuses a change to a Model a module manages
// (MANAGED_FIELD_LOCKED) and one the gateways it is placed on cannot serve, and
// those refusals are passed through unchanged.
func NewModel(c *amsvc.ClientWithResponses) apply.Handler {
	return &coreHandler{
		kind: apply.KindModel,
		get: func(ctx context.Context, name string) (coreRead, error) {
			r, err := c.GetModelWithResponse(ctx, name)
			if err != nil {
				return coreRead{}, err
			}
			out := coreRead{resp: r.HTTPResponse, errBody: firstErr(r.JSON401, r.JSON404, r.JSON500)}
			if r.JSON200 != nil {
				out.spec = r.JSON200.Spec
			}
			return out, nil
		},
		create: func(ctx context.Context, d apply.Doc) (coreWrite, error) {
			var doc amsvc.ModelDocument
			if err := decodeInto(documentBody(d), &doc); err != nil {
				return coreWrite{}, err
			}
			r, err := c.CreateModelWithResponse(ctx, doc)
			if err != nil {
				return coreWrite{}, err
			}
			return coreWrite{resp: r.HTTPResponse, errBody: firstErr(r.JSON400, r.JSON401, r.JSON409, r.JSON500)}, nil
		},
		update: func(ctx context.Context, d apply.Doc) (coreWrite, error) {
			var doc amsvc.ModelDocument
			if err := decodeInto(documentBody(d), &doc); err != nil {
				return coreWrite{}, err
			}
			r, err := c.UpdateModelWithResponse(ctx, d.Name, doc)
			if err != nil {
				return coreWrite{}, err
			}
			return coreWrite{resp: r.HTTPResponse, errBody: firstErr(r.JSON400, r.JSON401, r.JSON404, r.JSON409, r.JSON500)}, nil
		},
		remove: func(ctx context.Context, name string) (coreWrite, error) {
			r, err := c.DeleteModelWithResponse(ctx, name)
			if err != nil {
				return coreWrite{}, err
			}
			return coreWrite{resp: r.HTTPResponse, errBody: firstErr(r.JSON401, r.JSON409, r.JSON500)}, nil
		},
		want:      modelWant,
		placement: NewModelGatewayConfig(c).(*placementHandler),
	}
}

// NewModelEndpoint returns the handler for ModelEndpoint documents. The
// built-in `openai` endpoint never reaches it: Validate refuses a document
// naming it, as the server refuses to create, change or delete it.
func NewModelEndpoint(c *amsvc.ClientWithResponses) apply.Handler {
	return &coreHandler{
		kind: apply.KindModelEndpoint,
		get: func(ctx context.Context, name string) (coreRead, error) {
			r, err := c.GetModelEndpointWithResponse(ctx, name)
			if err != nil {
				return coreRead{}, err
			}
			out := coreRead{resp: r.HTTPResponse, errBody: firstErr(r.JSON401, r.JSON404, r.JSON500)}
			if r.JSON200 != nil {
				out.spec = r.JSON200.Spec
			}
			return out, nil
		},
		create: func(ctx context.Context, d apply.Doc) (coreWrite, error) {
			var doc amsvc.ModelEndpointDocument
			if err := decodeInto(documentBody(d), &doc); err != nil {
				return coreWrite{}, err
			}
			r, err := c.CreateModelEndpointWithResponse(ctx, doc)
			if err != nil {
				return coreWrite{}, err
			}
			return coreWrite{resp: r.HTTPResponse, errBody: firstErr(r.JSON400, r.JSON401, r.JSON409, r.JSON500)}, nil
		},
		update: func(ctx context.Context, d apply.Doc) (coreWrite, error) {
			var doc amsvc.ModelEndpointDocument
			if err := decodeInto(documentBody(d), &doc); err != nil {
				return coreWrite{}, err
			}
			r, err := c.UpdateModelEndpointWithResponse(ctx, d.Name, doc)
			if err != nil {
				return coreWrite{}, err
			}
			return coreWrite{resp: r.HTTPResponse,
				errBody: firstErr(r.JSON400, r.JSON401, r.JSON404, apiutil.ConflictErr(r.JSON409), r.JSON500)}, nil
		},
		remove: func(ctx context.Context, name string) (coreWrite, error) {
			r, err := c.DeleteModelEndpointWithResponse(ctx, name)
			if err != nil {
				return coreWrite{}, err
			}
			return coreWrite{resp: r.HTTPResponse,
				errBody: firstErr(r.JSON400, r.JSON401, apiutil.ConflictErr(r.JSON409), r.JSON500)}, nil
		},
		want:      endpointWant,
		placement: NewModelEndpointGatewayConfig(c).(*placementHandler),
	}
}

// modelWant is a Model's spec as the server reads it back: an absent or
// empty spec.endpoints list is stored as the built-in endpoint. So a file that
// writes [] is not reported as changed on every apply, and one that leaves the
// list out is reported as changing a Model served elsewhere, as the PUT will.
func modelWant(d apply.Doc) map[string]any {
	out := map[string]any{}
	for k, v := range specOf(d) {
		out[k] = v
	}
	if list, ok := out["endpoints"].([]any); !ok || len(list) == 0 {
		out["endpoints"] = []any{apply.BuiltInModelEndpoint}
	}
	return out
}

// endpointWant is a model endpoint's spec as the server reads it back: an
// absent spec.inboundFormat is stored as openai, so the plan reports the
// change a PUT makes to an endpoint of another format.
func endpointWant(d apply.Doc) map[string]any {
	out := map[string]any{}
	for k, v := range specOf(d) {
		out[k] = v
	}
	if _, ok := out["inboundFormat"]; !ok {
		out["inboundFormat"] = string(amsvc.ModelEndpointSpecInboundFormatOpenai)
	}
	return out
}

func (h *coreHandler) Kind() string { return h.kind }

func (h *coreHandler) Plan(ctx context.Context, d apply.Doc, resend bool) (apply.Change, error) {
	got, err := h.get(ctx, d.Name)
	if err != nil {
		return apply.Change{}, err
	}
	if isNotFound(got.resp) {
		return apply.Change{Action: apply.Created}, nil
	}
	if got.spec == nil {
		return apply.Change{}, serverErr(got.resp, got.errBody)
	}
	have, err := toMap(got.spec)
	if err != nil {
		return apply.Change{}, err
	}
	fields := apply.Diff(map[string]any{"spec": h.want(d)}, map[string]any{"spec": have})
	sort.Strings(fields)
	switch {
	case len(fields) > 0:
		return apply.Change{Action: apply.Updated, Fields: fields}, nil
	case resend:
		return apply.Change{Action: apply.Updated}, nil
	}
	return apply.Change{Action: apply.Unchanged}, nil
}

func (h *coreHandler) Apply(ctx context.Context, d apply.Doc, c apply.Change) (apply.Result, error) {
	write := h.update
	if c.Action == apply.Created {
		write = h.create
	}
	w, err := write(ctx, d)
	if err != nil {
		return apply.Result{}, err
	}
	if !is2xx(w.resp) {
		return apply.Result{}, serverErr(w.resp, w.errBody)
	}
	return apply.Result{}, nil
}

func (h *coreHandler) Delete(ctx context.Context, d apply.Doc, dryRun bool) (apply.Action, error) {
	if dryRun {
		got, err := h.get(ctx, d.Name)
		if err != nil {
			return "", err
		}
		if isNotFound(got.resp) {
			return apply.Absent, nil
		}
		if got.spec == nil {
			return "", serverErr(got.resp, got.errBody)
		}
		return apply.Deleted, nil
	}
	w, err := h.remove(ctx, d.Name)
	if err != nil {
		return "", err
	}
	if isNotFound(w.resp) {
		return apply.Absent, nil
	}
	if !is2xx(w.resp) {
		// A 409 says what still uses it (Models naming an endpoint, a module
		// managing it); the server's message is passed through unchanged.
		return "", serverErr(w.resp, w.errBody)
	}
	return apply.Deleted, nil
}

// Settle waits for the gateways the resource is placed on: the server
// redeploys it there on a write, whether or not the file has its gateway
// config. A resource placed nowhere is settled at once.
func (h *coreHandler) Settle(ctx context.Context, d apply.Doc) (apply.Settled, error) {
	if h.placement == nil {
		return apply.Settled{Done: true}, nil
	}
	return h.placement.settleOn(ctx, d.Name, nil)
}

// placementRead is what a GET of a Model's or endpoint's gateway config
// returned: the config and its per-gateway deployments on a 200, else the
// error body.
type placementRead struct {
	resp        *http.Response
	errBody     *amsvc.ErrorResponse
	config      any
	deployments []amsvc.DeploymentSummary
}

// placementWrite is the outcome of a PUT of a gateway config.
type placementWrite struct {
	resp     *http.Response
	errBody  *amsvc.ErrorResponse
	warnings []string
}

// placementHandler applies the internal gateway config kinds of Models and
// model endpoints. Like LlmProviderGatewayConfig the config has no lifecycle
// of its own: it is only ever written, and deleting it keeps it, because the
// settings go away with their Model or endpoint.
type placementHandler struct {
	kind string
	get  func(context.Context, string) (placementRead, error)
	put  func(context.Context, string, map[string]any) (placementWrite, error)
	// readOnly are returned by the server but never sent or compared.
	readOnly []string
	// replaced are the settings a PUT replaces whole, with what a read shows
	// once one is cleared (nil: absent or empty). gateways is not here: an
	// absent list leaves the placement alone.
	replaced map[string]any

	// mu guards warned: the PUT's deploy warnings per name, kept for Settle.
	mu     sync.Mutex
	warned map[string][]string
}

// NewModelGatewayConfig returns the handler for ModelGatewayConfig documents:
// a Model's policies and the gateways it is placed on. A PUT clears the
// policies the body leaves out.
func NewModelGatewayConfig(c *amsvc.ClientWithResponses) apply.Handler {
	return &placementHandler{
		kind: apply.KindModelGatewayConfig,
		get: func(ctx context.Context, name string) (placementRead, error) {
			r, err := c.GetModelGatewayConfigWithResponse(ctx, name)
			if err != nil {
				return placementRead{}, err
			}
			out := placementRead{resp: r.HTTPResponse, errBody: firstErr(r.JSON401, r.JSON403, r.JSON404, r.JSON500)}
			if r.JSON200 != nil {
				out.config = r.JSON200
				if r.JSON200.Deployments != nil {
					out.deployments = *r.JSON200.Deployments
				}
			}
			return out, nil
		},
		put: func(ctx context.Context, name string, spec map[string]any) (placementWrite, error) {
			var body amsvc.ModelGatewayConfig
			if err := decodeInto(spec, &body); err != nil {
				return placementWrite{}, err
			}
			r, err := c.UpdateModelGatewayConfigWithResponse(ctx, name, body)
			if err != nil {
				return placementWrite{}, err
			}
			out := placementWrite{resp: r.HTTPResponse, errBody: firstErr(r.JSON400, r.JSON401, r.JSON403, r.JSON404, r.JSON409, r.JSON500)}
			if r.JSON200 != nil && r.JSON200.Warnings != nil {
				out.warnings = *r.JSON200.Warnings
			}
			return out, nil
		},
		readOnly: []string{"warnings", "deployments"},
		replaced: map[string]any{"policies": nil, "faultPolicies": nil},
		warned:   map[string][]string{},
	}
}

// NewModelEndpointGatewayConfig returns the handler for
// ModelEndpointGatewayConfig documents: an endpoint's security, transformers,
// policies and placement. A PUT turns the API key check back on when the body
// leaves security out, and clears the policies; transformers left out become
// the server's defaults for the endpoint's inbound format, which apply cannot
// predict, so they are compared only when the file sets them.
func NewModelEndpointGatewayConfig(c *amsvc.ClientWithResponses) apply.Handler {
	return &placementHandler{
		kind: apply.KindModelEndpointGatewayConfig,
		get: func(ctx context.Context, name string) (placementRead, error) {
			r, err := c.GetModelEndpointGatewayConfigWithResponse(ctx, name)
			if err != nil {
				return placementRead{}, err
			}
			out := placementRead{resp: r.HTTPResponse, errBody: firstErr(r.JSON401, r.JSON403, r.JSON404, r.JSON500)}
			if r.JSON200 != nil {
				out.config = r.JSON200
				if r.JSON200.Deployments != nil {
					out.deployments = *r.JSON200.Deployments
				}
			}
			return out, nil
		},
		put: func(ctx context.Context, name string, spec map[string]any) (placementWrite, error) {
			var body amsvc.ModelEndpointGatewayConfig
			if err := decodeInto(spec, &body); err != nil {
				return placementWrite{}, err
			}
			r, err := c.UpdateModelEndpointGatewayConfigWithResponse(ctx, name, body)
			if err != nil {
				return placementWrite{}, err
			}
			out := placementWrite{resp: r.HTTPResponse,
				errBody: firstErr(r.JSON400, r.JSON401, r.JSON403, r.JSON404, apiutil.ConflictErr(r.JSON409), r.JSON500)}
			if r.JSON200 != nil && r.JSON200.Warnings != nil {
				out.warnings = *r.JSON200.Warnings
			}
			return out, nil
		},
		readOnly: []string{"warnings", "deployments", "baseUrls"},
		replaced: map[string]any{"policies": nil, "security": map[string]any{"enabled": true}},
		warned:   map[string][]string{},
	}
}

func (h *placementHandler) Kind() string { return h.kind }

// spec is the file's spec without read-only fields.
func (h *placementHandler) spec(d apply.Doc) map[string]any {
	out := map[string]any{}
	for k, v := range specOf(d) {
		out[k] = v
	}
	for _, k := range h.readOnly {
		delete(out, k)
	}
	return out
}

// cleared lists the settings the server holds that the file leaves out, which
// the PUT will reset.
func (h *placementHandler) cleared(want, have map[string]any) []string {
	var out []string
	for k, reset := range h.replaced {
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

func (h *placementHandler) Plan(ctx context.Context, d apply.Doc, resend bool) (apply.Change, error) {
	want := h.spec(d)
	got, err := h.get(ctx, d.Name)
	if err != nil {
		return apply.Change{}, err
	}
	var fields []string
	if isNotFound(got.resp) {
		// The Model or endpoint sorts first, so it is only missing in a dry
		// run, where the settings would be written in full once it exists.
		for k := range want {
			fields = append(fields, "spec."+k)
		}
		sort.Strings(fields)
		return apply.Change{Action: apply.Updated, Fields: fields}, nil
	}
	if got.config == nil {
		return apply.Change{}, serverErr(got.resp, got.errBody)
	}
	have, err := toMap(got.config)
	if err != nil {
		return apply.Change{}, err
	}
	for _, k := range h.readOnly {
		delete(have, k)
	}
	fields = apply.Diff(map[string]any{"spec": sortedGateways(want)}, map[string]any{"spec": sortedGateways(have)})
	fields = append(fields, h.cleared(want, have)...)
	sort.Strings(fields)
	switch {
	case len(fields) > 0:
		return apply.Change{Action: apply.Updated, Fields: fields}, nil
	case resend:
		return apply.Change{Action: apply.Updated}, nil
	}
	return apply.Change{Action: apply.Unchanged}, nil
}

func (h *placementHandler) Apply(ctx context.Context, d apply.Doc, _ apply.Change) (apply.Result, error) {
	w, err := h.put(ctx, d.Name, h.spec(d))
	if err != nil {
		return apply.Result{}, err
	}
	if !is2xx(w.resp) {
		return apply.Result{}, serverErr(w.resp, w.errBody)
	}
	// The settings are saved even when a gateway fails to take them; the
	// server reports those gateways as warnings.
	if len(w.warnings) > 0 {
		h.mu.Lock()
		h.warned[d.Name] = w.warnings
		h.mu.Unlock()
		return apply.Result{Detail: "warnings: " + strings.Join(w.warnings, "; ")}, nil
	}
	return apply.Result{}, nil
}

// Delete keeps the settings: they are removed together with their resource.
func (h *placementHandler) Delete(context.Context, apply.Doc, bool) (apply.Action, error) {
	return apply.Kept, nil
}

// Settle waits until every gateway the file names reports the resource
// DEPLOYED or FAILED, and fails if any FAILED. A file that names no gateways
// leaves the placement alone, but the PUT still redeploys the resource where
// it is placed, so then every placed gateway is waited for. The gateway config
// names each deployment's gateway by handle, as the file does. A write whose
// PUT warned that a gateway could not be (un)deployed fails at once.
func (h *placementHandler) Settle(ctx context.Context, d apply.Doc) (apply.Settled, error) {
	h.mu.Lock()
	warned := h.warned[d.Name]
	h.mu.Unlock()
	if len(warned) > 0 {
		return apply.Settled{Done: true, Failed: true, Detail: strings.Join(warned, "; ")}, nil
	}
	return h.settleOn(ctx, d.Name, gatewayNames(h.spec(d)))
}

// settleOn checks the named gateways' deployments of the resource, or, with no
// names, those of every gateway it is placed on.
func (h *placementHandler) settleOn(ctx context.Context, name string, names []string) (apply.Settled, error) {
	got, err := h.get(ctx, name)
	if err != nil {
		return apply.Settled{}, err
	}
	if got.config == nil {
		return apply.Settled{}, serverErr(got.resp, got.errBody)
	}
	byGateway := map[string]amsvc.DeploymentSummary{}
	for _, dep := range got.deployments {
		byGateway[dep.GatewayName] = dep
	}
	if len(names) == 0 {
		for _, dep := range got.deployments {
			if dep.Status != amsvc.DeploymentSummaryStatusUNDEPLOYED && dep.Status != amsvc.DeploymentSummaryStatusUNDEPLOYING {
				names = append(names, dep.GatewayName)
			}
		}
		sort.Strings(names)
		if len(names) == 0 {
			return apply.Settled{Done: true}, nil
		}
	}
	var failed []string
	for _, gw := range names {
		dep, ok := byGateway[gw]
		if !ok {
			return apply.Settled{}, nil
		}
		switch dep.Status {
		case amsvc.DeploymentSummaryStatusDEPLOYED:
		case amsvc.DeploymentSummaryStatusFAILED:
			msg := gw
			if dep.Reason != nil && *dep.Reason != "" {
				msg += " (" + *dep.Reason + ")"
			}
			failed = append(failed, msg)
		default:
			return apply.Settled{}, nil
		}
	}
	if len(failed) > 0 {
		return apply.Settled{Done: true, Failed: true, Detail: "deployment failed on gateway " + strings.Join(failed, ", ")}, nil
	}
	return apply.Settled{Done: true}, nil
}
