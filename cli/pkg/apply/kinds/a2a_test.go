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
	"reflect"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

const a2aURL = "https://agent.example.com/card.json"

func a2aDoc(spec map[string]any) apply.Doc {
	return apply.Doc{Kind: apply.KindAgentA2A, Name: "triage-bot", Owner: "triage-bot", Project: "triage",
		Body: map[string]any{"spec": spec}}
}

func cardBody(url, status, lastErr string) map[string]any {
	return map[string]any{"source": "external", "sourceUrl": url, "status": status, "lastError": lastErr}
}

func proxyBody(header, status, reason string) map[string]any {
	spec := map[string]any{"agent": "triage-bot"}
	if header != "" {
		spec["upstream"] = map[string]any{"auth": map[string]any{"header": header}}
	}
	st := map[string]any{"gatewayUrl": "https://gw", "state": status}
	if reason != "" {
		st["reason"] = reason
	}
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "A2aProxy",
		"metadata": map[string]any{"name": "triage-bot"}, "spec": spec, "status": st,
	}
}

// a2aProxyDoc is the A2aProxy document apply sends for triage-bot with spec.upstream.auth, nil for none.
func a2aProxyDoc(auth map[string]any) map[string]any {
	spec := map[string]any{"agent": "triage-bot"}
	if auth != nil {
		spec["upstream"] = map[string]any{"auth": auth}
	}
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "A2aProxy",
		"metadata": map[string]any{"name": "triage-bot", "annotations": map[string]any{"ai-control-plane.choreolabs.com/project-id": "triage"}},
		"spec":     spec,
	}
}

const (
	cardKey   = "GET /agents/triage-bot/agent-card"
	srcKey    = "PUT /agents/triage-bot/agent-card/source"
	srcDel    = "DELETE /agents/triage-bot/agent-card/source"
	proxyGet  = "GET /a2a-proxies/triage-bot"
	proxyPost = "POST /a2a-proxies"
	proxyPut  = "PUT /a2a-proxies/triage-bot"
	proxyDel  = "DELETE /a2a-proxies/triage-bot"
)

func planApply(t *testing.T, h apply.Handler, d apply.Doc, resend bool) (apply.Change, apply.Result, error) {
	t.Helper()
	ch, err := h.Plan(context.Background(), d, resend)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if ch.Action != apply.Created && ch.Action != apply.Updated {
		return ch, apply.Result{}, nil
	}
	res, err := h.Apply(context.Background(), d, ch)
	return ch, res, err
}

