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

package gwconv_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

func ptr(s string) *string { return &s }

// mcpProxy is the proxy of the MCP server "github-mcp", named after it.
func mcpProxy() *gwmodels.MCPProxyDTO {
	created := time.Date(2026, 1, 15, 10, 30, 0, 0, time.UTC)
	updated := created.Add(time.Hour)
	return &gwmodels.MCPProxyDTO{
		ID:                "github-mcp",
		Name:              "GitHub MCP",
		Version:           "v1.0",
		Description:       ptr("GitHub MCP server proxy"),
		Context:           ptr("/github"),
		Vhost:             ptr("api.example.com"),
		McpServer:         ptr("github-mcp"),
		InCatalog:         true,
		CreatedBy:         ptr("chamila"),
		CreatedAt:         &created,
		UpdatedAt:         &updated,
		Policies:          &[]gwmodels.MCPPolicy{{Name: "log-message", Version: "v1"}},
		Gateways:          []string{"22222222-2222-2222-2222-222222222222"},
		SubscriptionPlans: &[]string{"gold"},
		Placement: []gwmodels.MCPGatewayPlacement{{
			DeploymentSummary: gwmodels.DeploymentSummary{
				GatewayID:   uuid.MustParse("22222222-2222-2222-2222-222222222222"),
				GatewayName: "egress-gw",
				Status:      gwmodels.DeploymentStatusDeployed,
				DeployedAt:  &updated,
				VHost:       "gw.example.com",
			},
		}},
	}
}

// mcpProxyDocJSON is a posted document; spec overrides the defaults below.
func mcpProxyDocJSON(t *testing.T, apiVersion, kind, name string, spec map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"apiVersion": apiVersion,
		"kind":       kind,
		"metadata":   map[string]any{"name": name},
		"spec":       spec,
	})
	require.NoError(t, err)
	return raw
}

func TestMCPProxyDocumentEnvelope(t *testing.T) {
	doc, err := gwconv.MCPProxyDocument(mcpProxy())
	require.NoError(t, err)

	assert.Equal(t, gwconv.GroupVersion, doc.ApiVersion)
	assert.Equal(t, "McpProxy", doc.Kind)
}

// The §5.2 rename: v1's id is the handle in metadata.name, and its name the label in the spec.
func TestMCPProxyDocumentRename(t *testing.T) {
	doc, err := gwconv.MCPProxyDocument(mcpProxy())
	require.NoError(t, err)

	assert.Equal(t, "github-mcp", doc.Metadata.Name)
	assert.Equal(t, "GitHub MCP", doc.Spec.DisplayName)
}

func TestMCPProxyDocumentMetadata(t *testing.T) {
	doc, err := gwconv.MCPProxyDocument(mcpProxy())
	require.NoError(t, err)

	require.NotNil(t, doc.Status.CreatedBy)
	assert.Equal(t, "chamila", *doc.Status.CreatedBy)
	require.NotNil(t, doc.Metadata.CreationTimestamp)
	assert.Equal(t, time.Date(2026, 1, 15, 10, 30, 0, 0, time.UTC), *doc.Metadata.CreationTimestamp)
	require.NotNil(t, doc.Status.UpdateTimestamp)
	assert.Equal(t, time.Date(2026, 1, 15, 11, 30, 0, 0, time.UTC), *doc.Status.UpdateTimestamp)
	assert.Nil(t, doc.Metadata.Annotations, "an organization-level proxy has no project annotation")
}

// Every spec key the document declares must arrive, or the bridge dropped one silently. The bridge does not check
// what the service does, so this proxy has both sources and the read-only lists.
func TestMCPProxyDocumentCarriesEverySpecKey(t *testing.T) {
	proxy := mcpProxy()
	proxy.Upstream = &gwmodels.MCPProxyUpstream{
		URL:  "https://mcp.example.com/mcp",
		Auth: &gwmodels.MCPProxyUpstreamAuth{Type: "api-key", Header: ptr("X-API-Key"), Value: ptr("secret")},
	}
	proxy.Resilience = &gwmodels.Resilience{}
	proxy.Security = &gwmodels.SecurityConfig{}
	proxy.McpSpecVersions = []string{"2025-06-18"}
	proxy.Tools = json.RawMessage(`[{"name":"search"}]`)
	proxy.Prompts = json.RawMessage(`[{"name":"summarize"}]`)
	proxy.Resources = json.RawMessage(`[{"uri":"file:///readme"}]`)
	doc, err := gwconv.MCPProxyDocument(proxy)
	require.NoError(t, err)

	raw, err := json.Marshal(doc.Spec)
	require.NoError(t, err)
	var got map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &got))
	for _, key := range specKeysOf(apiv1.McpProxySpec{}) {
		assert.Contains(t, got, key, "the bridge dropped spec.%s", key)
	}
	require.Len(t, doc.Spec.Policies, 1)
	assert.Equal(t, "log-message", doc.Spec.Policies[0].Name)
	assert.Equal(t, []string{"22222222-2222-2222-2222-222222222222"}, doc.Spec.Gateways)
	require.NotNil(t, doc.Spec.Upstream.Auth)
	assert.Nil(t, doc.Spec.Upstream.Auth.Value, "a read never returns the credential")
	assert.NotContains(t, string(raw), "secret")
	assert.NotContains(t, string(raw), `"endpoints"`, "a proxy has one endpoint, which is the proxy")
}

