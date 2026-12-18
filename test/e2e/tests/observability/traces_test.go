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

// An external agent sends a span to the collector with its span key; the span
// is read back from the plane service and through amctl, and is gone once the
// agent is deleted.

package observabilitytests

import (
	"time"

	"github.com/google/uuid"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
	agentops "github.com/wso2/agent-manager/test/e2e/operations/agent"
	cliagent "github.com/wso2/agent-manager/test/e2e/operations/cli/agent"
	obs "github.com/wso2/agent-manager/test/e2e/operations/observability"
	"github.com/wso2/agent-manager/test/e2e/operations/project"
)

var _ = Describe("Agent traces", Label("observability"), Ordered, func() {
	proj := framework.E2ESharedProjectName
	spanName := "invoke_agent e2e"
	var agentName, trace string
	var setup obs.Setup
	var scope obs.Scope

	// listed reports whether the agent's trace list holds the trace.
	listed := func(g Gomega) bool {
		for _, t := range obs.ListTraces(g, setup.ControllerURL, Client.Token(), scope).List {
			if t.TraceID == trace {
				return true
			}
		}
		return false
	}

	BeforeAll(func() {
		skipWithoutObservability()
		setup = obs.GetSetup(Default, Client)
		if setup.Plane == "none" {
			Skip("no observability plane serves the organization")
		}
		agentName = framework.E2EAgentPrefix + uuid.NewString()[:8]
		agentops.CreateAgent(Default, Client, &agentops.CreateAgentParams{
			OrgName: Cfg.DefaultOrg, ProjectName: proj,
			Request: framework.NewExternalAgentRequest(agentName, "sends spans"),
		})
		DeferCleanup(func() { agentops.DeleteAgentBestEffort(Client, Cfg.DefaultOrg, proj, agentName) })
		now := time.Now()
		scope = obs.Scope{
			ProjectID: project.GetProject(Default, Client, Cfg.DefaultOrg, proj).Metadata.UID,
			AgentID:   agentops.GetAgent(Default, Client, Cfg.DefaultOrg, proj, agentName).Metadata.UID,
			Start:     now.Add(-10 * time.Minute), End: now.Add(time.Hour),
		}
	})

	It("reads back a span sent with a new span key", func() {
		var key string
		Eventually(func(g Gomega) { key = obs.CreateSpanKey(g, Client, proj, agentName) }).
			WithTimeout(30 * time.Second).WithPolling(2 * time.Second).Should(Succeed())
		trace = obs.NewTraceID()
		obs.SendSpan(Default, setup.OtlpEndpoint, key, trace, spanName)

		Eventually(listed).WithTimeout(60 * time.Second).WithPolling(2 * time.Second).Should(BeTrue())
		list := obs.ListTraces(Default, setup.ControllerURL, Client.Token(), scope)
		Expect(list.Count).To(Equal(len(list.List)))
		Expect(list.Pagination).NotTo(BeNil())
		spans := obs.ListTraceSpans(Default, setup.ControllerURL, Client.Token(), trace, scope)
		Expect(spans.Count).To(Equal(1))
		Expect(spans.Pagination).NotTo(BeNil())
		Expect(spans.List[0].SpanName).To(Equal(spanName))
	})

	It("shows the trace through amctl", func() {
		got := cliagent.AgentTraces(Default, H, H.Org(), proj, agentName)
		Expect(got.Traces).To(ContainElement(HaveField("TraceID", trace)))
	})

	It("removes the agent's traces when the agent is deleted", func() {
		agentops.DeleteAgent(Default, Client, Cfg.DefaultOrg, proj, agentName)
		Eventually(listed).WithTimeout(60 * time.Second).WithPolling(2 * time.Second).Should(BeFalse())
	})
})
