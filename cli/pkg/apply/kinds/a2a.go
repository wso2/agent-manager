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
	"strings"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

// a2aHandler applies AgentA2A documents, the internal kind Expand makes from
// an Agent's spec.a2a and spec.a2aProxy. The document spans two resources: the
// agent card source and the optional A2aProxy, which the server orders.
type a2aHandler struct{ c *amsvc.ClientWithResponses }

// NewA2A returns the handler for AgentA2A documents. An agent is "direct"
// until a proxy is set (the API answers 404 for it), so the file's proxy block
// decides whether the handler sets or removes the proxy.
func NewA2A(c *amsvc.ClientWithResponses) apply.Handler { return &a2aHandler{c: c} }

func (h *a2aHandler) Kind() string { return apply.KindAgentA2A }

// a2aState is what Plan read, so Apply and the dry run agree on the steps
// without a second round of reads.
type a2aState struct {
	card  *amsvc.AgentCardResponse // nil when the agent has no card source
	proxy *amsvc.A2aProxyDocument  // nil when the agent is direct
	// writeCard, writeProxy and deleteProxy are the steps Apply performs.
	writeCard, writeProxy, deleteProxy bool
	// proxyFirst runs the proxy step before the card step. The server refuses
	// a card URL on another origin while the proxy stores an upstream secret
	// (409), so a file that drops the secret or the proxy must do that first.
	proxyFirst bool
}

func (h *a2aHandler) getCard(ctx context.Context, d apply.Doc) (*amsvc.AgentCardResponse, error) {
	resp, err := h.c.GetAgentCardWithResponse(ctx, d.Owner, &amsvc.GetAgentCardParams{Project: d.Project})
	if err != nil {
		return nil, err
	}
	if isNotFound(resp.HTTPResponse) {
		return nil, nil
	}
	if resp.JSON200 == nil {
		return nil, serverErr(resp.HTTPResponse, firstErr(resp.JSON401, resp.JSON500))
	}
	return resp.JSON200, nil
}

func (h *a2aHandler) getProxy(ctx context.Context, d apply.Doc) (*amsvc.A2aProxyDocument, error) {
	resp, err := h.c.GetA2AProxyWithResponse(ctx, d.Owner, &amsvc.GetA2AProxyParams{Project: d.Project})
	if err != nil {
		return nil, err
	}
	if isNotFound(resp.HTTPResponse) {
		return nil, nil
	}
	if resp.JSON200 == nil {
		return nil, serverErr(resp.HTTPResponse, firstErr(resp.JSON401, resp.JSON500))
	}
	return resp.JSON200, nil
}

// proxyOf returns the A2aProxy spec the file asks for (Expand put it under spec.proxy) and whether it asks for one.
func proxyOf(d apply.Doc) (map[string]any, bool) {
	p, ok := specOf(d)["proxy"].(map[string]any)
	if !ok {
		_, present := specOf(d)["proxy"]
		return map[string]any{}, present
	}
	return p, true
}

// upstreamAuth is the spec's upstream.auth, nil for none.
func upstreamAuth(spec map[string]any) map[string]any {
	up, _ := spec["upstream"].(map[string]any)
	auth, _ := up["auth"].(map[string]any)
	return auth
}

// wantHeader is the upstream auth header the file asks for, "" for none.
func wantHeader(proxy map[string]any) string {
	h, _ := upstreamAuth(proxy)["header"].(string)
	return h
}

// haveHeader is the upstream auth header the server stores, "" for none.
func haveHeader(p *amsvc.A2aProxyDocument) string {
	if p.Spec.Upstream == nil || p.Spec.Upstream.Auth == nil {
		return ""
	}
	return p.Spec.Upstream.Auth.Header
}

// Plan reads the card source and the proxy once. The upstream auth value
// cannot be read back, so the same header counts as unchanged unless resend.
func (h *a2aHandler) Plan(ctx context.Context, d apply.Doc, resend bool) (apply.Change, error) {
	card, err := h.getCard(ctx, d)
	if err != nil {
		return apply.Change{}, err
	}
	have, err := h.getProxy(ctx, d)
	if err != nil {
		return apply.Change{}, err
	}
	st := &a2aState{card: card, proxy: have}
	var fields []string
	url, _ := specOf(d)["cardUrl"].(string)
	if card == nil || card.SourceUrl != url {
		st.writeCard = true
		if card != nil {
			fields = append(fields, "spec.cardUrl")
		}
	}
	proxy, wantProxy := proxyOf(d)
	switch {
	case wantProxy && have == nil:
		st.writeProxy = true
		fields = append(fields, "spec.a2aProxy")
	case wantProxy && wantHeader(proxy) != haveHeader(have), wantProxy && resend:
		st.writeProxy = true
		fields = append(fields, "spec.a2aProxy.spec.upstream.auth")
	case !wantProxy && have != nil:
		st.deleteProxy = true
		fields = append(fields, "spec.a2aProxy")
	}
	dropsSecret := st.deleteProxy || (st.writeProxy && wantHeader(proxy) == "")
	st.proxyFirst = st.writeCard && card != nil && have != nil && dropsSecret
	switch {
	case card == nil:
		return apply.Change{Action: apply.Created, Fields: fields, State: st}, nil
	case len(fields) > 0:
		return apply.Change{Action: apply.Updated, Fields: fields, State: st}, nil
	}
	return apply.Change{Action: apply.Unchanged, State: st}, nil
}

