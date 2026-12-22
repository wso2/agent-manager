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

// A platform engineer makes two keys for a gateway and cancels one: the list
// and the plane's keys URL keep only the other. The collector's refusal of the
// cancelled key isn't waited for: its key cache makes that take up to 5 minutes.

package observabilitytests

import (
	"net/http"
	"time"

	"github.com/google/uuid"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
	obs "github.com/wso2/agent-manager/test/e2e/operations/observability"
)

var _ = Describe("Gateway keys", Label("observability"), Ordered, func() {
	var gateway, controllerURL string
	var kept, cancelled obs.GatewayKey

	BeforeAll(func() {
		skipWithoutObservability()
		setup := obs.GetSetup(Default, Client)
		if setup.Plane == "none" {
			Skip("no observability plane serves the organization")
		}
		controllerURL = setup.ControllerURL
		gateway = "e2e-test-obsgw-" + uuid.NewString()[:8]
		framework.CallObj(Default, Client, http.MethodPost, framework.AIGW("/gateways"), framework.Obj{
			"apiVersion": "acp.choreolabs.com/v1", "kind": "Gateway",
			"metadata": framework.Obj{"name": gateway},
			"spec": framework.Obj{
				"displayName": "E2E gateway keys", "hosting": "SELF_HOSTED", "type": "EGRESS",
				"endpoint": "http://" + gateway + ".example.test:19080",
			},
		}, http.StatusCreated)
		// Deleting the gateway cancels its keys.
		DeferCleanup(func() {
			framework.Send(Default, Client, http.MethodDelete, framework.AIGW("/gateways/%s", gateway), nil)
		})
	})

	It("makes two keys and lists both, without the keys themselves", func() {
		kept = obs.MakeGatewayKey(Default, Client, gateway)
		cancelled = obs.MakeGatewayKey(Default, Client, gateway)
		list := obs.ListGatewayKeys(Default, Client, gateway)
		Expect(framework.Field(framework.Items(list, "list"), "id")).To(ContainElements(kept.ID, cancelled.ID))
		for _, k := range framework.Items(list, "list") {
			Expect(k).NotTo(HaveKey("key"))
		}
		Expect(obs.KeyIDs(Default, controllerURL)).To(ContainElements(obs.KeyID(Default, kept.Key), obs.KeyID(Default, cancelled.Key)))
	})

	It("cancels one, which leaves the list and the keys URL, and keeps the other", func() {
		obs.CancelGatewayKey(Default, Client, gateway, cancelled.ID)
		ids := framework.Field(framework.Items(obs.ListGatewayKeys(Default, Client, gateway), "list"), "id")
		Expect(ids).To(ContainElement(kept.ID))
		Expect(ids).NotTo(ContainElement(cancelled.ID))

		keptKid, cancelledKid := obs.KeyID(Default, kept.Key), obs.KeyID(Default, cancelled.Key)
		Eventually(func(g Gomega) {
			kids := obs.KeyIDs(g, controllerURL)
			g.Expect(kids).NotTo(ContainElement(cancelledKid))
			g.Expect(kids).To(ContainElement(keptKid))
		}).WithTimeout(60 * time.Second).WithPolling(2 * time.Second).Should(Succeed())
	})
})