// Where the proxy runs is observed state: status.gateways, one entry per gateway.
func TestMCPProxyDocumentReportsPlacementInStatus(t *testing.T) {
	doc, err := gwconv.MCPProxyDocument(mcpProxy())
	require.NoError(t, err)

	require.NotNil(t, doc.Status)
	require.Len(t, doc.Status.Gateways, 1)
	placed := doc.Status.Gateways[0]
	assert.Equal(t, "22222222-2222-2222-2222-222222222222", placed.GatewayId)
	assert.Equal(t, "egress-gw", placed.GatewayName)
	assert.Equal(t, "DEPLOYED", placed.Status)
	require.NotNil(t, placed.Vhost)
	assert.Equal(t, "gw.example.com", *placed.Vhost)

	raw, err := json.Marshal(doc.Spec)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "environment", "the spec says nothing about environments")
	assert.NotContains(t, string(raw), "deploymentStatus", "observed state stays out of the spec")
}

// A placement that was read but is empty is reported as an empty list, not left out.
func TestMCPProxyDocumentReportsNoPlacementAsAnEmptyList(t *testing.T) {
	proxy := mcpProxy()
	proxy.Placement = []gwmodels.MCPGatewayPlacement{}

	doc, err := gwconv.MCPProxyDocument(proxy)
	require.NoError(t, err)
	require.NotNil(t, doc.Status)
	require.NotNil(t, doc.Status.Gateways)
	assert.Empty(t, doc.Status.Gateways)
}

// A project proxy carries its project as the project-id annotation, and reads it back from there.
func TestMCPProxyDocumentCarriesTheProject(t *testing.T) {
	proxy := mcpProxy()
	proxy.ProjectName = ptr("shop")

	doc, err := gwconv.MCPProxyDocument(proxy)
	require.NoError(t, err)
	require.NotNil(t, doc.Metadata.Annotations)
	assert.Equal(t, "shop", (*doc.Metadata.Annotations)[modkit.AnnotationProjectID])

	body, err := json.Marshal(doc)
	require.NoError(t, err)
	_, back, err := gwconv.MCPProxyFromDocument(body)
	require.NoError(t, err)
	require.NotNil(t, back.ProjectName)
	assert.Equal(t, "shop", *back.ProjectName)
}

func TestMCPProxyFromDocumentRefusesAnUnknownAnnotation(t *testing.T) {
	raw, err := json.Marshal(map[string]any{
		"apiVersion": gwconv.GroupVersion, "kind": "McpProxy",
		"metadata": map[string]any{"name": "github-mcp", "annotations": map[string]any{"example.com/other": "x"}},
		"spec":     map[string]any{"displayName": "GitHub MCP", "version": "v1.0", "mcpServer": "github-mcp"},
	})
	require.NoError(t, err)
	_, _, err = gwconv.MCPProxyFromDocument(raw)
	require.ErrorIs(t, err, gwconv.ErrDocument)
}

// A proxy fronts an MCP server or a URL, never both and never neither.
func TestMCPProxyFromDocumentNeedsExactlyOneSource(t *testing.T) {
	upstream := map[string]any{"url": "https://mcp.example.com/mcp"}
	for name, spec := range map[string]map[string]any{
		"neither":      {"displayName": "GitHub MCP", "version": "v1.0"},
		"both":         {"displayName": "GitHub MCP", "version": "v1.0", "mcpServer": "github-mcp", "upstream": upstream},
		"blank server": {"displayName": "GitHub MCP", "version": "v1.0", "mcpServer": " "},
		"no url":       {"displayName": "GitHub MCP", "version": "v1.0", "upstream": map[string]any{"url": " "}},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := gwconv.MCPProxyFromDocument(mcpProxyDocJSON(t, gwconv.GroupVersion, "McpProxy", "github-mcp", spec))
			require.ErrorIs(t, err, gwconv.ErrDocument)
		})
	}
}

