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
	"reflect"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

func agentSpec(labels map[string]any) map[string]any {
	return map[string]any{
		"displayName":  "Triage Bot",
		"provisioning": map[string]any{"type": "external"},
		"agentType":    map[string]any{"type": "external-agent-api"},
		"labels":       labels,
	}
}

func agentDoc(spec map[string]any) map[string]any {
	return map[string]any{
		"apiVersion": apply.APIVersion,
		"kind":       "Agent",
		"metadata": map[string]any{
			"name":        "triage-bot",
			"annotations": map[string]any{apply.AnnotationProject: "triage"},
		},
		"spec": spec,
	}
}

func agentDocFor(spec map[string]any) apply.Doc {
	return apply.Doc{Kind: apply.KindAgent, Name: "triage-bot", Project: "triage", Body: agentDoc(spec)}
}

func TestAgentCreateWhenAbsent(t *testing.T) {
	var posted map[string]any
	c, s := newServer(t, map[string]route{
		"GET /agents/triage-bot": {status: 404, body: map[string]any{"code": "NOT_FOUND", "message": "no"}},
		"POST /agents":           {status: 202, body: agentDoc(agentSpec(nil)), capture: &posted},
	})
	h := NewAgent(c)
	d := agentDocFor(agentSpec(map[string]any{"team": "a"}))
	// The file carries no annotations; only Doc.Project (from --project) is set.
	d.Body = map[string]any{
		"apiVersion": apply.APIVersion, "kind": "Agent",
		"metadata": map[string]any{"name": "triage-bot"},
		"spec":     agentSpec(map[string]any{"team": "a"}),
	}
	ch, err := h.Plan(context.Background(), d, false)
	if err != nil || ch.Action != apply.Created {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	if _, err := h.Apply(context.Background(), d, ch); err != nil {
		t.Fatal(err)
	}
	if s.count("POST /agents") != 1 || posted["kind"] != "Agent" {
		t.Fatalf("post count %d body %v", s.count("POST /agents"), posted)
	}
	pspec, _ := posted["spec"].(map[string]any)
	prov, _ := pspec["provisioning"].(map[string]any)
	atype, _ := pspec["agentType"].(map[string]any)
	if prov["type"] != "external" || atype["type"] != "external-agent-api" {
		t.Fatalf("provisioning %v agentType %v: external agents are external-agent-api", prov, atype)
	}
	meta, _ := posted["metadata"].(map[string]any)
	ann, _ := meta["annotations"].(map[string]any)
	if meta["name"] != "triage-bot" || ann[apply.AnnotationProject] != "triage" {
		t.Fatalf("metadata = %v", meta)
	}
	if _, ok := d.Body["metadata"].(map[string]any)["annotations"]; ok {
		t.Fatal("Doc.Body was mutated")
	}
}

func TestAgentUnchanged(t *testing.T) {
	c, s := newServer(t, map[string]route{
		"GET /agents/triage-bot": {status: 200, body: agentDoc(agentSpec(map[string]any{"team": "a"}))},
	})
	ch, err := NewAgent(c).Plan(context.Background(), agentDocFor(agentSpec(map[string]any{"team": "a"})), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	if s.count("PUT /agents/triage-bot") != 0 {
		t.Fatal("unexpected PUT")
	}
}

func TestAgentUpdateLabels(t *testing.T) {
	var put map[string]any
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot": {status: 200, body: agentDoc(agentSpec(map[string]any{"team": "a"}))},
		"PUT /agents/triage-bot": {status: 200, body: agentDoc(agentSpec(nil)), capture: &put},
	})
	h := NewAgent(c)
	d := agentDocFor(agentSpec(map[string]any{"team": "b"}))
	ch, err := h.Plan(context.Background(), d, false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.labels.team"}) {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	if _, err := h.Apply(context.Background(), d, ch); err != nil {
		t.Fatal(err)
	}
	spec, _ := put["spec"].(map[string]any)
	labels, _ := spec["labels"].(map[string]any)
	if put["kind"] != "Agent" || labels["team"] != "b" {
		t.Fatalf("put body %v", put)
	}
}

func TestAgentImmutableField(t *testing.T) {
	c, s := newServer(t, map[string]route{
		"GET /agents/triage-bot": {status: 200, body: agentDoc(agentSpec(nil))},
	})
	spec := agentSpec(nil)
	spec["provisioning"] = map[string]any{"type": "internal"}
	_, err := NewAgent(c).Plan(context.Background(), agentDocFor(spec), false)
	var ce clierr.CLIError
	if !asCLI(err, &ce) || ce.Code != clierr.Validation {
		t.Fatalf("err = %v", err)
	}
	if s.count("PUT /agents/triage-bot") != 0 {
		t.Fatal("unexpected PUT")
	}
}