// Apply performs the card step, then the proxy step, or the reverse when the
// proxy step drops a stored secret (see proxyFirst). A failure after the first
// step was saved says so, because the agent is then half-configured.
func (h *a2aHandler) Apply(ctx context.Context, d apply.Doc, ch apply.Change) (apply.Result, error) {
	st, ok := ch.State.(*a2aState)
	if !ok || st == nil {
		return apply.Result{}, fmt.Errorf("AgentA2A %q: change carries no plan state", d.Name)
	}
	if st.proxyFirst {
		if err := h.applyProxy(ctx, d, st); err != nil {
			return apply.Result{}, err
		}
		if err := h.applyCard(ctx, d); err != nil {
			return apply.Result{}, partialA2AFailure(err, "proxy saved, but ", "proxySaved")
		}
		return apply.Result{}, nil
	}
	cardSaved := false
	if st.writeCard {
		if err := h.applyCard(ctx, d); err != nil {
			return apply.Result{}, err
		}
		cardSaved = true
	}
	if err := h.applyProxy(ctx, d, st); err != nil {
		if cardSaved {
			return apply.Result{}, partialA2AFailure(err, "card URL saved, but ", "urlSaved")
		}
		return apply.Result{}, err
	}
	return apply.Result{}, nil
}

// applyCard sets the agent card source to the file's cardUrl.
func (h *a2aHandler) applyCard(ctx context.Context, d apply.Doc) error {
	url, _ := specOf(d)["cardUrl"].(string)
	resp, err := h.c.SetAgentCardSourceWithResponse(ctx, d.Owner, &amsvc.SetAgentCardSourceParams{Project: d.Project}, amsvc.SetAgentCardSourceRequest{Url: url})
	if err != nil {
		return err
	}
	if !is2xx(resp.HTTPResponse) {
		return serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON403, resp.JSON404, resp.JSON409, resp.JSON500))
	}
	return nil
}

func (h *a2aHandler) applyProxy(ctx context.Context, d apply.Doc, st *a2aState) error {
	switch {
	case st.writeProxy:
		proxy, _ := proxyOf(d)
		secret, _ := upstreamAuth(proxy)["value"].(string)
		return redactSecret(h.writeProxy(ctx, d, proxy, st.proxy == nil), secret)
	case st.deleteProxy:
		resp, err := h.c.DeleteA2AProxyWithResponse(ctx, d.Owner, &amsvc.DeleteA2AProxyParams{Project: d.Project})
		if err != nil {
			return err
		}
		if !is2xx(resp.HTTPResponse) && !isNotFound(resp.HTTPResponse) {
			return serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON403, resp.JSON404, resp.JSON500, resp.JSON503))
		}
	}
	return nil
}

// writeProxy creates or replaces the agent's A2aProxy with the file's spec; an absent upstream clears the stored
// credential, and a header without a value keeps it.
func (h *a2aHandler) writeProxy(ctx context.Context, d apply.Doc, spec map[string]any, create bool) error {
	body := map[string]any{
		"apiVersion": apply.APIVersion,
		"kind":       "A2aProxy",
		"metadata": map[string]any{
			"name":        d.Owner,
			"annotations": map[string]any{apply.AnnotationProject: d.Project},
		},
		"spec": withAgent(spec, d.Owner),
	}
	var doc amsvc.A2aProxyDocument
	if err := decodeInto(body, &doc); err != nil {
		return err
	}
	if create {
		resp, err := h.c.CreateA2AProxyWithResponse(ctx, doc)
		if err != nil {
			return err
		}
		if !is2xx(resp.HTTPResponse) {
			return serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON403, resp.JSON404, resp.JSON409, resp.JSON500, resp.JSON503))
		}
		return nil
	}
	resp, err := h.c.UpdateA2AProxyWithResponse(ctx, d.Owner, &amsvc.UpdateA2AProxyParams{Project: d.Project}, doc)
	if err != nil {
		return err
	}
	if !is2xx(resp.HTTPResponse) {
		return serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON403, resp.JSON404, resp.JSON409, resp.JSON500, resp.JSON503))
	}
	return nil
}

// withAgent is a copy of spec naming agent, which the server requires and the file leaves to the Agent.
func withAgent(spec map[string]any, agent string) map[string]any {
	out := make(map[string]any, len(spec)+1)
	for k, v := range spec {
		out[k] = v
	}
	out["agent"] = agent
	return out
}