// A URL proxy's upstream and credential arrive; the read-only lists a client sends back are dropped.
func TestMCPProxyFromDocumentTakesAnUpstream(t *testing.T) {
	_, req, err := gwconv.MCPProxyFromDocument(mcpProxyDocJSON(t, gwconv.GroupVersion, "McpProxy", "weather",
		map[string]any{
			"displayName": "Weather", "version": "v1.0",
			"upstream": map[string]any{
				"url":  "https://mcp.example.com/mcp",
				"auth": map[string]any{"type": "api-key", "header": "X-API-Key", "value": "secret"},
			},
			"tools":    []any{map[string]any{"name": "forecast"}},
			"gateways": []any{"22222222-2222-2222-2222-222222222222"},
		}))
	require.NoError(t, err)
	require.NotNil(t, req.Upstream)
	assert.Equal(t, "https://mcp.example.com/mcp", req.Upstream.URL)
	require.NotNil(t, req.Upstream.Auth)
	assert.Equal(t, "secret", *req.Upstream.Auth.Value)
	assert.Nil(t, req.Tools, "tools are what the service fetched, not what a client sends")
	assert.Equal(t, []string{"22222222-2222-2222-2222-222222222222"}, req.Gateways)
	assert.Nil(t, req.ProjectName)
}

// specKeysOf lists a generated spec type's JSON keys.
func specKeysOf(v any) []string {
	t := reflect.TypeOf(v)
	keys := make([]string, 0, t.NumField())
	for i := range t.NumField() {
		tag := t.Field(i).Tag.Get("json")
		if name, _, _ := strings.Cut(tag, ","); name != "" && name != "-" {
			keys = append(keys, name)
		}
	}
	return keys
}

func TestMCPProxyDocumentNeedsAHandle(t *testing.T) {
	_, err := gwconv.MCPProxyDocument(nil)
	require.Error(t, err)

	proxy := mcpProxy()
	proxy.ID = ""
	_, err = gwconv.MCPProxyDocument(proxy)
	require.ErrorContains(t, err, "cannot name the document")
}

func TestMCPProxyListEnvelope(t *testing.T) {
	out, err := gwconv.MCPProxyList(&gwmodels.MCPProxyListResponse{
		Count: 1,
		List: []gwmodels.MCPProxyListItem{{
			ID: ptr("github-mcp"), Name: ptr("GitHub MCP"), Version: ptr("v1.0"),
			Context: ptr("/github"), Status: ptr("deployed"), CreatedBy: ptr("chamila"),
		}},
		// v1's pagination.count is the collection total.
		Pagination: gwmodels.PaginationInfo{Count: 7, Limit: 20, Offset: 0},
	})
	require.NoError(t, err)

	require.NotNil(t, out.Count)
	assert.EqualValues(t, 1, *out.Count, "count is the page size")
	require.NotNil(t, out.Pagination)
	assert.EqualValues(t, 7, *out.Pagination.Total, "total is the collection size")
	assert.EqualValues(t, 20, *out.Pagination.Limit)
	assert.EqualValues(t, 0, *out.Pagination.Offset)

	require.Len(t, out.List, 1)
	row := out.List[0]
	assert.Equal(t, gwconv.GroupVersion, row.ApiVersion)
	assert.Equal(t, "McpProxy", row.Kind)
	assert.Equal(t, "github-mcp", row.Metadata.Name)
	assert.Equal(t, "GitHub MCP", row.Spec.DisplayName, "a list row carries the required label")
	assert.Equal(t, "v1.0", row.Spec.Version, "a list row carries the required version")
	assert.Nil(t, row.Spec.Tools, "a list row leaves the heavy block out")
}

