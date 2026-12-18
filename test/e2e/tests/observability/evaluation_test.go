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

// An admin writes a custom code evaluator, a monitor that uses it beside a
// built-in, and the judge connection. No run is scored: the stack runs no
// evaluation runner.

package observabilitytests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"github.com/google/uuid"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
	agentops "github.com/wso2/agent-manager/test/e2e/operations/agent"
)

const apiVersion = "ai-control-plane.choreolabs.com/v1"

func evaluators(f string, a ...any) string {
	return framework.API(nil, "/observability/evaluators"+f, a...)
}

func spec(o framework.Obj) framework.Obj { return o["spec"].(map[string]any) }

// edited is doc as a client sends it back: without its status, with change laid over its spec.
func edited(doc framework.Obj, change framework.Obj) framework.Obj {
	delete(doc, "status")
	for k, v := range change {
		spec(doc)[k] = v
	}
	return doc
}

var _ = Describe("Evaluation settings", Label("observability", "evaluation"), Ordered, func() {
	proj := framework.E2ESharedProjectName
	var agentName, evaluator, monitor string
	monitors := func(f string, a ...any) string {
		return framework.API(nil, "/observability/agents/%s/monitors%s?project=%s",
			url.PathEscape(agentName), fmt.Sprintf(f, a...), url.QueryEscape(proj))
	}

	BeforeAll(func() {
		skipWithoutObservability()
		suffix := uuid.NewString()[:8]
		agentName = framework.E2EAgentPrefix + suffix
		evaluator = "e2e-test-eval-" + suffix
		monitor = "e2e-test-monitor-" + suffix
		agentops.CreateAgent(Default, Client, &agentops.CreateAgentParams{
			OrgName: Cfg.DefaultOrg, ProjectName: proj,
			Request: framework.NewExternalAgentRequest(agentName, "has monitors"),
		})
		DeferCleanup(func() {
			framework.Send(Default, Client, http.MethodDelete, monitors("/%s", monitor), nil)
			framework.Send(Default, Client, http.MethodDelete, evaluators("/%s", evaluator), nil)
			agentops.DeleteAgentBestEffort(Client, Cfg.DefaultOrg, proj, agentName)
		})
	})

	It("lists the built-in evaluators", func() {
		list := framework.CallObj(Default, Client, http.MethodGet, evaluators("?source=builtin&limit=100"), nil, http.StatusOK)
		items := framework.Items(list, "list")
		Expect(items).NotTo(BeEmpty())
		for _, e := range items {
			Expect(e["kind"]).To(Equal("Evaluator"))
			Expect(e["status"]).To(HaveKeyWithValue("builtin", true))
		}
		Expect(framework.Items(list, "list")).To(ContainElement(HaveKeyWithValue("metadata", HaveKeyWithValue("name", "length_compliance"))))
	})

	It("creates, reads and changes a custom code evaluator", func() {
		doc := framework.Obj{
			"apiVersion": apiVersion, "kind": "Evaluator", "metadata": framework.Obj{"name": evaluator},
			"spec": framework.Obj{"displayName": "E2E short answer", "type": "code", "level": "trace",
				"source": "def evaluate(trace):\n    return 1.0"},
		}
		created := framework.CallObj(Default, Client, http.MethodPost, evaluators(""), doc, http.StatusCreated)
		Expect(framework.Str(created, "metadata", "name")).To(Equal(evaluator))
		Expect(created["status"]).To(HaveKeyWithValue("builtin", false))

		got := framework.CallObj(Default, Client, http.MethodGet, evaluators("/%s", evaluator), nil, http.StatusOK)
		Expect(framework.Str(got, "spec", "type")).To(Equal("code"))

		changed := framework.CallObj(Default, Client, http.MethodPut, evaluators("/%s", evaluator),
			edited(got, framework.Obj{"displayName": "E2E shorter answer"}), http.StatusOK)
		Expect(framework.Str(changed, "spec", "displayName")).To(Equal("E2E shorter answer"))
	})

	It("creates a monitor with two evaluators, changes, stops, starts and deletes it", func() {
		doc := framework.Obj{
			"apiVersion": apiVersion, "kind": "Monitor",
			"metadata": framework.Obj{"name": monitor, "annotations": framework.Obj{
				framework.AnnotationProjectID: proj, "ai-control-plane.choreolabs.com/agent": agentName,
			}},
			"spec": framework.Obj{"displayName": "E2E quality", "type": "future", "evaluators": []any{
				framework.Obj{"identifier": evaluator, "displayName": "Short answer"},
				framework.Obj{"identifier": "length_compliance", "displayName": "Length"},
			}},
		}
		created := framework.CallObj(Default, Client, http.MethodPost, monitors(""), doc, http.StatusCreated)
		Expect(created["kind"]).To(Equal("Monitor"))
		Expect(created).To(HaveKey("metadata"))
		Expect(framework.Str(created, "status", "state")).To(Equal("Active"))

		got := framework.CallObj(Default, Client, http.MethodGet, monitors("/%s", monitor), nil, http.StatusOK)
		Expect(got).To(HaveKey("metadata"))
		Expect(got).To(HaveKey("status"))
		Expect(spec(got)["evaluators"]).To(HaveLen(2))

		changed := framework.CallObj(Default, Client, http.MethodPut, monitors("/%s", monitor),
			edited(got, framework.Obj{"displayName": "E2E quality, renamed"}), http.StatusOK)
		Expect(framework.Str(changed, "spec", "displayName")).To(Equal("E2E quality, renamed"))

		stopped := framework.CallObj(Default, Client, http.MethodPost, monitors("/%s/stop", monitor), nil, http.StatusOK)
		Expect(framework.Str(stopped, "status", "state")).To(Equal("Suspended"))
		started := framework.CallObj(Default, Client, http.MethodPost, monitors("/%s/start", monitor), nil, http.StatusOK)
		Expect(framework.Str(started, "status", "state")).To(Equal("Active"))

		framework.Call(Default, Client, http.MethodDelete, monitors("/%s", monitor), nil, http.StatusNoContent)
		framework.CallError(Default, Client, http.MethodGet, monitors("/%s", monitor), nil, http.StatusNotFound)
	})

	It("deletes the custom evaluator", func() {
		framework.Call(Default, Client, http.MethodDelete, evaluators("/%s", evaluator), nil, http.StatusNoContent)
		framework.CallError(Default, Client, http.MethodGet, evaluators("/%s", evaluator), nil, http.StatusNotFound)
	})

	It("saves the judge connection's key and never returns it", func() {
		path := framework.API(nil, "/observability/judge-connection")
		// The connection is one per organization, has no DELETE and never returns its key, so a
		// connection already set can't be put back: leave it alone.
		if status, body := framework.Send(Default, Client, http.MethodGet, path, nil); status != http.StatusNotFound {
			Expect(status).To(Equal(http.StatusOK), "judge connection lookup: %s", body)
			Skip("the organization already has a judge connection")
		}
		key := "e2e-judge-" + uuid.NewString()
		put := framework.Call(Default, Client, http.MethodPut, path, framework.Obj{
			"apiVersion": apiVersion, "kind": "JudgeConnection",
			"spec": framework.Obj{"baseUrl": "https://llm.example.com/v1", "model": "gpt-4o-mini", "apiKey": key},
		}, http.StatusOK)
		Expect(string(put)).NotTo(ContainSubstring(key))

		raw := framework.Call(Default, Client, http.MethodGet, path, nil, http.StatusOK)
		Expect(string(raw)).NotTo(ContainSubstring(key))
		var got framework.Obj
		Expect(json.Unmarshal(raw, &got)).To(Succeed())
		Expect(spec(got)).NotTo(HaveKey("apiKey"))
		Expect(got["status"]).To(HaveKeyWithValue("hasApiKey", true))
	})
})
