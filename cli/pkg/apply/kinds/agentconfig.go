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
	"fmt"
	"net/http"
	"sort"
	"strings"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/apply/internal/apiutil"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
)

// configPageSize is the page size used to find a config by name; the API has
// no get-by-name route for agent configs, so the handler walks the list.
const configPageSize = 100

// configItem is one agent config as the handler sees it, whichever kind it is.
type configItem struct {
	name, uid string
	spec      map[string]any
	status    amsvc.AgentConfigStatus
}

// configOps is what differs between AgentModelConfig and AgentMcpConfig: the
// generated calls and where the gateway proxy that serves the binding is read.
type configOps struct {
	kind string
	// emptySpec are the spec fields an update must send even when the file
	// omits them, with the value that clears them on the server.
	emptySpec map[string]func() any
	list      func(ctx context.Context, c *amsvc.ClientWithResponses, d apply.Doc, offset int) ([]configItem, error)
	get       func(ctx context.Context, c *amsvc.ClientWithResponses, d apply.Doc, uid openapi_types.UUID) (*configItem, error)
	create    func(ctx context.Context, c *amsvc.ClientWithResponses, d apply.Doc, body map[string]any) (*configItem, error)
	update    func(ctx context.Context, c *amsvc.ClientWithResponses, d apply.Doc, uid openapi_types.UUID, body map[string]any) error
	remove    func(ctx context.Context, c *amsvc.ClientWithResponses, d apply.Doc, uid openapi_types.UUID) (found bool, err error)
	// proxyGateways returns the per-gateway placement of the proxy the config
	// status points at; found is false while the proxy is not visible yet, and
	// ref is empty when the status carries no proxy reference.
	proxyRef      func(cfg *configItem) string
	proxyGateways func(ctx context.Context, c *amsvc.ClientWithResponses, d apply.Doc, ref string) (gws []amsvc.DeploymentSummary, found bool, err error)
}

// configHandler applies AgentModelConfig and AgentMcpConfig documents. The two
// kinds share every behaviour, so one type serves both through configOps.
type configHandler struct {
	c   *amsvc.ClientWithResponses
	ops configOps
}

// NewModelConfig returns the handler for AgentModelConfig documents. A config
// is identified by name within its agent, found by listing, because the API
// addresses it by a server-assigned uid.
func NewModelConfig(c *amsvc.ClientWithResponses) apply.Handler {
	return &configHandler{c: c, ops: modelConfigOps()}
}

// NewMcpConfig returns the handler for AgentMcpConfig documents; it behaves
// like NewModelConfig against the /mcp-configs routes and MCP proxies.
func NewMcpConfig(c *amsvc.ClientWithResponses) apply.Handler {
	return &configHandler{c: c, ops: mcpConfigOps()}
}

func (h *configHandler) Kind() string { return h.ops.kind }

// emptyConfigFields are the optional spec fields both kinds share that an
// empty value clears. environmentVariables is left out on purpose: the API
// merges entries by key on update, so an empty list clears nothing. So is
// configuration: a PUT without it keeps the stored one, and a config created
// without it reads back as {"policies": []}, so an omitted configuration is
// left alone rather than compared or cleared.
func emptyConfigFields() map[string]func() any {
	return map[string]func() any{
		"description": func() any { return "" },
	}
}

// withEmptyPolicies returns spec with configuration.policies set to [] when
// configuration has none, so a file's policies: [] matches a stored config
// whose read leaves the list out.
func withEmptyPolicies(spec map[string]any) map[string]any {
	cfg, ok := spec["configuration"].(map[string]any)
	if !ok || cfg["policies"] != nil {
		return spec
	}
	c := copySpec(cfg)
	c["policies"] = []any{}
	out := copySpec(spec)
	out["configuration"] = c
	return out
}