func TestMCPProxyListEmptyIsAnArray(t *testing.T) {
	out, err := gwconv.MCPProxyList(&gwmodels.MCPProxyListResponse{})
	require.NoError(t, err)

	raw, err := json.Marshal(out)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"list":[]`, "an empty page is an array, never null")
}

func TestMCPProxyListNeedsAHandlePerRow(t *testing.T) {
	_, err := gwconv.MCPProxyList(&gwmodels.MCPProxyListResponse{
		List: []gwmodels.MCPProxyListItem{{Name: ptr("GitHub MCP")}},
	})
	require.ErrorContains(t, err, "cannot name the document")
}

func TestMCPProxyFromDocumentMapsTheRename(t *testing.T) {
	body := mcpProxyDocJSON(t, gwconv.GroupVersion, "McpProxy", "github-mcp", map[string]any{
		"displayName": "GitHub MCP", "version": "v1.0", "context": "/github", "mcpServer": "github-mcp",
	})

	doc, req, err := gwconv.MCPProxyFromDocument(body)
	require.NoError(t, err)
	assert.Equal(t, "github-mcp", doc.Metadata.Name)
	assert.Equal(t, "github-mcp", req.ID, "metadata.name is the handle the service takes")
	assert.Equal(t, "GitHub MCP", req.Name, "spec.displayName is the label the service takes")
	assert.Equal(t, "v1.0", req.Version)
	assert.Equal(t, "/github", *req.Context)
}

func TestMCPProxyFromDocumentChecksApiVersionAndKind(t *testing.T) {
	spec := map[string]any{"displayName": "GitHub MCP", "version": "v1.0", "mcpServer": "github-mcp"}
	tests := []struct {
		name       string
		apiVersion string
		kind       string
		contains   string
	}{
		{"wrong apiVersion", "v1", "McpProxy", "apiVersion must be"},
		{"wrong kind", gwconv.GroupVersion, "LlmProvider", `kind must be "McpProxy"`},
		{"no kind", gwconv.GroupVersion, "", `kind must be "McpProxy"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := gwconv.MCPProxyFromDocument(mcpProxyDocJSON(t, tc.apiVersion, tc.kind, "github-mcp", spec))
			require.ErrorIs(t, err, gwconv.ErrDocument)
			assert.ErrorContains(t, err, tc.contains)
		})
	}
}

func TestMCPProxyFromDocumentChecksRequiredFields(t *testing.T) {
	_, _, err := gwconv.MCPProxyFromDocument(mcpProxyDocJSON(t, gwconv.GroupVersion, "McpProxy", " ",
		map[string]any{"displayName": "GitHub MCP", "version": "v1.0"}))
	require.ErrorIs(t, err, gwconv.ErrDocument)
	assert.ErrorContains(t, err, "metadata.name is required")

	_, _, err = gwconv.MCPProxyFromDocument(mcpProxyDocJSON(t, gwconv.GroupVersion, "McpProxy", "github-mcp",
		map[string]any{"version": "v1.0"}))
	require.ErrorIs(t, err, gwconv.ErrDocument)
	assert.ErrorContains(t, err, "spec.displayName is required")

	// A document with no spec at all is refused on the first required field inside it.
	_, _, err = gwconv.MCPProxyFromDocument([]byte(
		`{"apiVersion":"` + gwconv.GroupVersion + `","kind":"McpProxy","metadata":{"name":"github-mcp"}}`))
	require.ErrorIs(t, err, gwconv.ErrDocument)
	assert.ErrorContains(t, err, "spec.displayName is required")
}

// An absent gateways key leaves the placement alone; a declared empty one undeploys. Collapsing the two would
// silently take the proxy off every gateway.
func TestMCPProxyFromDocumentKeepsGatewaysOmittedApartFromEmpty(t *testing.T) {
	spec := map[string]any{"displayName": "GitHub MCP", "version": "v1.0", "mcpServer": "github-mcp"}

	_, omitted, err := gwconv.MCPProxyFromDocument(mcpProxyDocJSON(t, gwconv.GroupVersion, "McpProxy", "github-mcp", spec))
	require.NoError(t, err)
	assert.Nil(t, omitted.Gateways, "an absent key stays absent")

	spec["gateways"] = []any{}
	_, declared, err := gwconv.MCPProxyFromDocument(mcpProxyDocJSON(t, gwconv.GroupVersion, "McpProxy", "github-mcp", spec))
	require.NoError(t, err)
	require.NotNil(t, declared.Gateways, "a declared empty list is not an absent one")
	assert.Empty(t, declared.Gateways)
}

// A flat body rendered as a document and read back must be the same body.
func TestMCPProxyRoundTripThroughTheDocument(t *testing.T) {
	proxy := mcpProxy()
	doc, err := gwconv.MCPProxyDocument(proxy)
	require.NoError(t, err)

	body, err := json.Marshal(doc)
	require.NoError(t, err)
	_, back, err := gwconv.MCPProxyFromDocument(body)
	require.NoError(t, err)

	assert.Equal(t, proxy.ID, back.ID)
	assert.Equal(t, proxy.Name, back.Name)
	assert.Equal(t, proxy.Version, back.Version)
	assert.Equal(t, proxy.Description, back.Description)
	assert.Equal(t, proxy.Context, back.Context)
	assert.Equal(t, proxy.Vhost, back.Vhost)
	assert.Equal(t, proxy.McpServer, back.McpServer)
	assert.Equal(t, proxy.InCatalog, back.InCatalog)
	assert.Equal(t, proxy.Policies, back.Policies)
	assert.Equal(t, proxy.Gateways, back.Gateways)
}

