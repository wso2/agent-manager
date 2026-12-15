// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

package services

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/client"
	"github.com/wso2/agent-manager/agent-manager-service/models"
)

func a2aInput() A2AAgentDeploymentInput {
	return A2AAgentDeploymentInput{
		ArtifactName: "checkout-trip-planner-0192f4c19a7d7c3e",
		DisplayName:  "Trip Planner",
		AgentName:    "trip-planner",
		UpstreamURL:  "http://trip-planner.dp-default:9099",
		Policies: []map[string]interface{}{
			client.CORSPolicy([]string{"*"}, []string{"GET", "POST", "OPTIONS"}, []string{"Content-Type", "A2A-Version"}, false),
			client.APIKeyAuthPolicy(),
		},
	}
}

// The emitted resource is a cross-repo contract with the gateway. A golden file
// is what makes a drift in it visible in a diff rather than at runtime.
func TestGenerateA2AAgentDeploymentYAMLMatchesGolden(t *testing.T) {
	got, err := generateA2AAgentDeploymentYAML(a2aInput())
	require.NoError(t, err)

	goldenPath := filepath.Join("testdata", "a2a_agent_golden.yaml")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		require.NoError(t, os.WriteFile(goldenPath, []byte(got), 0o600))
	}
	want, err := os.ReadFile(goldenPath)
	require.NoError(t, err)
	assert.Equal(t, string(want), got)
}

// Both transports, in this order, at these prefixes when nothing says otherwise.
func TestBuildA2AAgentDeploymentYAMLTransports(t *testing.T) {
	got, err := buildA2AAgentDeploymentYAML(a2aInput())
	require.NoError(t, err)

	transports := got.Spec.A2A.OperationConfigs.Transports
	require.Len(t, transports, 2)
	assert.Equal(t, "JSONRPC", transports[0].ProtocolBinding)
	assert.Equal(t, "/rpc", transports[0].PathPrefix)
	assert.Equal(t, "HTTP+JSON", transports[1].ProtocolBinding)
	assert.Equal(t, "/rest", transports[1].PathPrefix)
	assert.Equal(t, "1.0", got.Spec.A2A.ProtocolVersion)
}

// Without card policies there is nothing to say about the card: the gateway's
// passthrough-with-rewrite default is what every A2A agent wants.
func TestGenerateA2AAgentDeploymentYAMLOmitsCardWithoutPoliciesAndResilience(t *testing.T) {
	got, err := generateA2AAgentDeploymentYAML(a2aInput())
	require.NoError(t, err)
	assert.NotContains(t, got, "agentCard")
	assert.NotContains(t, got, "resilience")
}

// The card block carries only its policy list. Mode, path and rewriteUrls stay
// unset so the gateway's passthrough-with-rewrite default still applies.
func TestGenerateA2AAgentDeploymentYAMLWritesOnlyCardPolicies(t *testing.T) {
	in := a2aInput()
	in.CardPolicies = buildCardPolicies(models.CardCORS{Enabled: true, AllowOrigins: []string{"https://client.example"}, AllowHeaders: []string{"Content-Type"}})
	got, err := generateA2AAgentDeploymentYAML(in)
	require.NoError(t, err)

	goldenPath := filepath.Join("testdata", "a2a_agent_card_cors_golden.yaml")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		require.NoError(t, os.WriteFile(goldenPath, []byte(got), 0o600))
	}
	want, err := os.ReadFile(goldenPath)
	require.NoError(t, err)
	assert.Equal(t, string(want), got)

	for _, forbidden := range []string{"mode:", "rewriteUrls", "signing", "protected", "resilience"} {
		assert.NotContains(t, got, forbidden)
	}
}

func TestBuildCardPolicies(t *testing.T) {
	assert.Nil(t, buildCardPolicies(models.CardCORS{Enabled: false, AllowOrigins: []string{"*"}}), "disabled")
	assert.Nil(t, buildCardPolicies(models.CardCORS{Enabled: true}), "enabled without origins")

	got := buildCardPolicies(models.CardCORS{Enabled: true, AllowOrigins: []string{"*"}, AllowHeaders: []string{"Content-Type"}})
	require.Len(t, got, 1)
	assert.Equal(t, "cors", got[0]["name"])
	params := got[0]["params"].(map[string]interface{})
	assert.Equal(t, []string{"GET", "OPTIONS"}, params["allowedMethods"])
}

// Card CORS is independent of operation CORS: the card can be public while the
// operation routes allow no cross-origin callers at all.
func TestBuildCardPoliciesIndependentOfAgentCORS(t *testing.T) {
	cfg := &models.AgentConfig{CORSEnabled: false}
	cfg.SetCardCORSOverride(&models.CardCORS{Enabled: true, AllowOrigins: []string{"*"}, AllowHeaders: []string{"Content-Type"}})
	assert.Len(t, buildCardPolicies(cfg.EffectiveCardCORS()), 1)
	assert.Empty(t, buildPolicies(resolveAPIConfig(cfg, nil, nil, nil, nil, false)))
}

func TestBuildA2AAgentDeploymentYAMLContextIsAgentName(t *testing.T) {
	got, err := buildA2AAgentDeploymentYAML(a2aInput())
	require.NoError(t, err)
	assert.Equal(t, "/trip-planner", got.Spec.Context)
	assert.Equal(t, "v1.0", got.Spec.Version)
	assert.Equal(t, "Trip Planner", got.Spec.DisplayName)
	assert.Equal(t, "checkout-trip-planner-0192f4c19a7d7c3e", got.Metadata.Name)
}

