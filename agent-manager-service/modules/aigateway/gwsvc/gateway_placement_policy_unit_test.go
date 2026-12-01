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

package gwsvc

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

func TestPlacementPolicy_ZeroValueIsPlatformAgent(t *testing.T) {
	assert.Equal(t, platformAgentPolicy, placementPolicy{})
}

func TestPlacementPolicy_ProviderHostingAndAPIKeyPurpose(t *testing.T) {
	cases := []struct {
		name       string
		policy     placementPolicy
		hosting    anchorHosting
		purpose    int
		isExternal bool
		allowsSelf bool
	}{
		{"platform agent", platformAgentPolicy, managedOnly, gwmodels.APIKeyPurposeConsoleManaged, false, false},
		{"external agent", externalAgentPolicy, managedFirst, gwmodels.APIKeyPurposeUserManaged, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.hosting, tc.policy.providerHosting())
			assert.Equal(t, tc.purpose, tc.policy.apiKeyPurpose())
			assert.Equal(t, tc.isExternal, tc.policy.external())
			assert.Equal(t, tc.allowsSelf, tc.policy.allowsSelfHosted())
		})
	}
}

func TestPlacementPolicy_RefusedBy(t *testing.T) {
	enabled := true
	identityOn := &gwmodels.SecurityConfig{Enabled: &enabled, Identity: &gwmodels.IdentitySecurity{Enabled: &enabled}}
	managed := &gwmodels.Gateway{Hosting: gwmodels.GatewayHostingManaged}
	selfHosted := &gwmodels.Gateway{Hosting: gwmodels.GatewayHostingSelfHosted}

	cases := []struct {
		name     string
		policy   placementPolicy
		gateway  *gwmodels.Gateway
		security *gwmodels.SecurityConfig
		want     hostingRule
	}{
		{"platform agent, managed, no identity", platformAgentPolicy, managed, nil, 0},
		{"platform agent, managed, identity", platformAgentPolicy, managed, identityOn, 0},
		{"platform agent, self-hosted, no identity", platformAgentPolicy, selfHosted, nil, ruleManagedConsumer},
		{"platform agent, self-hosted, identity", platformAgentPolicy, selfHosted, identityOn, ruleManagedConsumer | ruleAgentIdentity},
		{"external agent, managed, no identity", externalAgentPolicy, managed, nil, 0},
		{"external agent, managed, identity", externalAgentPolicy, managed, identityOn, 0},
		{"external agent, self-hosted, no identity", externalAgentPolicy, selfHosted, nil, 0},
		{"external agent, self-hosted, identity", externalAgentPolicy, selfHosted, identityOn, ruleAgentIdentity},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.policy.refusedBy(tc.gateway, tc.security)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.want.has(ruleManagedConsumer), tc.policy.consumerRefuses(tc.gateway))
			assert.Equal(t, tc.want.has(ruleAgentIdentity), identityRefuses(tc.gateway, tc.security))
		})
	}
}

func TestPlacementPolicy_NilGatewayIsNeverRefused(t *testing.T) {
	enabled := true
	identityOn := &gwmodels.SecurityConfig{Enabled: &enabled, Identity: &gwmodels.IdentitySecurity{Enabled: &enabled}}
	for _, p := range []placementPolicy{platformAgentPolicy, externalAgentPolicy} {
		assert.Zero(t, p.refusedBy(nil, identityOn))
	}
}
