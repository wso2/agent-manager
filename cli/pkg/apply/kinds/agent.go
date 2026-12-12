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
	"strings"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

// agentHandler applies Agent documents.
type agentHandler struct{ c *amsvc.ClientWithResponses }

// NewAgent returns the handler for Agent documents. Agents are created once
// and then only their display name, description and labels can change.
func NewAgent(c *amsvc.ClientWithResponses) apply.Handler { return &agentHandler{c: c} }

func (h *agentHandler) Kind() string { return apply.KindAgent }

// mutableAgentFields are the spec fields an update may change.
var mutableAgentFields = []string{"displayName", "description", "labels"}

// immutableAgentFields can only be set at create; changing them needs a new
// agent. Only their type members are compared, as the server does: it stores
// no agentType.subType (a read derives the type from provisioning), so a
// subType in the file would otherwise always look changed.
var immutableAgentFields = []string{"provisioning", "agentType"}

// immutableAgentSpec is the part of the file's immutable fields that the
// server keeps and compares. An absent field is left unmanaged, but a present
// one must be a mapping with a string type: otherwise an unchanged agent
// would hide a file that fails as soon as anything is written.
func immutableAgentSpec(name string, spec map[string]any) (map[string]any, error) {
	out := map[string]any{}
	for _, k := range immutableAgentFields {
		v, present := spec[k]
		if !present {
			continue
		}
		m, ok := v.(map[string]any)
		t, isString := m["type"].(string)
		if !ok || !isString {
			return nil, clierr.Newf(clierr.Validation, "agent %q: spec.%s must be a mapping with a string type", name, k)
		}
		out[k] = map[string]any{"type": t}
	}
	return out, nil
}

// withServerDefaults fills in what the agent GET omits when it is empty: an
// empty description and no labels. A file that sets description: "" or
// labels: {} then matches an agent that has none.
func withServerDefaults(haveMap map[string]any) {
	spec, ok := haveMap["spec"].(map[string]any)
	if !ok {
		spec = map[string]any{}
		haveMap["spec"] = spec
	}
	if spec["description"] == nil {
		spec["description"] = ""
	}
	if spec["labels"] == nil {
		spec["labels"] = map[string]any{}
	}
}

func (h *agentHandler) get(ctx context.Context, d apply.Doc) (*amsvc.AgentDocument, error) {
	resp, err := h.c.GetAgentWithResponse(ctx, d.Name, &amsvc.GetAgentParams{Project: d.Project})
	if err != nil {
		return nil, err
	}
	switch {
	case isNotFound(resp.HTTPResponse):
		return nil, nil
	case resp.JSON200 != nil:
		return resp.JSON200, nil
	}
	return nil, serverErr(resp.HTTPResponse, firstErr(resp.JSON404, resp.JSON500))
}

// pick copies the named keys present in src.
func pick(src map[string]any, keys []string) map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		if v, ok := src[k]; ok {
			out[k] = v
		}
	}
	return out
}

func specOf(d apply.Doc) map[string]any {
	s, _ := d.Body["spec"].(map[string]any)
	if s == nil {
		s = map[string]any{}
	}
	return s
}

// Plan compares the file's mutable fields with the server's agent. A change to
// an immutable field is refused here so no request is sent for it.
func (h *agentHandler) Plan(ctx context.Context, d apply.Doc, resend bool) (apply.Change, error) {
	spec := specOf(d)
	immutable, err := immutableAgentSpec(d.Name, spec)
	if err != nil {
		return apply.Change{}, err
	}
	have, err := h.get(ctx, d)
	if err != nil {
		return apply.Change{}, err
	}
	if have == nil {
		return apply.Change{Action: apply.Created}, nil
	}
	haveMap, err := toMap(have)
	if err != nil {
		return apply.Change{}, err
	}
	withServerDefaults(haveMap)
	if bad := apply.Diff(map[string]any{"spec": immutable}, haveMap); len(bad) > 0 {
		return apply.Change{}, clierr.Newf(clierr.Validation,
			"agent %q: %s immutable after create; delete and recreate the agent to change it",
			d.Name, strings.Join(bad, ", "))
	}
	fields := apply.Diff(map[string]any{"spec": pick(spec, mutableAgentFields)}, haveMap)
	// Diff ignores labels only the server has, so a label removed from the
	// file would never be sent; once the file sets labels, they are compared
	// as a whole.
	if want, ok := spec["labels"]; ok && !labelsEqual(want, haveMap) {
		fields = appendUnique(fields, "spec.labels")
	}
	sort.Strings(fields)
	switch {
	case len(fields) > 0:
		return apply.Change{Action: apply.Updated, Fields: fields, State: have}, nil
	case resend:
		return apply.Change{Action: apply.Updated, State: have}, nil
	}
	return apply.Change{Action: apply.Unchanged, State: have}, nil
}

