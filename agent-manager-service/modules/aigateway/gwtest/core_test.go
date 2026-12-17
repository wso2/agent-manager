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

package gwtest

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

func orgNamed(handle string) func(context.Context, string) (modkit.Org, error) {
	return func(_ context.Context, orgID string) (modkit.Org, error) {
		return modkit.Org{ID: orgID, Handle: handle}, nil
	}
}

func TestMergeTakesGetOrgFromTheReplacementFirst(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		cur, next *Core
		want      string
	}{
		"both set":      {&Core{GetOrgFunc: orgNamed("base")}, &Core{GetOrgFunc: orgNamed("replacement")}, "replacement"},
		"only the base": {&Core{GetOrgFunc: orgNamed("base")}, &Core{}, "base"},
		"only the next": {&Core{}, &Core{GetOrgFunc: orgNamed("replacement")}, "replacement"},
	} {
		org, err := Merge(tc.cur, tc.next).GetOrg(ctx, "acme")
		require.NoError(t, err, name)
		assert.Equal(t, tc.want, org.Handle, name)
		assert.Equal(t, "acme", org.ID, name)
	}
}

func TestMergeCarriesAgentByIDAndTrustedIssuers(t *testing.T) {
	ctx := context.Background()
	byID := func(name string) func(context.Context, string, string) (modkit.Agent, error) {
		return func(context.Context, string, string) (modkit.Agent, error) { return modkit.Agent{Name: name}, nil }
	}
	base := []modkit.TrustedIssuer{{Name: "base", Issuer: "https://base.example.com"}}
	next := []modkit.TrustedIssuer{{Name: "next", Issuer: "https://next.example.com"}}

	got := Merge(&Core{GetAgentByIDFunc: byID("base"), TrustedIssuers: base}, &Core{})
	agent, err := got.GetAgent(ctx, "o", "a")
	require.NoError(t, err)
	assert.Equal(t, "base", agent.Name, "inherited when the replacement sets none")
	assert.Equal(t, base, got.TrustedIssuers)

	got = Merge(&Core{GetAgentByIDFunc: byID("base"), TrustedIssuers: base}, &Core{GetAgentByIDFunc: byID("next"), TrustedIssuers: next})
	agent, err = got.GetAgent(ctx, "o", "a")
	require.NoError(t, err)
	assert.Equal(t, "next", agent.Name)
	assert.Equal(t, next, got.TrustedIssuers)

	got = Merge(&Core{TrustedIssuers: base}, &Core{TrustedIssuers: []modkit.TrustedIssuer{}})
	assert.NotNil(t, got.TrustedIssuers)
	assert.Empty(t, got.TrustedIssuers, "a non-nil empty slice replaces the base's")
}

func TestMergeCarriesListAgents(t *testing.T) {
	ctx := context.Background()
	list := func(name string) func(context.Context, string, string) ([]modkit.Agent, error) {
		return func(context.Context, string, string) ([]modkit.Agent, error) {
			return []modkit.Agent{{Name: name}}, nil
		}
	}

	agents, err := Merge(&Core{ListAgentsFunc: list("base")}, &Core{}).ListAgents(ctx, "o", "p")
	require.NoError(t, err)
	assert.Equal(t, "base", agents[0].Name, "inherited when the replacement sets none")

	agents, err = Merge(&Core{ListAgentsFunc: list("base")}, &Core{ListAgentsFunc: list("next")}).ListAgents(ctx, "o", "p")
	require.NoError(t, err)
	assert.Equal(t, "next", agents[0].Name)
}