func parseUID(uid string) (openapi_types.UUID, error) {
	var u openapi_types.UUID
	if err := u.UnmarshalText([]byte(uid)); err != nil {
		return u, fmt.Errorf("server returned config uid %q: %w", uid, err)
	}
	return u, nil
}

// find walks the agent's config list a page at a time until it meets the
// document's name or the list ends (apiutil.NextPage). nil means not found.
func (h *configHandler) find(ctx context.Context, d apply.Doc) (*configItem, error) {
	seen := map[string]bool{}
	for offset := 0; ; {
		items, err := h.ops.list(ctx, h.c, d, offset)
		if err != nil {
			return nil, err
		}
		fresh := 0
		for i := range items {
			if items[i].name == d.Name {
				return &items[i], nil
			}
			if !seen[items[i].uid] {
				seen[items[i].uid] = true
				fresh++
			}
		}
		next, more := apiutil.NextPage(offset, len(items), fresh)
		if !more {
			return nil, nil
		}
		offset = next
	}
}

// Plan compares the fields the file sets with the stored config. Fields the
// file leaves out are not compared, since the server may fill them (generated
// environment variable names, for one).
func (h *configHandler) Plan(ctx context.Context, d apply.Doc, resend bool) (apply.Change, error) {
	have, err := h.find(ctx, d)
	if err != nil {
		return apply.Change{}, err
	}
	if have == nil {
		return apply.Change{Action: apply.Created}, nil
	}
	spec := specOf(d)
	stored := copySpec(have.spec)
	// The server stores a cleared description as null and omits it, so an
	// explicit description: "" must match that.
	if stored["description"] == nil {
		stored["description"] = ""
	}
	wantSpec, haveSpec := envVarsByKey(spec, withEmptyPolicies(stored))
	fields := apply.Diff(map[string]any{"spec": wantSpec}, map[string]any{"spec": haveSpec})
	// Diff ignores keys only the server has, so a field removed from the file
	// must be spotted here: the server still holds a non-empty value for it.
	for k := range h.ops.emptySpec {
		if _, ok := spec[k]; ok {
			continue
		}
		if !emptyValue(have.spec[k]) {
			fields = append(fields, "spec."+k)
		}
	}
	sort.Strings(fields)
	switch {
	case len(fields) > 0:
		return apply.Change{Action: apply.Updated, Fields: fields, State: have.uid}, nil
	case resend:
		return apply.Change{Action: apply.Updated, State: have.uid}, nil
	}
	return apply.Change{Action: apply.Unchanged, State: have.uid}, nil
}

// envVarsByKey returns copies of the file's and the server's specs with
// environmentVariables turned into maps keyed by `key`, the server's keeping
// only the keys the file names. The server merges the list by key and returns
// every stored key in its own order, so comparing the lists whole would show
// a change on every run. Entries without a string key stay in a list.
func envVarsByKey(want, have map[string]any) (map[string]any, map[string]any) {
	wl, ok := want["environmentVariables"].([]any)
	if !ok {
		return want, have
	}
	wantByKey := map[string]any{}
	var wantRest []any
	for _, e := range wl {
		if k := entryKey(e); k != "" {
			wantByKey[k] = e
		} else {
			wantRest = append(wantRest, e)
		}
	}
	haveByKey := map[string]any{}
	if hl, ok := have["environmentVariables"].([]any); ok {
		for _, e := range hl {
			if k := entryKey(e); k != "" {
				if _, named := wantByKey[k]; named {
					haveByKey[k] = e
				}
			}
		}
	}
	w := copySpec(want)
	h := copySpec(have)
	if len(wantRest) > 0 {
		// Unkeyed entries cannot be matched by key; compare them as a list.
		w["environmentVariables"] = wl
		return w, h
	}
	w["environmentVariables"] = wantByKey
	h["environmentVariables"] = haveByKey
	return w, h
}

func entryKey(e any) string {
	m, _ := e.(map[string]any)
	k, _ := m["key"].(string)
	return k
}