// labelsEqual reports whether the file's labels match the server's exactly.
// A missing server map counts as empty.
func labelsEqual(want any, haveMap map[string]any) bool {
	spec, _ := haveMap["spec"].(map[string]any)
	have := spec["labels"]
	if have == nil {
		have = map[string]any{}
	}
	if want == nil {
		want = map[string]any{}
	}
	return len(apply.Diff(want, have)) == 0 && len(apply.Diff(have, want)) == 0
}

func appendUnique(list []string, s string) []string {
	for _, x := range list {
		if x == s || strings.HasPrefix(x, s+".") {
			return list
		}
	}
	return append(list, s)
}

// Apply creates or updates the agent with the whole document.
func (h *agentHandler) Apply(ctx context.Context, d apply.Doc, c apply.Change) (apply.Result, error) {
	var doc amsvc.AgentDocument
	if err := decodeInto(documentBody(d), &doc); err != nil {
		return apply.Result{}, err
	}
	if c.Action == apply.Created {
		resp, err := h.c.CreateAgentWithResponse(ctx, doc)
		if err != nil {
			return apply.Result{}, err
		}
		if !is2xx(resp.HTTPResponse) {
			return apply.Result{}, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON404, resp.JSON409, resp.JSON500))
		}
		return apply.Result{}, nil
	}
	if err := h.keepStoredTypes(ctx, d, c, &doc); err != nil {
		return apply.Result{}, err
	}
	resp, err := h.c.UpdateAgentWithResponse(ctx, d.Name, &amsvc.UpdateAgentParams{Project: d.Project}, doc)
	if err != nil {
		return apply.Result{}, err
	}
	if !is2xx(resp.HTTPResponse) {
		return apply.Result{}, serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON404, resp.JSON500))
	}
	return apply.Result{}, nil
}

// keepStoredTypes fills the provisioning and agentType types a file omits
// with the stored ones. The generated body always carries both fields, so an
// omitted one would go out as {"type": ""}, which the server refuses as a
// change to a field fixed at create; the stored type is the one it accepts.
func (h *agentHandler) keepStoredTypes(ctx context.Context, d apply.Doc, c apply.Change, doc *amsvc.AgentDocument) error {
	if doc.Spec.Provisioning.Type != "" && doc.Spec.AgentType.Type != "" {
		return nil
	}
	have, _ := c.State.(*amsvc.AgentDocument)
	if have == nil {
		var err error
		if have, err = h.get(ctx, d); err != nil {
			return err
		}
		if have == nil {
			return clierr.Newf(clierr.NotFound, "agent %q not found", d.Name)
		}
	}
	if doc.Spec.Provisioning.Type == "" {
		doc.Spec.Provisioning.Type = have.Spec.Provisioning.Type
	}
	if doc.Spec.AgentType.Type == "" {
		doc.Spec.AgentType = amsvc.AgentType{Type: have.Spec.AgentType.Type}
	}
	return nil
}

// Delete removes the agent; a missing agent is Absent, not an error.
func (h *agentHandler) Delete(ctx context.Context, d apply.Doc, dryRun bool) (apply.Action, error) {
	if dryRun {
		have, err := h.get(ctx, d)
		if err != nil {
			return "", err
		}
		if have == nil {
			return apply.Absent, nil
		}
		return apply.WouldDelete, nil
	}
	resp, err := h.c.DeleteAgentWithResponse(ctx, d.Name, &amsvc.DeleteAgentParams{Project: d.Project})
	if err != nil {
		return "", err
	}
	switch {
	case isNotFound(resp.HTTPResponse):
		return apply.Absent, nil
	case is2xx(resp.HTTPResponse):
		return apply.Deleted, nil
	}
	return "", serverErr(resp.HTTPResponse, firstErr(resp.JSON404, resp.JSON500))
}

// Settle reports done: agent create and update are synchronous from the
// document's point of view (deployments are a separate concern).
func (h *agentHandler) Settle(context.Context, apply.Doc) (apply.Settled, error) {
	return apply.Settled{Done: true}, nil
}
