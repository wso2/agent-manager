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
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

func TestBuildPolicyCatalog(t *testing.T) {
	gwA := gatewayRef{ID: "a", Name: "A"}
	gwB := gatewayRef{ID: "b", Name: "B"}
	manifest := func(name, version string) llmPolicyManifestItem {
		return llmPolicyManifestItem{
			Name: name, Version: version, DisplayName: name + " (gw)", Description: "gw desc",
			Parameters: map[string]interface{}{"p": 1},
		}
	}
	hubMCP := HubPolicy{Name: "mcp-auth", Version: "v1.0", DisplayName: "MCP Auth", Categories: []string{"MCP"}, IsLatest: true}
	hubAI := HubPolicy{Name: "pii-mask", Version: "v1.2", DisplayName: "PII", Categories: []string{"AI"}, IsLatest: true}
	hubCors := HubPolicy{Name: "cors", Version: "v1.0", Categories: []string{"Security", "AI", "MCP"}, IsLatest: true}

	type want struct {
		Name      string
		Status    gwmodels.PolicyCatalogStatus
		Source    gwmodels.PolicyCatalogSource
		Version   string
		MissingOn []gatewayRef
	}
	tests := []struct {
		name      string
		kind      gwmodels.PolicyCatalogKind
		installed installedPolicies
		hub       []HubPolicy
		hubOK     bool
		want      []want
	}{
		{
			name: "hub MCP policy installed → installed, source hub, in mcp",
			kind: gwmodels.PolicyCatalogKindMCP,
			installed: installedPolicies{
				ByName:    map[string][]llmPolicyManifestItem{"mcp-auth": {manifest("mcp-auth", "v1.0.3")}},
				Reporting: []gatewayRef{gwA},
			},
			hub: []HubPolicy{hubMCP}, hubOK: true,
			want: []want{{"mcp-auth", gwmodels.PolicyCatalogStatusInstalled, gwmodels.PolicyCatalogSourceHub, "v1.0.3", nil}},
		},
		{
			name: "hub MCP policy installed → absent in llm",
			kind: gwmodels.PolicyCatalogKindLLM,
			installed: installedPolicies{
				ByName:    map[string][]llmPolicyManifestItem{"mcp-auth": {manifest("mcp-auth", "v1.0.3")}},
				Reporting: []gatewayRef{gwA},
			},
			hub: []HubPolicy{hubMCP}, hubOK: true,
			want: []want{},
		},
		{
			name: "hub AI policy not installed → not_installed, missingOn empty (installed on none)",
			kind: gwmodels.PolicyCatalogKindLLM,
			installed: installedPolicies{
				Reporting: []gatewayRef{gwA, gwB},
			},
			hub: []HubPolicy{hubAI, hubMCP}, hubOK: true,
			want: []want{{"pii-mask", gwmodels.PolicyCatalogStatusNotInstalled, gwmodels.PolicyCatalogSourceHub, "v1.2", nil}},
		},
		{
			name:      "no reporting gateways → hub policies not_installed, missingOn empty",
			kind:      gwmodels.PolicyCatalogKindLLM,
			installed: installedPolicies{},
			hub:       []HubPolicy{hubAI}, hubOK: true,
			want: []want{{"pii-mask", gwmodels.PolicyCatalogStatusNotInstalled, gwmodels.PolicyCatalogSourceHub, "v1.2", nil}},
		},
		{
			name:      "cors tagged Security,AI,MCP → present in llm",
			kind:      gwmodels.PolicyCatalogKindLLM,
			installed: installedPolicies{Reporting: []gatewayRef{gwA}},
			hub:       []HubPolicy{hubCors}, hubOK: true,
			want: []want{{"cors", gwmodels.PolicyCatalogStatusNotInstalled, gwmodels.PolicyCatalogSourceHub, "v1.0", nil}},
		},
		{
			name:      "cors tagged Security,AI,MCP → present in mcp",
			kind:      gwmodels.PolicyCatalogKindMCP,
			installed: installedPolicies{Reporting: []gatewayRef{gwA}},
			hub:       []HubPolicy{hubCors}, hubOK: true,
			want: []want{{"cors", gwmodels.PolicyCatalogStatusNotInstalled, gwmodels.PolicyCatalogSourceHub, "v1.0", nil}},
		},
		{
			name: "custom installed → in both kinds (llm), source custom",
			kind: gwmodels.PolicyCatalogKindLLM,
			installed: installedPolicies{
				ByName:    map[string][]llmPolicyManifestItem{"my-policy": {manifest("my-policy", "v2.0.0")}},
				Custom:    map[string]map[string]bool{"my-policy": {"v2": true}},
				Reporting: []gatewayRef{gwA},
			},
			hub: []HubPolicy{hubAI}, hubOK: true,
			want: []want{
				{"my-policy", gwmodels.PolicyCatalogStatusInstalled, gwmodels.PolicyCatalogSourceCustom, "v2.0.0", nil},
				{"pii-mask", gwmodels.PolicyCatalogStatusNotInstalled, gwmodels.PolicyCatalogSourceHub, "v1.2", nil},
			},
		},
		{
			name: "custom installed → in both kinds (mcp), source custom",
			kind: gwmodels.PolicyCatalogKindMCP,
			installed: installedPolicies{
				ByName:    map[string][]llmPolicyManifestItem{"my-policy": {manifest("my-policy", "v2.0.0")}},
				Custom:    map[string]map[string]bool{"my-policy": {"v2": true}},
				Reporting: []gatewayRef{gwA},
			},
			hub: []HubPolicy{hubAI}, hubOK: true,
			want: []want{{"my-policy", gwmodels.PolicyCatalogStatusInstalled, gwmodels.PolicyCatalogSourceCustom, "v2.0.0", nil}},
		},
		{
			name: "installed wso2 policy unknown to hub → absent in mcp",
			kind: gwmodels.PolicyCatalogKindMCP,
			installed: installedPolicies{
				ByName:    map[string][]llmPolicyManifestItem{"mystery": {manifest("mystery", "v1.0.0")}},
				Reporting: []gatewayRef{gwA},
			},
			hub: []HubPolicy{hubAI}, hubOK: true,
			want: []want{},
		},
		{
			name: "installed wso2 policy unknown to hub → in llm, source hub",
			kind: gwmodels.PolicyCatalogKindLLM,
			installed: installedPolicies{
				ByName:    map[string][]llmPolicyManifestItem{"mystery": {manifest("mystery", "v1.0.0")}},
				Reporting: []gatewayRef{gwA},
			},
			hub: []HubPolicy{hubMCP}, hubOK: true,
			want: []want{{"mystery", gwmodels.PolicyCatalogStatusInstalled, gwmodels.PolicyCatalogSourceHub, "v1.0.0", nil}},
		},
		{
			name: "hubOK=false → installed non-custom policies in llm",
			kind: gwmodels.PolicyCatalogKindLLM,
			installed: installedPolicies{
				ByName:    map[string][]llmPolicyManifestItem{"x": {manifest("x", "v1.0.0")}},
				Reporting: []gatewayRef{gwA},
			},
			hub: []HubPolicy{hubMCP, hubAI}, hubOK: false,
			want: []want{{"x", gwmodels.PolicyCatalogStatusInstalled, gwmodels.PolicyCatalogSourceHub, "v1.0.0", nil}},
		},
		{
			name: "hubOK=false → installed non-custom policies also in mcp",
			kind: gwmodels.PolicyCatalogKindMCP,
			installed: installedPolicies{
				ByName:    map[string][]llmPolicyManifestItem{"mcp-rewrite": {manifest("mcp-rewrite", "v1.0.0")}},
				Reporting: []gatewayRef{gwA},
			},
			hub: []HubPolicy{hubMCP, hubAI}, hubOK: false,
			want: []want{{"mcp-rewrite", gwmodels.PolicyCatalogStatusInstalled, gwmodels.PolicyCatalogSourceHub, "v1.0.0", nil}},
		},
		{
			name: "hubOK=false → installed custom policy still in mcp",
			kind: gwmodels.PolicyCatalogKindMCP,
			installed: installedPolicies{
				ByName:    map[string][]llmPolicyManifestItem{"x": {manifest("x", "v1.0.0")}},
				Custom:    map[string]map[string]bool{"x": {"v1": true}},
				Reporting: []gatewayRef{gwA},
			},
			hub: nil, hubOK: false,
			want: []want{{"x", gwmodels.PolicyCatalogStatusInstalled, gwmodels.PolicyCatalogSourceCustom, "v1.0.0", nil}},
		},
		{
			name: "custom installed, hub lists the name with llm-only categories → still in mcp",
			kind: gwmodels.PolicyCatalogKindMCP,
			installed: installedPolicies{
				ByName:    map[string][]llmPolicyManifestItem{"pii-mask": {manifest("pii-mask", "v2.0.0")}},
				Custom:    map[string]map[string]bool{"pii-mask": {"v2": true}},
				Reporting: []gatewayRef{gwA},
			},
			hub: []HubPolicy{hubAI}, hubOK: true,
			want: []want{{"pii-mask", gwmodels.PolicyCatalogStatusInstalled, gwmodels.PolicyCatalogSourceCustom, "v2.0.0", nil}},
		},
		{
			name: "custom installed, hub lists the name with mcp-only categories → still in llm",
			kind: gwmodels.PolicyCatalogKindLLM,
			installed: installedPolicies{
				ByName:    map[string][]llmPolicyManifestItem{"mcp-auth": {manifest("mcp-auth", "v2.0.0")}},
				Custom:    map[string]map[string]bool{"mcp-auth": {"v2": true}},
				Reporting: []gatewayRef{gwA},
			},
			hub: []HubPolicy{hubMCP}, hubOK: true,
			want: []want{{"mcp-auth", gwmodels.PolicyCatalogStatusInstalled, gwmodels.PolicyCatalogSourceCustom, "v2.0.0", nil}},
		},
		{
			name: "non-custom installed, hub lists it with llm-only categories → absent in mcp",
			kind: gwmodels.PolicyCatalogKindMCP,
			installed: installedPolicies{
				ByName:    map[string][]llmPolicyManifestItem{"pii-mask": {manifest("pii-mask", "v2.0.0")}},
				Reporting: []gatewayRef{gwA},
			},
			hub: []HubPolicy{hubAI}, hubOK: true,
			want: []want{},
		},
		{
			name: "non-custom partial, unknown to hub → disabled row in llm",
			kind: gwmodels.PolicyCatalogKindLLM,
			installed: installedPolicies{
				Partial: map[string][]partialPolicy{"mystery": {{
					Item: llmPolicyManifestItem{Name: "mystery", Version: "v1.4.0"}, MissingOn: []gatewayRef{gwB},
				}}},
				Reporting: []gatewayRef{gwA, gwB},
			},
			hub: []HubPolicy{{Name: "other", Version: "v1", Categories: []string{"MCP"}}}, hubOK: true,
			want: []want{{"mystery", gwmodels.PolicyCatalogStatusNotInstalled, gwmodels.PolicyCatalogSourceHub, "v1.4.0", []gatewayRef{gwB}}},
		},
		{
			name: "non-custom partial, hub unavailable → disabled row in mcp too",
			kind: gwmodels.PolicyCatalogKindMCP,
			installed: installedPolicies{
				Partial: map[string][]partialPolicy{"mystery": {{
					Item: llmPolicyManifestItem{Name: "mystery", Version: "v1.4.0"}, MissingOn: []gatewayRef{gwB},
				}}},
				Reporting: []gatewayRef{gwA, gwB},
			},
			hubOK: false,
			want:  []want{{"mystery", gwmodels.PolicyCatalogStatusNotInstalled, gwmodels.PolicyCatalogSourceHub, "v1.4.0", []gatewayRef{gwB}}},
		},
		{
			name: "non-custom partial, hub unavailable → disabled row in llm",
			kind: gwmodels.PolicyCatalogKindLLM,
			installed: installedPolicies{
				Partial: map[string][]partialPolicy{"mystery": {{
					Item: llmPolicyManifestItem{Name: "mystery", Version: "v1.4.0"}, MissingOn: []gatewayRef{gwB},
				}}},
				Reporting: []gatewayRef{gwA, gwB},
			},
			hubOK: false,
			want:  []want{{"mystery", gwmodels.PolicyCatalogStatusNotInstalled, gwmodels.PolicyCatalogSourceHub, "v1.4.0", []gatewayRef{gwB}}},
		},
		{
			name: "non-custom partial, unknown to hub → absent in mcp",
			kind: gwmodels.PolicyCatalogKindMCP,
			installed: installedPolicies{
				Partial: map[string][]partialPolicy{"mystery": {{
					Item: llmPolicyManifestItem{Name: "mystery", Version: "v1.4.0"}, MissingOn: []gatewayRef{gwB},
				}}},
				Reporting: []gatewayRef{gwA, gwB},
			},
			hub: []HubPolicy{{Name: "other", Version: "v1", Categories: []string{"AI"}}}, hubOK: true,
			want: []want{},
		},
		{
			name: "policy on 1 of 2 gateways → not_installed, missingOn=[B]",
			kind: gwmodels.PolicyCatalogKindLLM,
			installed: installedPolicies{
				Partial: map[string][]partialPolicy{"pii-mask": {{
					Item: manifest("pii-mask", "v1.0.0"), MissingOn: []gatewayRef{gwB},
				}}},
				Reporting: []gatewayRef{gwA, gwB},
			},
			hub: []HubPolicy{hubAI}, hubOK: true,
			want: []want{{"pii-mask", gwmodels.PolicyCatalogStatusNotInstalled, gwmodels.PolicyCatalogSourceHub, "v1.2", []gatewayRef{gwB}}},
		},
		{
			name: "rolling upgrade → installed at v1.0.1",
			kind: gwmodels.PolicyCatalogKindLLM,
			installed: installedPolicies{
				ByName:    map[string][]llmPolicyManifestItem{"pii-mask": {manifest("pii-mask", "v1.0.1")}},
				Reporting: []gatewayRef{gwA, gwB},
			},
			hub: []HubPolicy{hubAI}, hubOK: true,
			want: []want{{"pii-mask", gwmodels.PolicyCatalogStatusInstalled, gwmodels.PolicyCatalogSourceHub, "v1.0.1", nil}},
		},
		{
			name: "custom name only partial → not_installed, source custom",
			kind: gwmodels.PolicyCatalogKindMCP,
			installed: installedPolicies{
				Custom: map[string]map[string]bool{"my-policy": {"v1": true}},
				Partial: map[string][]partialPolicy{"my-policy": {{
					Item: llmPolicyManifestItem{Name: "my-policy", Version: "v1.0.0"}, MissingOn: []gatewayRef{gwB},
				}}},
				Reporting: []gatewayRef{gwA, gwB},
			},
			hub: []HubPolicy{hubAI}, hubOK: true,
			want: []want{{"my-policy", gwmodels.PolicyCatalogStatusNotInstalled, gwmodels.PolicyCatalogSourceCustom, "v1.0.0", []gatewayRef{gwB}}},
		},
		{
			name: "custom name in neither ByName nor Partial → absent",
			kind: gwmodels.PolicyCatalogKindMCP,
			installed: installedPolicies{
				Custom:    map[string]map[string]bool{"ghost": {"v1": true}},
				Reporting: []gatewayRef{gwA},
			},
			hub: nil, hubOK: true,
			want: []want{},
		},
		{
			name: "duplicate hub entries → latest wins",
			kind: gwmodels.PolicyCatalogKindLLM,
			installed: installedPolicies{
				Reporting: []gatewayRef{gwA},
			},
			hub: []HubPolicy{
				{Name: "pii-mask", Version: "v1.2", Categories: []string{"AI"}, IsLatest: false},
				{Name: "pii-mask", Version: "v1.1", Categories: []string{"AI"}, IsLatest: true},
			}, hubOK: true,
			want: []want{{"pii-mask", gwmodels.PolicyCatalogStatusNotInstalled, gwmodels.PolicyCatalogSourceHub, "v1.1", nil}},
		},
		{
			name: "duplicate hub entries, none latest → highest version wins",
			kind: gwmodels.PolicyCatalogKindLLM,
			installed: installedPolicies{
				Reporting: []gatewayRef{gwA},
			},
			hub: []HubPolicy{
				{Name: "pii-mask", Version: "v1.1", Categories: []string{"AI"}},
				{Name: "pii-mask", Version: "v1.10", Categories: []string{"AI"}},
				{Name: "pii-mask", Version: "v1.2", Categories: []string{"AI"}},
			}, hubOK: true,
			want: []want{{"pii-mask", gwmodels.PolicyCatalogStatusNotInstalled, gwmodels.PolicyCatalogSourceHub, "v1.10", nil}},
		},
		{
			name: "ordering → installed before not_installed, then by name",
			kind: gwmodels.PolicyCatalogKindLLM,
			installed: installedPolicies{
				ByName: map[string][]llmPolicyManifestItem{
					"zeta": {manifest("zeta", "v1.0.0")}, "alpha": {manifest("alpha", "v1.0.0")},
				},
				Reporting: []gatewayRef{gwA},
			},
			hub: []HubPolicy{
				{Name: "beta", Version: "v1.0", Categories: []string{"Guardrails"}},
				{Name: "aaa", Version: "v1.0", Categories: []string{"AI"}},
			}, hubOK: true,
			want: []want{
				{"alpha", gwmodels.PolicyCatalogStatusInstalled, gwmodels.PolicyCatalogSourceHub, "v1.0.0", nil},
				{"zeta", gwmodels.PolicyCatalogStatusInstalled, gwmodels.PolicyCatalogSourceHub, "v1.0.0", nil},
				{"aaa", gwmodels.PolicyCatalogStatusNotInstalled, gwmodels.PolicyCatalogSourceHub, "v1.0", nil},
				{"beta", gwmodels.PolicyCatalogStatusNotInstalled, gwmodels.PolicyCatalogSourceHub, "v1.0", nil},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildPolicyCatalog(tt.kind, tt.installed, tt.hub, tt.hubOK)
			gotWant := make([]want, 0, len(got))
			for _, item := range got {
				gotWant = append(gotWant, want{item.Name, item.Status, item.Source, item.Version, item.MissingOn})
				assert.NotNil(t, item.Categories, "categories must never be nil: %s", item.Name)
			}
			assert.Equal(t, tt.want, gotWant)
		})
	}
}