func TestA2ACreateDirect(t *testing.T) {
	var put map[string]any
	c, s := newServer(t, map[string]route{
		cardKey:  {status: 404, body: map[string]any{"code": "X", "message": "none"}},
		proxyGet: {status: 404, body: map[string]any{"code": "X", "message": "none"}},
		srcKey:   {status: 202, capture: &put},
	})
	ch, _, err := planApply(t, NewA2A(c), a2aDoc(map[string]any{"cardUrl": a2aURL}), false)
	if err != nil || ch.Action != apply.Created {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if !reflect.DeepEqual(put, map[string]any{"url": a2aURL}) {
		t.Errorf("source body = %v", put)
	}
	if s.count(proxyPost) != 0 || s.count(proxyDel) != 0 {
		t.Error("direct agent must not write the proxy")
	}
}

func TestA2ACreateProxied(t *testing.T) {
	var put map[string]any
	c, _ := newServer(t, map[string]route{
		cardKey:   {status: 404, body: map[string]any{"code": "X", "message": "none"}},
		proxyGet:  {status: 404, body: map[string]any{"code": "X", "message": "none"}},
		srcKey:    {status: 202},
		proxyPost: {status: 201, body: proxyBody("", "DEPLOYING", ""), capture: &put},
	})
	d := a2aDoc(map[string]any{"cardUrl": a2aURL, "proxy": map[string]any{"upstream": map[string]any{"auth": map[string]any{"header": "X-Agent-Key", "value": "s3cret"}}}})
	ch, _, err := planApply(t, NewA2A(c), d, false)
	if err != nil || ch.Action != apply.Created {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	want := a2aProxyDoc(map[string]any{"header": "X-Agent-Key", "value": "s3cret"})
	if !reflect.DeepEqual(put, want) {
		t.Errorf("proxy body = %v", put)
	}
	for _, f := range ch.Fields {
		if strings.Contains(f, "s3cret") {
			t.Error("secret leaked into fields")
		}
	}
}

func TestA2ACreateProxiedOrder(t *testing.T) {
	c, s := newServer(t, map[string]route{
		cardKey:   {status: 404, body: map[string]any{"code": "X", "message": "none"}},
		proxyGet:  {status: 404, body: map[string]any{"code": "X", "message": "none"}},
		srcKey:    {status: 202},
		proxyPost: {status: 201, body: proxyBody("", "DEPLOYING", "")},
	})
	d := a2aDoc(map[string]any{"cardUrl": a2aURL, "proxy": map[string]any{}})
	if _, _, err := planApply(t, NewA2A(c), d, false); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s.writes(), []string{srcKey, proxyPost}) {
		t.Errorf("write order = %v", s.writes())
	}
}

func TestA2AUnchangedWithSecret(t *testing.T) {
	routes := map[string]route{
		cardKey:  {status: 200, body: cardBody(a2aURL, "fetched", "")},
		proxyGet: {status: 200, body: proxyBody("X-Agent-Key", "DEPLOYED", "")},
		proxyPut: {status: 200, body: proxyBody("", "DEPLOYING", "")},
	}
	c, s := newServer(t, routes)
	d := a2aDoc(map[string]any{"cardUrl": a2aURL, "proxy": map[string]any{"upstream": map[string]any{"auth": map[string]any{"header": "X-Agent-Key", "value": "s3cret"}}}})
	h := NewA2A(c)
	ch, _, err := planApply(t, h, d, false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if s.count(proxyPut) != 0 {
		t.Error("unchanged must not write")
	}
	ch, _, err = planApply(t, h, d, true)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.a2aProxy.spec.upstream.auth"}) {
		t.Fatalf("resend change = %+v, err = %v", ch, err)
	}
	if s.count(proxyPut) != 1 || s.count(srcKey) != 0 {
		t.Errorf("resend: proxy puts = %d, source puts = %d", s.count(proxyPut), s.count(srcKey))
	}
}

func TestA2ACardURLChanged(t *testing.T) {
	var put map[string]any
	c, _ := newServer(t, map[string]route{
		cardKey:  {status: 200, body: cardBody("https://old", "fetched", "")},
		proxyGet: {status: 404, body: map[string]any{"code": "X", "message": "none"}},
		srcKey:   {status: 202, capture: &put},
	})
	ch, _, err := planApply(t, NewA2A(c), a2aDoc(map[string]any{"cardUrl": a2aURL}), false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.cardUrl"}) {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if put["url"] != a2aURL {
		t.Errorf("body = %v", put)
	}
}

func TestA2ASwitchToDirect(t *testing.T) {
	c, s := newServer(t, map[string]route{
		cardKey:  {status: 200, body: cardBody(a2aURL, "fetched", "")},
		proxyGet: {status: 200, body: proxyBody("", "DEPLOYED", "")},
		proxyDel: {status: 204},
	})
	ch, _, err := planApply(t, NewA2A(c), a2aDoc(map[string]any{"cardUrl": a2aURL}), false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.a2aProxy"}) {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if s.count(proxyDel) != 1 || s.count(srcKey) != 0 || s.count(srcDel) != 0 || s.count(proxyPut) != 0 {
		t.Error("only DELETE /a2a-proxy expected")
	}
}

func TestA2AProxyAbsentHeaderClears(t *testing.T) {
	var put map[string]any
	c, _ := newServer(t, map[string]route{
		cardKey:  {status: 200, body: cardBody(a2aURL, "fetched", "")},
		proxyGet: {status: 200, body: proxyBody("X-Agent-Key", "DEPLOYED", "")},
		proxyPut: {status: 200, body: proxyBody("", "DEPLOYING", ""), capture: &put},
	})
	ch, _, err := planApply(t, NewA2A(c), a2aDoc(map[string]any{"cardUrl": a2aURL, "proxy": map[string]any{}}), false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.a2aProxy.spec.upstream.auth"}) {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if want := a2aProxyDoc(nil); !reflect.DeepEqual(put, want) {
		t.Errorf("body = %v, want %v", put, want)
	}
}

func TestA2AProxyFailsAfterCardSaved(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		cardKey:   {status: 404, body: map[string]any{"code": "X", "message": "none"}},
		proxyGet:  {status: 404, body: map[string]any{"code": "X", "message": "none"}},
		srcKey:    {status: 202},
		proxyPost: {status: 400, body: map[string]any{"code": "BAD", "message": "header not allowed"}},
	})
	d := a2aDoc(map[string]any{"cardUrl": a2aURL, "proxy": map[string]any{"upstream": map[string]any{"auth": map[string]any{"header": "Host", "value": "s3cret"}}}})
	_, res, err := planApply(t, NewA2A(c), d, false)
	var ce clierr.CLIError
	if !errors.As(err, &ce) || !strings.HasPrefix(ce.Message, "card URL saved, but ") {
		t.Fatalf("err = %v", err)
	}
	if strings.Count(err.Error(), "header not allowed") != 1 || ce.Code != "BAD" || ce.AdditionalData["urlSaved"] != true {
		t.Errorf("error = %+v", ce)
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Error("secret in error")
	}
	if res.Detail != "" {
		t.Errorf("result = %+v", res)
	}
}