// A body that is not JSON at all is not a document the server can name a field in; the handler
// answers it with v1's message rather than a parser's.
func TestMCPProxyFromDocumentSeparatesAMalformedBody(t *testing.T) {
	_, _, err := gwconv.MCPProxyFromDocument([]byte("{"))
	require.ErrorIs(t, err, gwconv.ErrMalformedBody)
	assert.NotErrorIs(t, err, gwconv.ErrDocument)
}

func TestMCPProxyListNeedsAPage(t *testing.T) {
	_, err := gwconv.MCPProxyList(nil)
	require.ErrorContains(t, err, "no MCP proxy page")
}

// A spec key of the wrong type is refused before the service sees it.
func TestMCPProxyFromDocumentRejectsASpecTheBodyCannotTake(t *testing.T) {
	_, _, err := gwconv.MCPProxyFromDocument(mcpProxyDocJSON(t, gwconv.GroupVersion, "McpProxy", "github-mcp",
		map[string]any{"displayName": "GitHub MCP", "version": "v1.0", "mcpServer": "github-mcp", "gateways": "not-a-list"}))
	require.Error(t, err)
	assert.True(t, errors.Is(err, gwconv.ErrDocument) || errors.Is(err, gwconv.ErrMalformedBody), "%v", err)
}

func TestMCPProxyDocumentReportsManaged(t *testing.T) {
	dto := mcpProxy()
	dto.Import = &gwmodels.ImportedArtifact{SourceLabel: "edge-gw"}

	doc, err := gwconv.MCPProxyDocument(dto)
	require.NoError(t, err)
	require.NotNil(t, doc.Status)
	assert.Equal(t, &apiv1.ManagedStatus{
		Manager: "ai-gateway", ManagerDisplayName: "AI Gateway", ManagerActive: true, SourceLabel: "edge-gw",
		EditableFields: []string{"description"},
	}, doc.Status.Managed)

	dto.Import = nil
	plain, err := gwconv.MCPProxyDocument(dto)
	require.NoError(t, err)
	assert.Nil(t, plain.Status.Managed)

	bare := &gwmodels.MCPProxyDTO{ID: "bare", Name: "Bare", Import: &gwmodels.ImportedArtifact{SourceLabel: "edge-gw"}}
	out, err := gwconv.MCPProxyDocument(bare)
	require.NoError(t, err)
	require.NotNil(t, out.Status, "a managed proxy always has a status")
	assert.Equal(t, "edge-gw", out.Status.Managed.SourceLabel)
}

func TestMCPProxyListReportsManaged(t *testing.T) {
	out, err := gwconv.MCPProxyList(&gwmodels.MCPProxyListResponse{
		Count: 2,
		List: []gwmodels.MCPProxyListItem{
			{ID: ptr("imported"), Name: ptr("Imported"), Version: ptr("v1.0"), Import: &gwmodels.ImportedArtifact{SourceLabel: "edge-gw"}},
			{ID: ptr("own"), Name: ptr("Own"), Version: ptr("v1.0"), CreatedBy: ptr("chamila")},
		},
		Pagination: gwmodels.PaginationInfo{Count: 2, Limit: 20},
	})
	require.NoError(t, err)

	require.NotNil(t, out.List[0].Status)
	require.NotNil(t, out.List[0].Status.Managed)
	assert.Equal(t, "edge-gw", out.List[0].Status.Managed.SourceLabel)
	require.NotNil(t, out.List[1].Status)
	assert.Nil(t, out.List[1].Status.Managed)
}

func TestMCPProxyDocumentsOfAProjectImportEditNothing(t *testing.T) {
	dto := mcpProxy()
	dto.Import, dto.ProjectName = &gwmodels.ImportedArtifact{SourceLabel: "edge-gw"}, ptr("proj-a")

	doc, err := gwconv.MCPProxyDocument(dto)
	require.NoError(t, err)
	assert.Equal(t, []string{}, doc.Status.Managed.EditableFields, "a project proxy refuses every edit")

	list, err := gwconv.MCPProxyList(&gwmodels.MCPProxyListResponse{
		Count: 1,
		List: []gwmodels.MCPProxyListItem{{
			ID: ptr("imported"), Name: ptr("Imported"), Version: ptr("v1.0"), ProjectName: ptr("proj-a"),
			Import: &gwmodels.ImportedArtifact{SourceLabel: "edge-gw"},
		}},
		Pagination: gwmodels.PaginationInfo{Count: 1, Limit: 20},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{}, list.List[0].Status.Managed.EditableFields)
}
