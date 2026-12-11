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

// Package cligateway holds amctl gateway commands as thin, assertion-backed
// operations over the amctl harness, mirroring operations/gateway (HTTP).
package cligateway

import (
	"fmt"
	"time"

	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
	"github.com/wso2/agent-manager/test/e2e/framework/amctl"
)

// ListGateways runs `amctl gateway list`, whose data is the gateway documents.
// Every gateway serves the organization's one environment, so env names none.
func ListGateways(g Gomega, h *amctl.Harness, org, _ string) framework.GatewayListResponse {
	return amctl.DecodeData[framework.GatewayListResponse](g, h.Run("gateway", "list", "--org", org, "--json"))
}

// WaitForActiveEgressGateway polls `amctl gateway list` until a gateway that
// carries egress traffic (EGRESS or BOTH, where LLM providers are placed) is
// ACTIVE, and returns its name.
func WaitForActiveEgressGateway(h *amctl.Harness, org, env string, timeout time.Duration) string {
	var name string
	Eventually(func(g Gomega) {
		statuses := []string{}
		for _, gw := range ListGateways(g, h, org, env).List {
			if gw.Spec.Type == "INGRESS" {
				continue
			}
			if gw.Status.State == "ACTIVE" {
				name = gw.Metadata.Name
				return
			}
			statuses = append(statuses, fmt.Sprintf("%s=%s", gw.Metadata.Name, gw.Status.State))
		}
		g.Expect(name).NotTo(BeEmpty(), "no ACTIVE egress gateway yet (gateways: %v)", statuses)
	}).WithTimeout(timeout).WithPolling(5 * time.Second).Should(Succeed())
	return name
}