func TestA2ADelete(t *testing.T) {
	c, s := newServer(t, map[string]route{
		cardKey:  {status: 200, body: cardBody(a2aURL, "fetched", "")},
		proxyGet: {status: 200, body: proxyBody("", "DEPLOYED", "")},
		proxyDel: {status: 204},
		srcDel:   {status: 202},
	})
	h := NewA2A(c)
	d := a2aDoc(map[string]any{"cardUrl": a2aURL})
	if act, err := h.Delete(context.Background(), d, true); err != nil || act != apply.Deleted {
		t.Fatalf("dry run = %v, %v", act, err)
	}
	if len(s.writes()) != 0 {
		t.Fatalf("dry run wrote: %v", s.writes())
	}
	if act, err := h.Delete(context.Background(), d, false); err != nil || act != apply.Deleted {
		t.Fatalf("delete = %v, %v", act, err)
	}
	if !reflect.DeepEqual(s.writes(), []string{proxyDel, srcDel}) {
		t.Errorf("order = %v", s.writes())
	}
}

func TestA2ADeleteAbsent(t *testing.T) {
	nf := map[string]any{"code": "X", "message": "none"}
	c, _ := newServer(t, map[string]route{
		cardKey:  {status: 404, body: nf},
		proxyGet: {status: 404, body: nf},
		srcDel:   {status: 404, body: nf},
	})
	h := NewA2A(c)
	d := a2aDoc(map[string]any{"cardUrl": a2aURL})
	if act, err := h.Delete(context.Background(), d, true); err != nil || act != apply.Absent {
		t.Fatalf("dry run = %v, %v", act, err)
	}
	if act, err := h.Delete(context.Background(), d, false); err != nil || act != apply.Absent {
		t.Fatalf("delete = %v, %v", act, err)
	}
}