func copySpec(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func emptyValue(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case string:
		return t == ""
	case map[string]any:
		return len(t) == 0
	case []any:
		return len(t) == 0
	}
	return false
}

// Apply creates the config, or updates it with every spec field present so a
// field removed from the file is cleared rather than kept. The API key a create
// returns goes only into Result.Key, never into the detail.
func (h *configHandler) Apply(ctx context.Context, d apply.Doc, ch apply.Change) (apply.Result, error) {
	body := documentBody(d)
	if ch.Action == apply.Created {
		got, err := h.ops.create(ctx, h.c, d, body)
		if err != nil {
			return apply.Result{}, err
		}
		return apply.Result{Key: configKey(h.ops.kind, d, got)}, nil
	}
	uid, _ := ch.State.(string)
	if uid == "" {
		have, err := h.find(ctx, d)
		if err != nil {
			return apply.Result{}, err
		}
		if have == nil {
			return apply.Result{}, fmt.Errorf("%s %q disappeared before it could be updated", h.ops.kind, d.Name)
		}
		uid = have.uid
	}
	u, err := parseUID(uid)
	if err != nil {
		return apply.Result{}, err
	}
	spec := map[string]any{}
	for k, v := range specOf(d) {
		spec[k] = v
	}
	for k, empty := range h.ops.emptySpec {
		if _, ok := spec[k]; !ok {
			spec[k] = empty()
		}
	}
	body["spec"] = spec
	return apply.Result{}, h.ops.update(ctx, h.c, d, u, body)
}

// configKey returns the API key a create response carries, or nil. Only a
// create ever returns one.
func configKey(kind string, d apply.Doc, got *configItem) *apply.KeyOut {
	if got == nil || got.status.AuthInfo == nil || got.status.AuthInfo.Value == nil || *got.status.AuthInfo.Value == "" {
		return nil
	}
	return &apply.KeyOut{Kind: kind, Owner: d.Owner, Name: d.Name, Value: *got.status.AuthInfo.Value}
}

// Delete removes the config by name; a config that is not listed is Absent.
func (h *configHandler) Delete(ctx context.Context, d apply.Doc, dryRun bool) (apply.Action, error) {
	have, err := h.find(ctx, d)
	if err != nil {
		return "", err
	}
	if have == nil {
		return apply.Absent, nil
	}
	if dryRun {
		return apply.Deleted, nil
	}
	u, err := parseUID(have.uid)
	if err != nil {
		return "", err
	}
	found, err := h.ops.remove(ctx, h.c, d, u)
	if err != nil {
		return "", err
	}
	if !found {
		return apply.Absent, nil
	}
	return apply.Deleted, nil
}

// Settle waits for the gateway proxy behind the config. It is done once every
// gateway the proxy is placed on is DEPLOYED or FAILED, and failed if any is
// FAILED. A config with no proxy reference has nothing to wait for; a proxy or
// config that cannot be read yet is not done.
func (h *configHandler) Settle(ctx context.Context, d apply.Doc) (apply.Settled, error) {
	have, err := h.find(ctx, d)
	if err != nil || have == nil {
		return apply.Settled{}, err
	}
	u, err := parseUID(have.uid)
	if err != nil {
		return apply.Settled{}, err
	}
	cfg, err := h.ops.get(ctx, h.c, d, u)
	if err != nil || cfg == nil {
		return apply.Settled{}, err
	}
	ref := h.ops.proxyRef(cfg)
	if ref == "" {
		return apply.Settled{Done: true}, nil
	}
	gws, found, err := h.ops.proxyGateways(ctx, h.c, d, ref)
	if err != nil {
		return apply.Settled{}, err
	}
	if !found {
		// Say what is awaited, so a wait that times out explains itself.
		return apply.Settled{Detail: fmt.Sprintf("proxy %q not found", ref)}, nil
	}
	var failed []string
	for _, g := range gws {
		switch g.Status {
		case amsvc.DeploymentSummaryStatusDEPLOYED:
		case amsvc.DeploymentSummaryStatusFAILED:
			failed = append(failed, g.GatewayName)
		default:
			return apply.Settled{}, nil
		}
	}
	if len(failed) > 0 {
		return apply.Settled{Done: true, Failed: true, Detail: "deployment failed on gateway " + strings.Join(failed, ", ")}, nil
	}
	return apply.Settled{Done: true}, nil
}