func TestAgentDelete(t *testing.T) {
	c, _ := newServer(t, map[string]route{"DELETE /agents/triage-bot": {status: 204}})
	act, err := NewAgent(c).Delete(context.Background(), agentDocFor(agentSpec(nil)), false)
	if err != nil || act != apply.Deleted {
		t.Fatalf("delete = %v, %v", act, err)
	}
	c, _ = newServer(t, map[string]route{"DELETE /agents/triage-bot": {status: 404, body: map[string]any{"code": "NOT_FOUND", "message": "no"}}})
	act, err = NewAgent(c).Delete(context.Background(), agentDocFor(agentSpec(nil)), false)
	if err != nil || act != apply.Absent {
		t.Fatalf("delete = %v, %v", act, err)
	}
}

func TestServerErr501(t *testing.T) {
	c, _ := newServer(t, map[string]route{"GET /agents/triage-bot": {status: 501, body: map[string]any{"code": "module_disabled", "message": "off"}}})
	_, err := NewAgent(c).Plan(context.Background(), agentDocFor(agentSpec(nil)), false)
	var ce clierr.CLIError
	if !asCLI(err, &ce) || ce.Code != clierr.FeatureUnavailable {
		t.Fatalf("err = %v", err)
	}
}

func TestAgentDeleteDryRun(t *testing.T) {
	c, s := newServer(t, map[string]route{"GET /agents/triage-bot": {status: 200, body: agentDoc(agentSpec(nil))}})
	act, err := NewAgent(c).Delete(context.Background(), agentDocFor(agentSpec(nil)), true)
	if err != nil || act != apply.WouldDelete || s.count("DELETE /agents/triage-bot") != 0 {
		t.Fatalf("delete = %v, %v", act, err)
	}
	c, _ = newServer(t, map[string]route{"GET /agents/triage-bot": {status: 404, body: map[string]any{"code": "NOT_FOUND", "message": "no"}}})
	act, err = NewAgent(c).Delete(context.Background(), agentDocFor(agentSpec(nil)), true)
	if err != nil || act != apply.Absent {
		t.Fatalf("delete = %v, %v", act, err)
	}
}

func TestAgentRemovedLabelIsUpdate(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot": {status: 200, body: agentDoc(agentSpec(map[string]any{"team": "a", "tier": "gold"}))},
	})
	h := NewAgent(c)
	ch, err := h.Plan(context.Background(), agentDocFor(agentSpec(map[string]any{"team": "a"})), false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.labels"}) {
		t.Fatalf("a label only the server has must update: %+v, %v", ch, err)
	}
	ch, err = h.Plan(context.Background(), agentDocFor(agentSpec(map[string]any{})), false)
	if err != nil || ch.Action != apply.Updated {
		t.Fatalf("empty labels must clear server labels: %+v, %v", ch, err)
	}
	// A file that does not mention labels leaves them alone.
	spec := agentSpec(nil)
	delete(spec, "labels")
	ch, err = h.Plan(context.Background(), agentDocFor(spec), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("no labels in the file must be unchanged: %+v, %v", ch, err)
	}
}

// serverAgent is what GET returns for agentSpec: no subType, and no
// description or labels when they are empty.
func serverAgent(mut func(spec map[string]any)) map[string]any {
	spec := agentSpec(nil)
	delete(spec, "labels")
	if mut != nil {
		mut(spec)
	}
	return agentDoc(spec)
}

func TestAgentSubTypeIsNotDrift(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot": {status: 200, body: serverAgent(nil)},
	})
	spec := agentSpec(nil)
	delete(spec, "labels")
	spec["agentType"] = map[string]any{"type": "external-agent-api", "subType": "a2a-agent"}
	ch, err := NewAgent(c).Plan(context.Background(), agentDocFor(spec), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
}

func TestAgentTypeChangeIsRefused(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot": {status: 200, body: serverAgent(nil)},
	})
	spec := agentSpec(nil)
	spec["agentType"] = map[string]any{"type": "agent-api"}
	_, err := NewAgent(c).Plan(context.Background(), agentDocFor(spec), false)
	var ce clierr.CLIError
	if !asCLI(err, &ce) || ce.Code != clierr.Validation || !strings.Contains(ce.Message, "spec.agentType.type") {
		t.Fatalf("err = %v", err)
	}
}

