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

package gwaudit

import (
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
)

// declared returns the manifest entry of the named action.
func declared(t *testing.T, name string) modkit.AuditAction {
	t.Helper()
	for _, a := range Actions {
		if a.Name == name {
			return a
		}
	}
	t.Fatalf("%s is not declared", name)
	return modkit.AuditAction{}
}

// TestIdentityProviderTrustInputsAreRecorded pins the fields that decide which
// tokens a gateway will accept. The issuer alone does not answer that: jwksUri
// says where the signing keys are fetched from, and skipTlsVerify says whether
// that fetch validates the certificate.
func TestIdentityProviderTrustInputsAreRecorded(t *testing.T) {
	for _, name := range []string{"gateway:set_identity_provider", "gateway:remove_identity_provider"} {
		details := declared(t, name).Details
		for _, key := range []string{"identityProviderName", "issuer", "jwksUri", "skipTlsVerify"} {
			if _, ok := details[key]; !ok {
				t.Errorf("%s: trust input %q is not a detail key", name, key)
			}
		}
		if details["jwksUri"] != "url" {
			t.Errorf("%s: jwksUri must be a URL, so its userinfo and query are stripped", name)
		}
	}
}

// TestCredentialActionsAreCritical pins the severities that drive alerting.
func TestCredentialActionsAreCritical(t *testing.T) {
	for _, name := range []string{
		"api_key:create", "api_key:rotate", "api_key:revoke", "gateway_token:rotate", "gateway_token:revoke",
		"gateway:set_identity_provider", "gateway:remove_identity_provider", "agent:set_a2a_proxy", "agent:remove_a2a_proxy",
	} {
		if a := declared(t, name); a.Severity != "critical" || a.Class != "credential" {
			t.Errorf("%s is %s/%s, want a critical credential action", name, a.Class, a.Severity)
		}
	}
}

// TestActionsAreTheModules: every action is ai_gateway:<resource>:<action>.
func TestActionsAreTheModules(t *testing.T) {
	seen := map[string]bool{}
	for _, a := range Actions {
		if seen[a.Name] {
			t.Errorf("%s is declared twice", a.Name)
		}
		seen[a.Name] = true
		if got := audit.Action(gwperm.Namespace + ":" + a.Name).Verb(); got == "" || got == a.Name {
			t.Errorf("%s has no verb of its own (%q)", a.Name, got)
		}
	}
}

// TestNoActionOnACoreResource keeps the gateway's audit actions off the
// resources the core owns and the gateway only has parts of: a record named
// ai_gateway:llm_provider:update would read as a change of the core's provider.
func TestNoActionOnACoreResource(t *testing.T) {
	for _, a := range Actions {
		resource, _, _ := strings.Cut(a.Name, ":")
		switch resource {
		case "llm_provider", "llm_provider_template", "mcp_server":
			t.Errorf("%s names the core resource %s; use the gateway's own resource", a.Name, resource)
		}
	}
}