// listNotFound marks a list failure caused by a 404, which for the agent's
// config routes means the agent does not exist.
type listNotFound struct{ err error }

func (e listNotFound) Error() string { return e.err.Error() }
func (e listNotFound) Unwrap() error { return e.err }

func listErr[E amsvc.ErrorResponse](resp *http.Response, detail *E) error {
	err := serverErr(resp, detail)
	if isNotFound(resp) {
		return listNotFound{err}
	}
	return err
}

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func itemFrom(meta amsvc.GatewayDocumentMetadata, spec any, status *amsvc.AgentConfigStatus) (configItem, error) {
	m, err := toMap(spec)
	if err != nil {
		return configItem{}, err
	}
	it := configItem{name: meta.Name, spec: m}
	if meta.Uid != nil {
		it.uid = meta.Uid.String()
	}
	if status != nil {
		it.status = *status
	}
	return it, nil
}

func pageParams(offset int) (limit, off *int) {
	l := configPageSize
	return &l, &offset
}

func gatewaysOf(st *amsvc.ResourceStatus) []amsvc.DeploymentSummary {
	if st == nil || st.Gateways == nil {
		return nil
	}
	return *st.Gateways
}

func modelConfigOps() configOps {
	return configOps{
		kind:      apply.KindAgentModelConfig,
		emptySpec: emptyConfigFields(),
		list: func(ctx context.Context, c *amsvc.ClientWithResponses, d apply.Doc, offset int) ([]configItem, error) {
			limit, off := pageParams(offset)
			resp, err := c.ListAgentModelConfigsWithResponse(ctx, d.Owner, &amsvc.ListAgentModelConfigsParams{Project: d.Project, Limit: limit, Offset: off})
			if err != nil {
				return nil, err
			}
			if resp.JSON200 == nil {
				return nil, listErr(resp.HTTPResponse, firstErr(resp.JSON500))
			}
			out := make([]configItem, 0, len(resp.JSON200.List))
			for _, doc := range resp.JSON200.List {
				it, err := itemFrom(doc.Metadata, doc.Spec, doc.Status)
				if err != nil {
					return nil, err
				}
				out = append(out, it)
			}
			return out, nil
		},
		get: func(ctx context.Context, c *amsvc.ClientWithResponses, d apply.Doc, uid openapi_types.UUID) (*configItem, error) {
			resp, err := c.GetAgentModelConfigWithResponse(ctx, d.Owner, uid, &amsvc.GetAgentModelConfigParams{Project: d.Project})
			if err != nil {
				return nil, err
			}
			if isNotFound(resp.HTTPResponse) {
				return nil, nil
			}
			if resp.JSON200 == nil {
				return nil, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON500))
			}
			it, err := itemFrom(resp.JSON200.Metadata, resp.JSON200.Spec, resp.JSON200.Status)
			return &it, err
		},
		create: func(ctx context.Context, c *amsvc.ClientWithResponses, d apply.Doc, body map[string]any) (*configItem, error) {
			var doc amsvc.AgentModelConfigDocument
			if err := decodeInto(body, &doc); err != nil {
				return nil, err
			}
			resp, err := c.CreateAgentModelConfigWithResponse(ctx, d.Owner, &amsvc.CreateAgentModelConfigParams{Project: d.Project}, doc)
			if err != nil {
				return nil, err
			}
			if !is2xx(resp.HTTPResponse) {
				return nil, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON404, resp.JSON409, resp.JSON500))
			}
			if resp.JSON201 == nil {
				return nil, nil
			}
			it, err := itemFrom(resp.JSON201.Metadata, resp.JSON201.Spec, resp.JSON201.Status)
			return &it, err
		},
		update: func(ctx context.Context, c *amsvc.ClientWithResponses, d apply.Doc, uid openapi_types.UUID, body map[string]any) error {
			var doc amsvc.AgentModelConfigDocument
			if err := decodeInto(body, &doc); err != nil {
				return err
			}
			resp, err := c.UpdateAgentModelConfigWithResponse(ctx, d.Owner, uid, &amsvc.UpdateAgentModelConfigParams{Project: d.Project}, doc)
			if err != nil {
				return err
			}
			if !is2xx(resp.HTTPResponse) {
				return serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON404, resp.JSON500))
			}
			return nil
		},
		remove: func(ctx context.Context, c *amsvc.ClientWithResponses, d apply.Doc, uid openapi_types.UUID) (bool, error) {
			resp, err := c.DeleteAgentModelConfigWithResponse(ctx, d.Owner, uid, &amsvc.DeleteAgentModelConfigParams{Project: d.Project})
			if err != nil {
				return false, err
			}
			if isNotFound(resp.HTTPResponse) {
				return false, nil
			}
			if !is2xx(resp.HTTPResponse) {
				return false, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON500))
			}
			return true, nil
		},
		// GET /llm-proxies/{id} takes the proxy's handle, not its uuid.
		proxyRef: func(cfg *configItem) string { return derefStr(cfg.status.ProxyName) },
		proxyGateways: func(ctx context.Context, c *amsvc.ClientWithResponses, d apply.Doc, ref string) ([]amsvc.DeploymentSummary, bool, error) {
			resp, err := c.GetLLMProxyWithResponse(ctx, ref, &amsvc.GetLLMProxyParams{Project: d.Project})
			if err != nil {
				return nil, false, err
			}
			if isNotFound(resp.HTTPResponse) {
				return nil, false, nil
			}
			if resp.JSON200 == nil {
				return nil, false, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON500))
			}
			return gatewaysOf(resp.JSON200.Status), true, nil
		},
	}
}