func TestAgentClearedDescriptionIsUnchanged(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot": {status: 200, body: serverAgent(nil)},
	})
	spec := agentSpec(nil)
	spec["description"] = ""
	ch, err := NewAgent(c).Plan(context.Background(), agentDocFor(spec), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	c, _ = newServer(t, map[string]route{
		"GET /agents/triage-bot": {status: 200, body: serverAgent(func(s map[string]any) { s["description"] = "old" })},
	})
	ch, err = NewAgent(c).Plan(context.Background(), agentDocFor(spec), false)
	if err != nil || ch.Action != apply.Updated || !reflect.DeepEqual(ch.Fields, []string{"spec.description"}) {
		t.Fatalf("clearing a description must update: %+v, %v", ch, err)
	}
}

func TestAgentEmptyLabelsMatchNone(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot": {status: 200, body: serverAgent(nil)},
	})
	ch, err := NewAgent(c).Plan(context.Background(), agentDocFor(agentSpec(map[string]any{})), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
}

// A present immutable field that is not a mapping with a string type is
// refused even when nothing else changed; an absent one stays unmanaged.
func TestAgentMalformedImmutableFieldIsRefused(t *testing.T) {
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot": {status: 200, body: serverAgent(nil)},
	})
	for field, val := range map[string]any{
		"agentType":    "external-agent-api",
		"provisioning": map[string]any{"type": 3},
	} {
		spec := agentSpec(nil)
		delete(spec, "labels")
		spec[field] = val
		for _, resend := range []bool{false, true} {
			_, err := NewAgent(c).Plan(context.Background(), agentDocFor(spec), resend)
			var ce clierr.CLIError
			if !asCLI(err, &ce) || ce.Code != clierr.Validation || !strings.Contains(ce.Message, "spec."+field) {
				t.Errorf("%s resend=%v: err = %v", field, resend, err)
			}
		}
	}
	spec := agentSpec(nil)
	delete(spec, "labels")
	delete(spec, "agentType")
	delete(spec, "provisioning")
	ch, err := NewAgent(c).Plan(context.Background(), agentDocFor(spec), false)
	if err != nil || ch.Action != apply.Unchanged {
		t.Fatalf("absent fields: plan = %+v, %v", ch, err)
	}
}

// A file that omits provisioning and agentType leaves them unmanaged: the PUT
// carries the stored types, never an empty type the server would refuse as a
// change.
func TestAgentUpdateKeepsOmittedImmutableTypes(t *testing.T) {
	var put map[string]any
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot": {status: 200, body: agentDoc(agentSpec(nil))},
		"PUT /agents/triage-bot": {status: 200, body: agentDoc(agentSpec(nil)), capture: &put},
	})
	h := NewAgent(c)
	d := agentDocFor(map[string]any{"displayName": "Renamed Bot"})
	ch, err := h.Plan(context.Background(), d, false)
	if err != nil || ch.Action != apply.Updated {
		t.Fatalf("plan = %+v, %v", ch, err)
	}
	if _, err := h.Apply(context.Background(), d, ch); err != nil {
		t.Fatal(err)
	}
	spec, _ := put["spec"].(map[string]any)
	prov, _ := spec["provisioning"].(map[string]any)
	atype, _ := spec["agentType"].(map[string]any)
	if prov["type"] != "external" || atype["type"] != "external-agent-api" || spec["displayName"] != "Renamed Bot" {
		t.Fatalf("put spec %v: want the stored types and the new display name", spec)
	}
}

// Apply without Plan's state reads the stored types itself.
func TestAgentUpdateReadsStoredTypesWithoutPlan(t *testing.T) {
	var put map[string]any
	c, _ := newServer(t, map[string]route{
		"GET /agents/triage-bot": {status: 200, body: agentDoc(agentSpec(nil))},
		"PUT /agents/triage-bot": {status: 200, body: agentDoc(agentSpec(nil)), capture: &put},
	})
	d := agentDocFor(map[string]any{"displayName": "Renamed Bot"})
	if _, err := NewAgent(c).Apply(context.Background(), d, apply.Change{Action: apply.Updated}); err != nil {
		t.Fatal(err)
	}
	spec, _ := put["spec"].(map[string]any)
	prov, _ := spec["provisioning"].(map[string]any)
	if prov["type"] != "external" {
		t.Fatalf("put spec %v", spec)
	}

	gone, s := newServer(t, map[string]route{
		"GET /agents/triage-bot": {status: 404, body: map[string]any{"code": "NOT_FOUND", "message": "no"}},
	})
	_, err := NewAgent(gone).Apply(context.Background(), d, apply.Change{Action: apply.Updated})
	var ce clierr.CLIError
	if !asCLI(err, &ce) || ce.Code != clierr.NotFound || s.count("PUT /agents/triage-bot") != 0 {
		t.Fatalf("err = %v, puts %d", err, s.count("PUT /agents/triage-bot"))
	}
}