// An empty upstream would produce an Agent that routes nowhere. Refuse rather
// than publish it — the reconciler retries until the binding reports one.
func TestBuildA2AAgentDeploymentYAMLRefusesEmptyUpstream(t *testing.T) {
	in := a2aInput()
	in.UpstreamURL = "   "
	_, err := buildA2AAgentDeploymentYAML(in)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "upstream")
}

// The gateway parses these values verbatim; unmarshalling the emitted document
// back is what proves the yaml tags are what the contract needs.
func TestGenerateA2AAgentDeploymentYAMLRoundTrips(t *testing.T) {
	out, err := generateA2AAgentDeploymentYAML(a2aInput())
	require.NoError(t, err)

	var back A2AAgentDeploymentYAML
	require.NoError(t, yaml.Unmarshal([]byte(out), &back))
	assert.Equal(t, apiVersionA2AAgent, back.ApiVersion)
	assert.Equal(t, kindA2AAgent, back.Kind)
	assert.Equal(t, "http://trip-planner.dp-default:9099", back.Spec.Upstream.URL)
	require.Len(t, back.Spec.A2A.OperationConfigs.Policies, 2)
	assert.Equal(t, "cors", back.Spec.A2A.OperationConfigs.Policies[0]["name"])
}

// proxiedA2AInput is an external agent fronted at derived routes, with a stored upstream secret.
func proxiedA2AInput() A2AAgentDeploymentInput {
	in := a2aInput()
	in.ArtifactName = "checkout-weather-0192f4c19a7d7c3e"
	in.DisplayName, in.AgentName = "weather", "weather"
	in.UpstreamURL = "https://agent.example/team"
	in.Transports = []A2ATransport{{ProtocolBinding: "JSONRPC", PathPrefix: "/a2a/jsonrpc"}, {ProtocolBinding: "HTTP+JSON"}}
	authType, header, secret := models.AuthTypeAPIKey, "X-Upstream-Key", "c2VjcmV0"
	in.UpstreamAuth = &models.UpstreamAuth{Type: &authType, Header: &header, SecretRef: &secret}
	return in
}

func TestGenerateProxiedA2AAgentYAMLMatchesGolden(t *testing.T) {
	got, err := generateA2AAgentDeploymentYAML(proxiedA2AInput())
	require.NoError(t, err)

	goldenPath := filepath.Join("testdata", "a2a_agent_proxied_golden.yaml")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		require.NoError(t, os.WriteFile(goldenPath, []byte(got), 0o600))
	}
	want, err := os.ReadFile(goldenPath)
	require.NoError(t, err)
	assert.Equal(t, string(want), got)
}

// The gateway honours header and value only, and never sees secretRef: the internal API swaps it for value.
func TestGenerateProxiedA2AAgentYAMLCarriesTheSecretOnlyAsARef(t *testing.T) {
	got, err := generateA2AAgentDeploymentYAML(proxiedA2AInput())
	require.NoError(t, err)

	var doc struct {
		Spec struct {
			Upstream map[string]interface{} `yaml:"upstream"`
			A2A      struct {
				OperationConfigs struct {
					Transports []map[string]interface{} `yaml:"transports"`
				} `yaml:"operationConfigs"`
			} `yaml:"a2a"`
		} `yaml:"spec"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(got), &doc))
	assert.Equal(t, map[string]interface{}{"type": "api-key", "header": "X-Upstream-Key", "secretRef": "c2VjcmV0"},
		doc.Spec.Upstream["auth"])
	assert.NotContains(t, got, "value:")
	assert.NotContains(t, got, "hostRewrite")

	transports := doc.Spec.A2A.OperationConfigs.Transports
	require.Len(t, transports, 2)
	assert.Equal(t, "/a2a/jsonrpc", transports[0]["pathPrefix"])
	assert.NotContains(t, transports[1], "pathPrefix", "the gateway rejects an explicit empty prefix")
}

// The gateway upstream is the agent's service URL, minus the "/" OpenChoreo copies from every endpoint without a base
// path. A path that is more than that is a legacy agent's routing and stays.
func TestA2AUpstreamURL(t *testing.T) {
	for serviceURL, want := range map[string]string{
		"http://h:9099":       "http://h:9099",
		"http://h:9099/":      "http://h:9099",
		"http://h:9099/v1":    "http://h:9099/v1",
		"http://h:9099/v1/":   "http://h:9099/v1",
		"http://h:9099/api//": "http://h:9099/api",
	} {
		upstream, err := a2aUpstreamURL(serviceURL)
		require.NoError(t, err, serviceURL)
		assert.Equal(t, want, upstream, serviceURL)
		// Drifted normalises the published upstream again; a second pass must not change it, or every check re-renders.
		assert.True(t, sameA2AUpstream(upstream, upstream), serviceURL)
	}
	for _, serviceURL := range []string{"", "://bad", "/v1"} {
		_, err := a2aUpstreamURL(serviceURL)
		assert.Error(t, err, serviceURL)
	}
}

// Both bindings are published at the base path; none keeps the platform's /rpc and /rest.
func TestA2ATransportsFor(t *testing.T) {
	assert.Equal(t, a2aDefaultTransports(), a2aTransportsFor(""))
	for basePath, prefix := range map[string]string{"/": "/", "/v1": "/v1", "/v1/": "/v1", "/a2a/v1": "/a2a/v1"} {
		assert.Equal(t, []A2ATransport{
			{ProtocolBinding: "JSONRPC", PathPrefix: prefix},
			{ProtocolBinding: "HTTP+JSON", PathPrefix: prefix},
		}, a2aTransportsFor(basePath), basePath)
	}
}