func mcpConfigOps() configOps {
	return configOps{
		kind:      apply.KindAgentMcpConfig,
		emptySpec: emptyConfigFields(),
		list: func(ctx context.Context, c *amsvc.ClientWithResponses, d apply.Doc, offset int) ([]configItem, error) {
			limit, off := pageParams(offset)
			resp, err := c.ListAgentMCPConfigsWithResponse(ctx, d.Owner, &amsvc.ListAgentMCPConfigsParams{Project: d.Project, Limit: limit, Offset: off})
			if err != nil {
				return nil, err
			}
			if resp.JSON200 == nil {
				return nil, listErr(resp.HTTPResponse, firstErr(resp.JSON500))
			}
			out := make([]configItem, 0, len(resp.JSON200.List))
			for _, doc := range resp.JSON200.List {
				it, err := itemFrom(doc.Metadata, doc.Spec, doc.Status)
				if err != nil {
					return nil, err
				}
				out = append(out, it)
			}
			return out, nil
		},
		get: func(ctx context.Context, c *amsvc.ClientWithResponses, d apply.Doc, uid openapi_types.UUID) (*configItem, error) {
			resp, err := c.GetAgentMCPConfigWithResponse(ctx, d.Owner, uid, &amsvc.GetAgentMCPConfigParams{Project: d.Project})
			if err != nil {
				return nil, err
			}
			if isNotFound(resp.HTTPResponse) {
				return nil, nil
			}
			if resp.JSON200 == nil {
				return nil, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON500))
			}
			it, err := itemFrom(resp.JSON200.Metadata, resp.JSON200.Spec, resp.JSON200.Status)
			return &it, err
		},
		create: func(ctx context.Context, c *amsvc.ClientWithResponses, d apply.Doc, body map[string]any) (*configItem, error) {
			var doc amsvc.AgentMcpConfigDocument
			if err := decodeInto(body, &doc); err != nil {
				return nil, err
			}
			resp, err := c.CreateAgentMCPConfigWithResponse(ctx, d.Owner, &amsvc.CreateAgentMCPConfigParams{Project: d.Project}, doc)
			if err != nil {
				return nil, err
			}
			if !is2xx(resp.HTTPResponse) {
				return nil, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON404, resp.JSON409, resp.JSON500))
			}
			if resp.JSON201 == nil {
				return nil, nil
			}
			it, err := itemFrom(resp.JSON201.Metadata, resp.JSON201.Spec, resp.JSON201.Status)
			return &it, err
		},
		update: func(ctx context.Context, c *amsvc.ClientWithResponses, d apply.Doc, uid openapi_types.UUID, body map[string]any) error {
			var doc amsvc.AgentMcpConfigDocument
			if err := decodeInto(body, &doc); err != nil {
				return err
			}
			resp, err := c.UpdateAgentMCPConfigWithResponse(ctx, d.Owner, uid, &amsvc.UpdateAgentMCPConfigParams{Project: d.Project}, doc)
			if err != nil {
				return err
			}
			if !is2xx(resp.HTTPResponse) {
				return serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON404, resp.JSON500))
			}
			return nil
		},
		remove: func(ctx context.Context, c *amsvc.ClientWithResponses, d apply.Doc, uid openapi_types.UUID) (bool, error) {
			resp, err := c.DeleteAgentMCPConfigWithResponse(ctx, d.Owner, uid, &amsvc.DeleteAgentMCPConfigParams{Project: d.Project})
			if err != nil {
				return false, err
			}
			if isNotFound(resp.HTTPResponse) {
				return false, nil
			}
			if !is2xx(resp.HTTPResponse) {
				return false, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON500))
			}
			return true, nil
		},
		// GET /mcp-proxies/{id} takes the handle. An MCP config's status
		// carries only the proxy's uuid, so the handle is the config's own
		// spec.proxyName, once the status shows a proxy serves the binding.
		proxyRef: func(cfg *configItem) string {
			if derefStr(cfg.status.ProxyUuid) == "" && derefStr(cfg.status.ProxyName) == "" {
				return ""
			}
			if n := derefStr(cfg.status.ProxyName); n != "" {
				return n
			}
			n, _ := cfg.spec["proxyName"].(string)
			return n
		},
		proxyGateways: func(ctx context.Context, c *amsvc.ClientWithResponses, _ apply.Doc, ref string) ([]amsvc.DeploymentSummary, bool, error) {
			resp, err := c.GetMCPProxyWithResponse(ctx, ref)
			if err != nil {
				return nil, false, err
			}
			if isNotFound(resp.HTTPResponse) {
				return nil, false, nil
			}
			if resp.JSON200 == nil {
				return nil, false, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON401, resp.JSON500))
			}
			return gatewaysOf(resp.JSON200.Status), true, nil
		},
	}
}