func TestBuildPolicyCatalog_InstalledItemDetails(t *testing.T) {
	installed := installedPolicies{
		ByName: map[string][]llmPolicyManifestItem{
			"pii-mask": {{
				Name: "pii-mask", Version: "v1.0.1", DisplayName: "", Description: "gw desc",
				Parameters:       map[string]interface{}{"p": 1},
				SystemParameters: map[string]interface{}{"s": 2},
			}},
		},
	}
	hub := []HubPolicy{{Name: "pii-mask", Version: "v1.0", DisplayName: "PII Hub", Description: "hub desc", Categories: []string{"AI"}}}

	got := buildPolicyCatalog(gwmodels.PolicyCatalogKindLLM, installed, hub, true)

	assert.Len(t, got, 1)
	assert.Equal(t, "PII Hub", got[0].DisplayName, "falls back to hub display name")
	assert.Equal(t, "gw desc", got[0].Description)
	assert.Equal(t, []string{"AI"}, got[0].Categories)
	assert.Equal(t, map[string]interface{}{"p": 1}, got[0].Parameters)
	assert.Equal(t, map[string]interface{}{"s": 2}, got[0].SystemParameters)
}

// A custom policy on only some gateways is disabled, but still shows the name, version and description the gateways
// that have it reported, instead of the raw policy name with no version.
func TestBuildPolicyCatalog_PartialCustomUsesSightedDefinition(t *testing.T) {
	gwB := gatewayRef{ID: "b", Name: "gw-b"}
	installed := installedPolicies{
		ByName: map[string][]llmPolicyManifestItem{},
		Custom: map[string]map[string]bool{"my-guard": {"v1": true}},
		Partial: map[string][]partialPolicy{"my-guard": {{
			Item: llmPolicyManifestItem{
				Name: "my-guard", Version: "v1.2.0", DisplayName: "My Guard", Description: "gw desc",
				Parameters: map[string]interface{}{"p": 1},
			},
			MissingOn: []gatewayRef{gwB},
		}}},
	}

	for _, kind := range []gwmodels.PolicyCatalogKind{gwmodels.PolicyCatalogKindLLM, gwmodels.PolicyCatalogKindMCP} {
		got := buildPolicyCatalog(kind, installed, nil, true)

		assert.Len(t, got, 1, kind)
		assert.Equal(t, gwmodels.PolicyCatalogStatusNotInstalled, got[0].Status)
		assert.Equal(t, gwmodels.PolicyCatalogSourceCustom, got[0].Source)
		assert.Equal(t, "v1.2.0", got[0].Version)
		assert.Equal(t, "My Guard", got[0].DisplayName)
		assert.Equal(t, "gw desc", got[0].Description)
		assert.Equal(t, []gatewayRef{gwB}, got[0].MissingOn)
		assert.Nil(t, got[0].Parameters, "a disabled row carries no settings form")
	}
}

