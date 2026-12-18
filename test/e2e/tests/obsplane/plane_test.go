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

// An admin connects a plane of the organization's own, reads it, makes it a
// new credential and disconnects it. No plane runs, so its channel never
// opens and the organization stays on the shared plane throughout.

package obsplane

import (
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
)

const plane = "/api/v2/observability/plane"

var _ = Describe("Own observability plane", Label("observability", "plane"), Ordered, func() {
	var before string
	var credential string

	BeforeAll(func() {
		skipWithoutObservability()
		status, body := framework.Send(Default, Client, http.MethodGet, plane, nil)
		if status == http.StatusOK {
			Skip("the organization is already on a plane of its own")
		}
		Expect(status).To(Equal(http.StatusNotFound), "plane lookup: %s", body)
		before = framework.Str(framework.CallObj(Default, Client, http.MethodGet, "/api/v2/observability/setup", nil, http.StatusOK), "plane")
		DeferCleanup(func() { framework.Send(Default, Client, http.MethodDelete, plane, nil) })
	})

	It("connects a plane and shows its credential once", func() {
		made := framework.CallObj(Default, Client, http.MethodPost, plane, framework.Obj{
			"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "ObservabilityPlane",
			"spec": framework.Obj{
				"name":                "E2E plane",
				"otlpEndpoint":        "https://otel.e2e.example.com",
				"gatewayOtlpEndpoint": "https://gateway-otel.e2e.example.com:4319",
				"queryUrl":            "https://traces.e2e.example.com",
			},
		}, http.StatusCreated)
		credential = framework.Str(made, "credential")
		Expect(credential).NotTo(BeEmpty())
		Expect(framework.Str(made, "plane", "spec", "name")).To(Equal("E2E plane"))
	})

	It("reads the plane, never its credential, and keeps the organization where it was until the plane connects", func() {
		raw := framework.Call(Default, Client, http.MethodGet, plane, nil, http.StatusOK)
		Expect(string(raw)).NotTo(ContainSubstring(credential))
		got := framework.CallObj(Default, Client, http.MethodGet, plane, nil, http.StatusOK)
		Expect(framework.Str(got, "spec", "queryUrl")).To(Equal("https://traces.e2e.example.com"))
		Expect(got["status"]).To(HaveKeyWithValue("connected", false))
		Expect(framework.Str(framework.CallObj(Default, Client, http.MethodGet, "/api/v2/observability/setup", nil, http.StatusOK), "plane")).To(Equal(before))
	})

	It("makes the plane a new credential", func() {
		made := framework.CallObj(Default, Client, http.MethodPost, plane+"/credential", nil, http.StatusOK)
		Expect(framework.Str(made, "credential")).NotTo(BeEmpty())
		Expect(framework.Str(made, "credential")).NotTo(Equal(credential))
	})

	It("disconnects the plane", func() {
		framework.Call(Default, Client, http.MethodDelete, plane, nil, http.StatusNoContent)
		framework.CallError(Default, Client, http.MethodGet, plane, nil, http.StatusNotFound)
		Expect(framework.Str(framework.CallObj(Default, Client, http.MethodGet, "/api/v2/observability/setup", nil, http.StatusOK), "plane")).To(Equal(before))
	})
})