// configSetHandler applies AgentModelConfigSet and AgentMcpConfigSet, the
// documents an Agent document's modelConfigs / mcpConfigs list expands into.
// The list is the agent's full set of configs, so every server config whose
// name is not in it is deleted. Creating and updating the listed configs is
// the config documents' job.
type configSetHandler struct {
	kind string
	cfg  *configHandler
}

// NewModelConfigSet returns the handler for AgentModelConfigSet documents.
func NewModelConfigSet(c *amsvc.ClientWithResponses) apply.Handler {
	return &configSetHandler{kind: apply.KindAgentModelConfigSet, cfg: &configHandler{c: c, ops: modelConfigOps()}}
}

// NewMcpConfigSet returns the handler for AgentMcpConfigSet documents.
func NewMcpConfigSet(c *amsvc.ClientWithResponses) apply.Handler {
	return &configSetHandler{kind: apply.KindAgentMcpConfigSet, cfg: &configHandler{c: c, ops: mcpConfigOps()}}
}

func (h *configSetHandler) Kind() string { return h.kind }

// listed returns the names the document keeps.
func (h *configSetHandler) listed(d apply.Doc) (map[string]bool, error) {
	var raw any
	if spec, ok := d.Body["spec"].(map[string]any); ok {
		raw = spec["names"]
	}
	errNoNames := fmt.Errorf("%s %q: spec.names must be a list of strings (write [] to keep none)", h.kind, d.Name)
	keep := map[string]bool{}
	switch t := raw.(type) {
	case []string:
		if t == nil {
			return nil, errNoNames
		}
		for _, n := range t {
			keep[n] = true
		}
	case []any:
		if t == nil {
			return nil, errNoNames
		}
		for _, n := range t {
			s, ok := n.(string)
			if !ok {
				return nil, fmt.Errorf("%s %q: spec.names must be a list of strings", h.kind, d.Name)
			}
			keep[s] = true
		}
	default:
		// A missing or null list must not read as "keep none", which would
		// delete every config; only an explicit empty list means that.
		return nil, errNoNames
	}
	return keep, nil
}