// When the hub happens to know a custom policy's name, the gateway's own definition still wins for the row.
func TestBuildPolicyCatalog_PartialCustomPrefersGatewayOverHub(t *testing.T) {
	installed := installedPolicies{
		ByName: map[string][]llmPolicyManifestItem{},
		Custom: map[string]map[string]bool{"my-guard": {"v1": true}},
		Partial: map[string][]partialPolicy{"my-guard": {{
			Item:      llmPolicyManifestItem{Name: "my-guard", Version: "v1.2.0", DisplayName: "My Guard", Description: "gw desc"},
			MissingOn: []gatewayRef{{ID: "b", Name: "gw-b"}},
		}}},
	}
	hub := []HubPolicy{{Name: "my-guard", Version: "1.0", DisplayName: "Hub Guard", Description: "hub desc", Categories: []string{"AI"}}}

	got := buildPolicyCatalog(gwmodels.PolicyCatalogKindMCP, installed, hub, true)

	assert.Len(t, got, 1)
	assert.Equal(t, "v1.2.0", got[0].Version)
	assert.Equal(t, "My Guard", got[0].DisplayName)
	assert.Equal(t, "gw desc", got[0].Description)
	assert.Equal(t, []string{"AI"}, got[0].Categories)
}

// An installed row with no description of its own shows the hub's.
func TestBuildPolicyCatalog_InstalledDescriptionFallsBackToHub(t *testing.T) {
	installed := installedPolicies{
		ByName: map[string][]llmPolicyManifestItem{"pii-mask": {{Name: "pii-mask", Version: "v1.0.1"}}},
	}
	hub := []HubPolicy{{Name: "pii-mask", Version: "v1.0", Description: "hub desc", Categories: []string{"AI"}}}

	got := buildPolicyCatalog(gwmodels.PolicyCatalogKindLLM, installed, hub, true)

	assert.Len(t, got, 1)
	assert.Equal(t, "hub desc", got[0].Description)
}