func TestA2ASettle(t *testing.T) {
	nf := map[string]any{"code": "X", "message": "none"}
	cases := []struct {
		name  string
		card  map[string]any
		proxy route
		want  apply.Settled
	}{
		{"card pending", cardBody(a2aURL, "pending", ""), route{status: 404, body: nf}, apply.Settled{}},
		{"direct fetched", cardBody(a2aURL, "fetched", ""), route{status: 404, body: nf}, apply.Settled{Done: true}},
		{"proxy deployed", cardBody(a2aURL, "fetched", ""), route{status: 200, body: proxyBody("", "DEPLOYED", "")}, apply.Settled{Done: true}},
		{"proxy undeployed", cardBody(a2aURL, "fetched", ""), route{status: 200, body: proxyBody("", "UNDEPLOYED", "no gateway in this environment")}, apply.Settled{Done: true}},
		{"proxy deploying", cardBody(a2aURL, "fetched", ""), route{status: 200, body: proxyBody("", "DEPLOYING", "")}, apply.Settled{}},
		{"proxy redeploy given up", cardBody(a2aURL, "fetched", ""), route{status: 200, body: proxyBody("", "DEPLOYED", "upstream rejected the credential")}, apply.Settled{Done: true, Failed: true, Detail: "upstream rejected the credential"}},
		{"proxy failed", cardBody(a2aURL, "fetched", ""), route{status: 200, body: proxyBody("", "FAILED", "GATEWAY_REJECTED")}, apply.Settled{Done: true, Failed: true, Detail: "GATEWAY_REJECTED"}},
		{"card failed", cardBody(a2aURL, "failed", "connection refused"), route{status: 404, body: nf}, apply.Settled{Done: true, Failed: true, Detail: "connection refused"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newServer(t, map[string]route{
				cardKey:  {status: 200, body: tc.card},
				proxyGet: tc.proxy,
			})
			got, err := NewA2A(c).Settle(context.Background(), a2aDoc(map[string]any{"cardUrl": a2aURL}))
			if err != nil || got != tc.want {
				t.Errorf("settled = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

func TestA2AProxyErrorRedactsSecret(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		cardKey:   {status: 200, body: cardBody(a2aURL, "fetched", "")},
		proxyGet:  {status: 404, body: map[string]any{"code": "X", "message": "none"}},
		proxyPost: {status: 400, body: map[string]any{"code": "BAD", "message": "invalid value s3cret-value for header", "reason": "got s3cret-value"}},
	})
	d := a2aDoc(map[string]any{"cardUrl": a2aURL, "proxy": map[string]any{"upstream": map[string]any{"auth": map[string]any{"header": "X-K", "value": "s3cret-value"}}}})
	_, _, err := planApply(t, NewA2A(c), d, false)
	if err == nil {
		t.Fatal("want error")
	}
	var ce clierr.CLIError
	if !errors.As(err, &ce) || strings.Contains(ce.Message, "s3cret-value") || strings.Contains(err.Error(), "s3cret-value") ||
		(ce.Reason != nil && strings.Contains(*ce.Reason, "s3cret-value")) {
		t.Errorf("secret leaked: %+v", ce)
	}
	if !strings.Contains(ce.Message, "***") {
		t.Errorf("message = %q", ce.Message)
	}
}

func TestA2AHeaderWithoutValueOmitsValue(t *testing.T) {
	var put map[string]any
	c, _ := newServer(t, map[string]route{
		cardKey:   {status: 200, body: cardBody(a2aURL, "fetched", "")},
		proxyGet:  {status: 404, body: map[string]any{"code": "X", "message": "none"}},
		proxyPost: {status: 201, body: proxyBody("", "DEPLOYING", ""), capture: &put},
	})
	d := a2aDoc(map[string]any{"cardUrl": a2aURL, "proxy": map[string]any{"upstream": map[string]any{"auth": map[string]any{"header": "X-Agent-Key"}}}})
	if _, _, err := planApply(t, NewA2A(c), d, false); err != nil {
		t.Fatal(err)
	}
	want := a2aProxyDoc(map[string]any{"header": "X-Agent-Key"})
	if !reflect.DeepEqual(put, want) {
		t.Errorf("body = %v, want %v", put, want)
	}
}

func TestA2AOriginChangeRemovesAuthBeforeCard(t *testing.T) {
	c, s := newServer(t, map[string]route{
		cardKey:  {status: 200, body: cardBody("https://old.example.com/card.json", "fetched", "")},
		proxyGet: {status: 200, body: proxyBody("X-Agent-Key", "DEPLOYED", "")},
		proxyPut: {status: 200, body: proxyBody("", "DEPLOYING", "")},
		srcKey:   {status: 202},
	})
	d := a2aDoc(map[string]any{"cardUrl": a2aURL, "proxy": map[string]any{}})
	ch, _, err := planApply(t, NewA2A(c), d, false)
	if err != nil || ch.Action != apply.Updated {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if !reflect.DeepEqual(s.writes(), []string{proxyPut, srcKey}) {
		t.Errorf("write order = %v", s.writes())
	}
}

func TestA2AOriginChangeRemovesProxyBeforeCard(t *testing.T) {
	c, s := newServer(t, map[string]route{
		cardKey:  {status: 200, body: cardBody("https://old.example.com/card.json", "fetched", "")},
		proxyGet: {status: 200, body: proxyBody("X-Agent-Key", "DEPLOYED", "")},
		proxyDel: {status: 204},
		srcKey:   {status: 202},
	})
	ch, _, err := planApply(t, NewA2A(c), a2aDoc(map[string]any{"cardUrl": a2aURL}), false)
	if err != nil || ch.Action != apply.Updated {
		t.Fatalf("change = %+v, err = %v", ch, err)
	}
	if !reflect.DeepEqual(s.writes(), []string{proxyDel, srcKey}) {
		t.Errorf("write order = %v", s.writes())
	}
}

func TestA2ACardFailsAfterAuthRemoved(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		cardKey:  {status: 200, body: cardBody("https://old.example.com/card.json", "fetched", "")},
		proxyGet: {status: 200, body: proxyBody("X-Agent-Key", "DEPLOYED", "")},
		proxyPut: {status: 200, body: proxyBody("", "DEPLOYING", "")},
		srcKey:   {status: 400, body: map[string]any{"code": "BAD", "message": "bad card URL"}},
	})
	d := a2aDoc(map[string]any{"cardUrl": a2aURL, "proxy": map[string]any{}})
	_, _, err := planApply(t, NewA2A(c), d, false)
	var ce clierr.CLIError
	if !errors.As(err, &ce) || ce.Message != "proxy saved, but bad card URL" || ce.AdditionalData["proxySaved"] != true {
		t.Fatalf("err = %+v", err)
	}
}

func TestA2AKeepsCardFirstWhenAuthKept(t *testing.T) {
	c, s := newServer(t, map[string]route{
		cardKey:  {status: 200, body: cardBody("https://old.example.com/card.json", "fetched", "")},
		proxyGet: {status: 200, body: proxyBody("", "DEPLOYED", "")},
		proxyPut: {status: 200, body: proxyBody("", "DEPLOYING", "")},
		srcKey:   {status: 202},
	})
	d := a2aDoc(map[string]any{"cardUrl": a2aURL, "proxy": map[string]any{"upstream": map[string]any{"auth": map[string]any{"header": "X-K", "value": "v"}}}})
	if _, _, err := planApply(t, NewA2A(c), d, false); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s.writes(), []string{srcKey, proxyPut}) {
		t.Errorf("write order = %v", s.writes())
	}
}