// stale lists the agent's configs that are not in the document, in name order.
// A missing agent has no configs.
func (h *configSetHandler) stale(ctx context.Context, d apply.Doc) ([]configItem, error) {
	keep, err := h.listed(d)
	if err != nil {
		return nil, err
	}
	var out []configItem
	seen := map[string]bool{} // a shortened page makes the next one overlap it
	for offset := 0; ; {
		items, err := h.cfg.ops.list(ctx, h.cfg.c, d, offset)
		if err != nil {
			var nf listNotFound
			if errors.As(err, &nf) {
				return nil, nil
			}
			return nil, err
		}
		fresh := 0
		for _, it := range items {
			if seen[it.uid] {
				continue
			}
			seen[it.uid] = true
			fresh++
			if !keep[it.name] {
				out = append(out, it)
			}
		}
		next, more := apiutil.NextPage(offset, len(items), fresh)
		if !more {
			break
		}
		offset = next
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

func (h *configSetHandler) Plan(ctx context.Context, d apply.Doc, _ bool) (apply.Change, error) {
	gone, err := h.stale(ctx, d)
	if err != nil {
		return apply.Change{}, err
	}
	if len(gone) == 0 {
		return apply.Change{Action: apply.Unchanged}, nil
	}
	// Fields holds the names to delete; the engine reports each as its own
	// config row.
	fields := make([]string, len(gone))
	for i, it := range gone {
		fields[i] = it.name
	}
	return apply.Change{Action: apply.Updated, Fields: fields}, nil
}

// Apply re-lists so it deletes what is stale now, not what was at plan time.
func (h *configSetHandler) Apply(ctx context.Context, d apply.Doc, _ apply.Change) (apply.Result, error) {
	gone, err := h.stale(ctx, d)
	if err != nil {
		return apply.Result{}, err
	}
	var res apply.Result
	for _, it := range gone {
		u, err := parseUID(it.uid)
		if err != nil {
			return res, err
		}
		if _, err := h.cfg.ops.remove(ctx, h.cfg.c, d, u); err != nil {
			return res, err
		}
		res.Removed = append(res.Removed, it.name)
	}
	return res, nil
}

// Delete keeps everything: the configs' own documents delete them.
func (h *configSetHandler) Delete(context.Context, apply.Doc, bool) (apply.Action, error) {
	return apply.Kept, nil
}

func (h *configSetHandler) Settle(context.Context, apply.Doc) (apply.Settled, error) {
	return apply.Settled{Done: true}, nil
}