// A partial non-custom policy the hub does not know is a disabled row built from the gateways' own definition.
func TestBuildPolicyCatalog_PartialUnknownNonCustomRowDetails(t *testing.T) {
	gwB := gatewayRef{ID: "b", Name: "gw-b"}
	installed := installedPolicies{
		Partial: map[string][]partialPolicy{
			"mystery": {{
				Item: llmPolicyManifestItem{
					Name: "mystery", Version: "v1.4.0", DisplayName: "Mystery", Description: "gw desc",
					Parameters: map[string]interface{}{"p": 1},
				},
				MissingOn: []gatewayRef{gwB},
			}},
			"bare": {{Item: llmPolicyManifestItem{Name: "bare", Version: "v1.0.0"}, MissingOn: []gatewayRef{gwB}}},
		},
	}

	got := buildPolicyCatalog(gwmodels.PolicyCatalogKindLLM, installed, nil, true)

	assert.Len(t, got, 2)
	assert.Equal(t, "bare", got[0].Name)
	assert.Equal(t, "bare", got[0].DisplayName, "falls back to the bare name")
	assert.Equal(t, "mystery", got[1].Name)
	assert.Equal(t, "Mystery", got[1].DisplayName)
	assert.Equal(t, "gw desc", got[1].Description)
	assert.Equal(t, "v1.4.0", got[1].Version)
	assert.Equal(t, []string{}, got[1].Categories)
	assert.Nil(t, got[1].Parameters)
	assert.Equal(t, []gatewayRef{gwB}, got[1].MissingOn)
	assert.Equal(t, gwmodels.PolicyCatalogSourceHub, got[1].Source)
	assert.Equal(t, gwmodels.PolicyCatalogStatusNotInstalled, got[1].Status)
}

