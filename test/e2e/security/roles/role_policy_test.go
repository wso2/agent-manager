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

package roles

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
)

type roleProbe struct {
	role    string
	scope   string
	allowed bool
	method  string
	path    func(*framework.Config) string
}

const absentResourceName = framework.E2EProjectPrefix + "sec-absent"

var _ = Describe("SEC-ROLE-001: deployed role policy", Label("security", "roles"), func() {
	for _, roleName := range roleNames {
		roleName := roleName
		It("issues exactly the deployed permissions to the "+roleName+" persona", func() {
			persona := personas[roleName]
			issued, err := framework.TokenScopes(persona.Token)
			Expect(err).NotTo(HaveOccurred())

			var acpScopes []string
			for scope := range issued {
				if strings.HasPrefix(scope, "acp:") {
					acpScopes = append(acpScopes, scope)
				}
			}
			expected := append([]string(nil), persona.RolePermissions...)
			sort.Strings(acpScopes)
			sort.Strings(expected)
			Expect(acpScopes).To(Equal(expected),
				"Thunder token scopes differ from the permissions configured on role %s", roleName)
		})
	}

	for _, probe := range roleProbes() {
		probe := probe
		verb := "denies"
		if probe.allowed {
			verb = "allows"
		}
		It(fmt.Sprintf("%s %s for %s", verb, probe.scope, probe.role), func(ctx SpecContext) {
			persona := personas[probe.role]
			issued, err := framework.TokenScopes(persona.Token)
			Expect(err).NotTo(HaveOccurred())
			if probe.allowed {
				Expect(issued).To(HaveKey(probe.scope), "role policy no longer grants the positive-control scope")
			} else {
				Expect(issued).NotTo(HaveKey(probe.scope), "role policy unexpectedly grants the denied scope")
			}

			client := framework.NewACPClientWithToken(cfg, persona.Token)
			resp, err := client.DoWithContext(ctx, probe.method, probe.path(cfg), nil)
			Expect(err).NotTo(HaveOccurred())
			defer resp.Body.Close()
			label := fmt.Sprintf("%s acting on %s", probe.role, probe.scope)
			if probe.allowed {
				framework.ExpectNotForbidden(Default, resp, label)
			} else {
				framework.ExpectForbidden(Default, resp, label)
			}
		})
	}
})

func roleProbes() []roleProbe {
	// Core resources take the org from the token, so their paths are fixed.
	fixedPath := func(path string) func(*framework.Config) string {
		return func(*framework.Config) string { return path }
	}
	// The AI Gateway module's operations, under /api/v2 like the core's; they take
	// the org from the token.
	gwPath := func(suffix string) func(*framework.Config) string {
		return func(*framework.Config) string {
			return "/api/v2" + suffix
		}
	}
	return []roleProbe{
		// Developer: owns project and agent development, not platform or IAM.
		{"developer", "acp:project:create", true, http.MethodPost, fixedPath("/api/v2/projects")},
		{"developer", "acp:ai_gateway:gateway:create", false, http.MethodPost, gwPath("/gateways")},
		{"developer", "acp:role:update", false, http.MethodPut, fixedPath("/api/v2/identities/roles/" + absentResourceName)},

		// AI Lead: owns AI providers, not project/platform administration.
		{"ai-lead", "acp:llm_provider:create", true, http.MethodPost, fixedPath("/api/v2/llm-providers")},
		{"ai-lead", "acp:project:create", false, http.MethodPost, fixedPath("/api/v2/projects")},
		{"ai-lead", "acp:ai_gateway:gateway:create", false, http.MethodPost, gwPath("/gateways")},

		// Platform Engineer: owns infrastructure and production delivery, not agent authoring or IAM.
		{"platform-engineer", "acp:ai_gateway:gateway:create", true, http.MethodPost, gwPath("/gateways")},
		{"platform-engineer", "acp:agent:create", false, http.MethodPost, fixedPath("/api/v2/agents")},
		{"platform-engineer", "acp:role:update", false, http.MethodPut, fixedPath("/api/v2/identities/roles/" + absentResourceName)},

		// Admin positive controls cover the privilege-granting IAM boundary.
		{"admin", "acp:role:update", true, http.MethodPut, fixedPath("/api/v2/identities/roles/" + absentResourceName)},
		{"admin", "acp:org:invite_member", true, http.MethodPost, fixedPath("/api/v2/identities/users/invite")},

		// Observability: the AI Lead writes evaluators, every role runs monitors, the admin alone
		// sets the judge and the plane; a span key needs the core agent:token_manage.
		{"developer", "acp:observability:evaluator:create", false, http.MethodPost, fixedPath("/api/v2/observability/evaluators")},
		{"ai-lead", "acp:observability:evaluator:create", true, http.MethodPost, fixedPath("/api/v2/observability/evaluators")},
		{"ai-lead", "acp:observability:judge:manage", false, http.MethodGet, fixedPath("/api/v2/observability/judge-connection")},
		{"admin", "acp:observability:judge:manage", true, http.MethodGet, fixedPath("/api/v2/observability/judge-connection")},
		{"platform-engineer", "acp:observability:plane:manage", false, http.MethodGet, fixedPath("/api/v2/observability/plane")},
		{"admin", "acp:observability:plane:manage", true, http.MethodGet, fixedPath("/api/v2/observability/plane")},
		{"developer", "acp:observability:monitor:create", true, http.MethodPost, fixedPath(obsAgentPath("/monitors"))},
		{"ai-lead", "acp:agent:token_manage", false, http.MethodPost, fixedPath(obsAgentPath("/span-key"))},
		{"developer", "acp:agent:token_manage", true, http.MethodPost, fixedPath(obsAgentPath("/span-key"))},
	}
}

// obsAgentPath is an observability route below an absent agent of an absent project.
func obsAgentPath(suffix string) string {
	return "/api/v2/observability/agents/" + absentResourceName + suffix + "?project=" + absentResourceName
}