// partialA2AFailure marks err as a failure after the first step was saved,
// prefixing its message and setting flag in AdditionalData. A CLIError keeps
// its code and status and carries the prefix in Message, which is what the
// renderer prints; any other error is wrapped.
func partialA2AFailure(err error, prefix, flag string) error {
	var ce clierr.CLIError
	if !errors.As(err, &ce) {
		return fmt.Errorf("%s%w", prefix, err)
	}
	data := make(map[string]any, len(ce.AdditionalData)+1)
	for k, v := range ce.AdditionalData {
		data[k] = v
	}
	data[flag] = true
	ce.AdditionalData = data
	ce.Message = prefix + ce.Message
	return ce
}

// redactSecret replaces the upstream auth value in err's text with ***, in case
// the server echoes the submitted header value back in an error.
func redactSecret(err error, secret string) error {
	if err == nil || secret == "" {
		return err
	}
	var ce clierr.CLIError
	if errors.As(err, &ce) {
		ce.Message = strings.ReplaceAll(ce.Message, secret, "***")
		if ce.Reason != nil {
			r := strings.ReplaceAll(*ce.Reason, secret, "***")
			ce.Reason = &r
		}
		return ce
	}
	if strings.Contains(err.Error(), secret) {
		return errors.New(strings.ReplaceAll(err.Error(), secret, "***"))
	}
	return err
}

// Delete removes the proxy (when there is one) and then the card source. A
// dry run only reports whether a card source exists.
func (h *a2aHandler) Delete(ctx context.Context, d apply.Doc, dryRun bool) (apply.Action, error) {
	if dryRun {
		card, err := h.getCard(ctx, d)
		if err != nil {
			return "", err
		}
		if card == nil {
			return apply.Absent, nil
		}
		return apply.Deleted, nil
	}
	removed := false
	have, err := h.getProxy(ctx, d)
	if err != nil {
		return "", err
	}
	if have != nil {
		resp, err := h.c.DeleteA2AProxyWithResponse(ctx, d.Owner, &amsvc.DeleteA2AProxyParams{Project: d.Project})
		if err != nil {
			return "", err
		}
		switch {
		case is2xx(resp.HTTPResponse):
			removed = true
		case !isNotFound(resp.HTTPResponse):
			return "", serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON403, resp.JSON404, resp.JSON500, resp.JSON503))
		}
	}
	resp, err := h.c.DeleteAgentCardSourceWithResponse(ctx, d.Owner, &amsvc.DeleteAgentCardSourceParams{Project: d.Project})
	if err != nil {
		return "", err
	}
	switch {
	case is2xx(resp.HTTPResponse):
		removed = true
	case !isNotFound(resp.HTTPResponse):
		return "", serverErr(resp.HTTPResponse, firstErr(resp.JSON400, resp.JSON403, resp.JSON404, resp.JSON500, resp.JSON503))
	}
	if !removed {
		return apply.Absent, nil
	}
	return apply.Deleted, nil
}

// Settle waits for the card to be fetched and, when the agent is proxied, for
// the proxy to reach a final deployment status. UNDEPLOYED counts as settled:
// an environment with no ingress gateway never deploys it. DEPLOYED with a
// reason is a redeploy the server gave up on (gwmodels.UserStatusOf): the
// gateway still serves the previous deployment, so the write failed. A
// successful deploy clears the reason (the DEPLOYED ack and a new deploy both
// reset it).
func (h *a2aHandler) Settle(ctx context.Context, d apply.Doc) (apply.Settled, error) {
	card, err := h.getCard(ctx, d)
	if err != nil || card == nil {
		return apply.Settled{}, err
	}
	switch card.Status {
	case amsvc.AgentCardResponseStatusFailed:
		return apply.Settled{Done: true, Failed: true, Detail: card.LastError}, nil
	case amsvc.AgentCardResponseStatusFetched:
	default:
		return apply.Settled{}, nil
	}
	px, err := h.getProxy(ctx, d)
	if err != nil {
		return apply.Settled{}, err
	}
	if px == nil {
		return apply.Settled{Done: true}, nil
	}
	if px.Status == nil || px.Status.State == nil {
		return apply.Settled{}, nil
	}
	reason := ""
	if px.Status.Reason != nil {
		reason = *px.Status.Reason
	}
	switch *px.Status.State {
	case amsvc.A2aProxyStatusStateDEPLOYED:
		if reason != "" {
			return apply.Settled{Done: true, Failed: true, Detail: reason}, nil
		}
		return apply.Settled{Done: true}, nil
	case amsvc.A2aProxyStatusStateUNDEPLOYED:
		return apply.Settled{Done: true}, nil
	case amsvc.A2aProxyStatusStateFAILED:
		return apply.Settled{Done: true, Failed: true, Detail: reason}, nil
	}
	return apply.Settled{}, nil
}