// The subscription policies an MCP proxy's plans rely on are listed in the MCP catalog, and never the LLM one, when
// the gateways report the expected major version.
func TestBuildPolicyCatalog_GatewayOnlyMCPPolicies(t *testing.T) {
	gwA, gwB := gatewayRef{ID: "a", Name: "A"}, gatewayRef{ID: "b", Name: "B"}
	installed := installedPolicies{
		ByName: map[string][]llmPolicyManifestItem{
			"subscription-validation": {{
				Name: "subscription-validation", Version: "v2.0.1",
				Parameters: map[string]interface{}{"p": 1},
			}},
			"word-count": {{Name: "word-count", Version: "v1.0.0"}},
		},
		Partial: map[string][]partialPolicy{"subscription-tool-ratelimit": {{
			Item:      llmPolicyManifestItem{Name: "subscription-tool-ratelimit", Version: "v1.0.0"},
			MissingOn: []gatewayRef{gwB},
		}}},
		Reporting: []gatewayRef{gwA, gwB},
	}

	for _, hubOK := range []bool{true, false} {
		mcp := buildPolicyCatalog(gwmodels.PolicyCatalogKindMCP, installed, nil, hubOK)
		names := map[string]gwmodels.PolicyCatalogItem{}
		for _, item := range mcp {
			names[item.Name] = item
		}
		validation, ok := names["subscription-validation"]
		require.True(t, ok, "hubOK=%v: an installed subscription policy is in the MCP catalog", hubOK)
		assert.Equal(t, gwmodels.PolicyCatalogStatusInstalled, validation.Status)
		assert.Equal(t, gwmodels.PolicyCatalogSourceHub, validation.Source)
		assert.Equal(t, "v2.0.1", validation.Version)
		assert.Equal(t, "Subscription Validation", validation.DisplayName)
		assert.NotEmpty(t, validation.Description)
		assert.Equal(t, []string{"MCP", "Subscription"}, validation.Categories)
		assert.Equal(t, map[string]interface{}{"p": 1}, validation.Parameters, "the gateway's own schema is kept")

		ratelimit, ok := names["subscription-tool-ratelimit"]
		require.True(t, ok, "hubOK=%v: one on only some gateways is a disabled MCP row", hubOK)
		assert.Equal(t, gwmodels.PolicyCatalogStatusNotInstalled, ratelimit.Status)
		assert.Equal(t, "Subscription Tool Rate Limit", ratelimit.DisplayName)
		assert.Equal(t, []gatewayRef{gwB}, ratelimit.MissingOn)

		for _, item := range buildPolicyCatalog(gwmodels.PolicyCatalogKindLLM, installed, nil, hubOK) {
			assert.NotContains(t, []string{"subscription-validation", "subscription-tool-ratelimit"}, item.Name,
				"hubOK=%v: subscription policies are never guardrails", hubOK)
		}
	}
	for _, item := range buildPolicyCatalog(gwmodels.PolicyCatalogKindMCP, installed, nil, true) {
		assert.NotEqual(t, "word-count", item.Name, "other policies the hub does not know stay LLM only")
	}
}

// Another major of a subscription policy is not described by the table and follows the usual rules. At the table's
// major it stays MCP only whatever the hub's categories say; a hub entry listing it under MCP supplies its display
// fields.
func TestBuildPolicyCatalog_GatewayOnlyMCPPolicyIgnoresHubCategories(t *testing.T) {
	gwA, gwB := gatewayRef{ID: "a", Name: "A"}, gatewayRef{ID: "b", Name: "B"}
	installedAt := func(version string) installedPolicies {
		return installedPolicies{
			ByName: map[string][]llmPolicyManifestItem{
				"subscription-validation": {{Name: "subscription-validation", Version: version}},
			},
			Reporting: []gatewayRef{gwA},
		}
	}
	partialAt := func(version string) installedPolicies {
		return installedPolicies{
			Partial: map[string][]partialPolicy{"subscription-validation": {{
				Item:      llmPolicyManifestItem{Name: "subscription-validation", Version: version},
				MissingOn: []gatewayRef{gwB},
			}}},
			Reporting: []gatewayRef{gwA, gwB},
		}
	}

	assert.Empty(t, buildPolicyCatalog(gwmodels.PolicyCatalogKindMCP, installedAt("v3.0.0"), nil, true),
		"another major is not matched")

	hub := []HubPolicy{{
		Name: "subscription-validation", Version: "v2.1", DisplayName: "From Hub",
		Categories: []string{"Security", "AI"}, IsLatest: true,
	}}
	for name, installed := range map[string]installedPolicies{"installed": installedAt("v2.0.1"), "partial": partialAt("v2.0.1")} {
		got := buildPolicyCatalog(gwmodels.PolicyCatalogKindMCP, installed, hub, true)
		require.Len(t, got, 1, name)
		assert.Equal(t, "Subscription Validation", got[0].DisplayName, "%s: a hub entry outside MCP does not describe it", name)
		assert.Equal(t, "v2.0.1", got[0].Version, name)
		assert.Empty(t, buildPolicyCatalog(gwmodels.PolicyCatalogKindLLM, installed, hub, true),
			"%s: never in the LLM catalog, whatever the hub's categories", name)
	}
	assert.Equal(t, gwmodels.PolicyCatalogStatusInstalled,
		buildPolicyCatalog(gwmodels.PolicyCatalogKindMCP, installedAt("v2.0.1"), hub, true)[0].Status)
	partial := buildPolicyCatalog(gwmodels.PolicyCatalogKindMCP, partialAt("v2.0.1"), hub, true)[0]
	assert.Equal(t, gwmodels.PolicyCatalogStatusNotInstalled, partial.Status)
	assert.Equal(t, []gatewayRef{gwB}, partial.MissingOn)

	hub[0].Categories = []string{"MCP"}
	got := buildPolicyCatalog(gwmodels.PolicyCatalogKindMCP, installedAt("v2.0.1"), hub, true)
	require.Len(t, got, 1)
	assert.Equal(t, "From Hub", got[0].DisplayName)
	assert.Equal(t, gwmodels.PolicyCatalogStatusInstalled, got[0].Status)
}

// A name installed at v1 everywhere with v2 on only gateway A keeps its installed v1 row and gets a disabled v2 row
// naming B; once B reports v2 as well, v2 is installed too.
func TestBuildPolicyCatalog_PartialMajorBesideInstalledMajor(t *testing.T) {
	hub := staticHub{policies: []HubPolicy{{Name: "pii-mask", Version: "v2.0.0", Categories: []string{"AI"}, IsLatest: true}}, ok: true}
	pii := func(version string) map[string]interface{} {
		return map[string]interface{}{"name": "pii-mask", "version": version}
	}
	gw := func(name string, policies ...map[string]interface{}) *gwmodels.Gateway {
		g := gatewayWithLLMPolicyManifest(policies...)
		g.UUID, g.Name, g.DisplayName = uuid.New(), name, name
		return g
	}
	catalogFor := func(gateways ...*gwmodels.Gateway) []gwmodels.PolicyCatalogItem {
		repo := &gwrepomocks.GatewayRepositoryMock{
			ListWithFiltersCtxFunc: func(context.Context, gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
				return gateways, nil
			},
		}
		resp, err := buildCatalogResponse(context.Background(), gwmodels.PolicyCatalogKindLLM, repo, nil, hub, "org", nil)
		require.NoError(t, err)
		return resp.List
	}

	a, b := gw("a", pii("v1.0.0"), pii("v2.0.0")), gw("b", pii("v1.0.0"))
	list := catalogFor(a, b)
	require.Len(t, list, 2)
	assert.Equal(t, "v1.0.0", list[0].Version)
	assert.Equal(t, gwmodels.PolicyCatalogStatusInstalled, list[0].Status)
	assert.Equal(t, "v2.0.0", list[1].Version)
	assert.Equal(t, gwmodels.PolicyCatalogStatusNotInstalled, list[1].Status)
	assert.Equal(t, []gatewayRef{{ID: b.UUID.String(), Name: "b"}}, list[1].MissingOn)

	list = catalogFor(a, gw("b", pii("v1.0.0"), pii("v2.0.0")))
	require.Len(t, list, 2)
	for i, want := range []string{"v1.0.0", "v2.0.0"} {
		assert.Equal(t, want, list[i].Version)
		assert.Equal(t, gwmodels.PolicyCatalogStatusInstalled, list[i].Status)
	}
}

// A hub row reports only the gateways lacking its own major; with no checked gateway at that major its missingOn is
// empty, even when some gateways have another major.
func TestBuildPolicyCatalog_HubRowMissingOnUsesItsMajor(t *testing.T) {
	gwA, gwB := gatewayRef{ID: "a", Name: "A"}, gatewayRef{ID: "b", Name: "B"}
	installed := installedPolicies{
		Partial: map[string][]partialPolicy{"pii-mask": {{
			Item: llmPolicyManifestItem{Name: "pii-mask", Version: "v1.0.0"}, MissingOn: []gatewayRef{gwB},
		}}},
		Reporting: []gatewayRef{gwA, gwB},
	}
	hub := []HubPolicy{{Name: "pii-mask", Version: "v2.0.0", Categories: []string{"AI"}, IsLatest: true}}

	got := buildPolicyCatalog(gwmodels.PolicyCatalogKindLLM, installed, hub, true)

	require.Len(t, got, 2)
	assert.Equal(t, "v1.0.0", got[0].Version)
	assert.Equal(t, []gatewayRef{gwB}, got[0].MissingOn)
	assert.Equal(t, "v2.0.0", got[1].Version)
	assert.Empty(t, got[1].MissingOn, "no checked gateway has v2")
}

// Ownership is per major: an organization's v2 of a name is custom, while the hub's v1 of it keeps its hub source and
// its hub kind.
func TestBuildPolicyCatalog_CustomIsPerMajor(t *testing.T) {
	installed := installedPolicies{
		ByName: map[string][]llmPolicyManifestItem{"p": {
			{Name: "p", Version: "v1.0.0"},
			{Name: "p", Version: "v2.0.0"},
		}},
		Custom:    map[string]map[string]bool{"p": {"v2": true}},
		Reporting: []gatewayRef{{ID: "a", Name: "A"}},
	}
	hub := []HubPolicy{{Name: "p", Version: "v1.0.0", Categories: []string{"AI"}, IsLatest: true}}

	llm := buildPolicyCatalog(gwmodels.PolicyCatalogKindLLM, installed, hub, true)
	require.Len(t, llm, 2)
	assert.Equal(t, gwmodels.PolicyCatalogSourceHub, llm[0].Source, "v1")
	assert.Equal(t, gwmodels.PolicyCatalogSourceCustom, llm[1].Source, "v2")

	mcp := buildPolicyCatalog(gwmodels.PolicyCatalogKindMCP, installed, hub, true)
	require.Len(t, mcp, 1, "the hub's AI-only v1 stays out of the MCP catalog")
	assert.Equal(t, "v2.0.0", mcp[0].Version)
	assert.Equal(t, gwmodels.PolicyCatalogSourceCustom, mcp[0].Source)
}

// A subscription policy at its table major stays out of the LLM catalog even when an organization manages it, installed
// or partial; other custom policies stay in both kinds.
func TestBuildPolicyCatalog_CustomGatewayOnlyMCPPolicyIsNeverLLM(t *testing.T) {
	gwA, gwB := gatewayRef{ID: "a", Name: "A"}, gatewayRef{ID: "b", Name: "B"}
	installed := installedPolicies{
		ByName: map[string][]llmPolicyManifestItem{
			"subscription-validation": {{Name: "subscription-validation", Version: "v2.0.1"}},
			"my-guard":                {{Name: "my-guard", Version: "v1.0.0"}},
		},
		Partial: map[string][]partialPolicy{"subscription-tool-ratelimit": {{
			Item:      llmPolicyManifestItem{Name: "subscription-tool-ratelimit", Version: "v1.0.0"},
			MissingOn: []gatewayRef{gwB},
		}}},
		Custom: map[string]map[string]bool{
			"subscription-validation":     {"v2": true},
			"subscription-tool-ratelimit": {"v1": true},
			"my-guard":                    {"v1": true},
		},
		Reporting: []gatewayRef{gwA, gwB},
	}
	names := func(kind gwmodels.PolicyCatalogKind) []string {
		var out []string
		for _, item := range buildPolicyCatalog(kind, installed, nil, true) {
			out = append(out, item.Name)
		}
		return out
	}

	assert.Equal(t, []string{"my-guard"}, names(gwmodels.PolicyCatalogKindLLM))
	assert.ElementsMatch(t, []string{"my-guard", "subscription-validation", "subscription-tool-ratelimit"},
		names(gwmodels.PolicyCatalogKindMCP))
}

// A hub entry alone does not list a subscription policy: it needs a gateway report, installed or partial.
func TestBuildPolicyCatalog_GatewayOnlyMCPPolicyNeedsAGatewayReport(t *testing.T) {
	gwA, gwB := gatewayRef{ID: "a", Name: "A"}, gatewayRef{ID: "b", Name: "B"}
	hub := []HubPolicy{{
		Name: "subscription-validation", Version: "v2.1.0", DisplayName: "From Hub",
		Categories: []string{"MCP"}, IsLatest: true,
	}}

	assert.Empty(t, buildPolicyCatalog(gwmodels.PolicyCatalogKindMCP,
		installedPolicies{Reporting: []gatewayRef{gwA}}, hub, true), "no gateway reports it")

	partial := installedPolicies{
		Partial: map[string][]partialPolicy{"subscription-validation": {{
			Item:      llmPolicyManifestItem{Name: "subscription-validation", Version: "v2.0.1"},
			MissingOn: []gatewayRef{gwB},
		}}},
		Reporting: []gatewayRef{gwA, gwB},
	}
	got := buildPolicyCatalog(gwmodels.PolicyCatalogKindMCP, partial, hub, true)
	require.Len(t, got, 1)
	assert.Equal(t, gwmodels.PolicyCatalogStatusNotInstalled, got[0].Status)
	assert.Equal(t, "From Hub", got[0].DisplayName)
	assert.Equal(t, []gatewayRef{gwB}, got[0].MissingOn)
}

type staticHub struct {
	policies []HubPolicy
	ok       bool
}

func (h staticHub) Snapshot(context.Context) ([]HubPolicy, bool) { return h.policies, h.ok }

// availabilityKnown tells the console whether installed/not_installed means anything: it is false only when none of
// the checked gateways has reported a manifest.
func TestBuildCatalogResponse_AvailabilityKnown(t *testing.T) {
	hub := staticHub{policies: []HubPolicy{{Name: "pii-mask", Version: "v1.0", Categories: []string{"AI"}, IsLatest: true}}, ok: true}
	reported := gatewayWithLLMPolicyManifest(map[string]interface{}{"name": "pii-mask", "version": "v1.0.0"})
	reported.UUID = uuid.New()
	silent := &gwmodels.Gateway{UUID: uuid.New()}

	for name, tc := range map[string]struct {
		gateways      []*gwmodels.Gateway
		wantKnown     bool
		wantInstalled bool
	}{
		"one gateway reported":  {[]*gwmodels.Gateway{reported}, true, true},
		"one reported, one not": {[]*gwmodels.Gateway{reported, silent}, true, true},
		"none reported":         {[]*gwmodels.Gateway{silent}, false, false},
		"no gateways at all":    {nil, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			repo := &gwrepomocks.GatewayRepositoryMock{
				ListWithFiltersCtxFunc: func(context.Context, gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
					return tc.gateways, nil
				},
			}

			resp, err := buildCatalogResponse(context.Background(), gwmodels.PolicyCatalogKindLLM, repo, nil, hub, "org", nil)

			require.NoError(t, err)
			assert.Equal(t, tc.wantKnown, resp.AvailabilityKnown)
			require.Len(t, resp.List, 1)
			assert.Equal(t, tc.wantInstalled, resp.List[0].Status == gwmodels.PolicyCatalogStatusInstalled)
		})
	}
}

// Two gateways with a custom policy at different majors: the MCP catalog must not list it installed at either, and
// each major names the gateway lacking it. Every gateway with both majors lists each installed.
func TestBuildPolicyCatalog_CustomPolicyMajors(t *testing.T) {
	hub := staticHub{ok: true}
	custom := func(version string) map[string]interface{} {
		return map[string]interface{}{"name": "my-guard", "version": version, "managedBy": "organization"}
	}
	gw := func(name string, policies ...map[string]interface{}) *gwmodels.Gateway {
		g := gatewayWithLLMPolicyManifest(policies...)
		g.UUID, g.Name, g.DisplayName = uuid.New(), name, name
		return g
	}
	catalogFor := func(gateways ...*gwmodels.Gateway) []gwmodels.PolicyCatalogItem {
		repo := &gwrepomocks.GatewayRepositoryMock{
			ListWithFiltersCtxFunc: func(context.Context, gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
				return gateways, nil
			},
		}
		resp, err := buildCatalogResponse(context.Background(), gwmodels.PolicyCatalogKindMCP, repo, nil, hub, "org", nil)
		require.NoError(t, err)
		return resp.List
	}

	t.Run("different majors", func(t *testing.T) {
		a, b := gw("a", custom("v1.0.0")), gw("b", custom("v2.0.0"))
		list := catalogFor(a, b)
		require.Len(t, list, 2)
		for i, want := range []struct {
			version string
			missing *gwmodels.Gateway
		}{{"v1.0.0", b}, {"v2.0.0", a}} {
			assert.Equal(t, gwmodels.PolicyCatalogStatusNotInstalled, list[i].Status)
			assert.Equal(t, want.version, list[i].Version)
			assert.Equal(t, []gatewayRef{{ID: want.missing.UUID.String(), Name: want.missing.Name}}, list[i].MissingOn)
		}
	})

	t.Run("both majors everywhere", func(t *testing.T) {
		list := catalogFor(gw("a", custom("v1.0.0"), custom("v2.0.0")), gw("b", custom("v1.0.0"), custom("v2.0.0")))
		require.Len(t, list, 2)
		for i, want := range []string{"v1.0.0", "v2.0.0"} {
			assert.Equal(t, want, list[i].Version)
			assert.Equal(t, gwmodels.PolicyCatalogStatusInstalled, list[i].Status)
		}
	})
}
