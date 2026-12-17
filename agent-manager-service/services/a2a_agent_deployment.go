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
	"fmt"
	"net/url"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/models"
)

const (
	apiVersionA2AAgent = "gateway.api-platform.wso2.com/v1"
	kindA2AAgent       = "Agent"

	// a2aProtocolVersion is the single A2A version an M1 agent exposes. The
	// gateway performs no version conversion, so this is a platform constant
	// rather than a per-agent setting.
	a2aProtocolVersion = "1.0"

	// a2aAgentVersion mirrors what the api-configuration trait sets for a REST
	// agent, so A2A and REST agents keep consistent artifact versions.
	a2aAgentVersion = "v1.0"

	// The two bindings the gateway supports, at platform-chosen prefixes. There
	// is no gRPC binding. A hosted agent with a base path serves both there instead.
	a2aTransportJSONRPC  = "JSONRPC"
	a2aTransportHTTPJSON = "HTTP+JSON"
	a2aPathPrefixJSONRPC = "/rpc"
	a2aPathPrefixHTTPRPC = "/rest"
)

// a2aDefaultTransports are the platform-chosen prefixes a hosted agent without a base path is published at.
func a2aDefaultTransports() []A2ATransport {
	return []A2ATransport{
		{ProtocolBinding: a2aTransportJSONRPC, PathPrefix: a2aPathPrefixJSONRPC},
		{ProtocolBinding: a2aTransportHTTPJSON, PathPrefix: a2aPathPrefixHTTPRPC},
	}
}

// a2aUpstreamURL is the gateway upstream for a hosted agent: its service URL. OpenChoreo copies the endpoint's base path
// into it, and "/" is what every new A2A agent has, so that is dropped; the gateway fetches the card from the upstream
// root and the bindings live at the agent's A2A base path. A longer path belongs to an agent created before the base
// path existed, which is forwarded to that path and keeps being. Every trailing slash goes, so normalising a
// published upstream again leaves it as it is.
func a2aUpstreamURL(serviceURL string) (string, error) {
	parsed, err := url.Parse(serviceURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("the agent's service URL %q is not an absolute URL", serviceURL)
	}
	return parsed.Scheme + "://" + parsed.Host + strings.TrimRight(parsed.Path, "/"), nil
}

// a2aTransportsFor publishes both bindings at a hosted agent's A2A base path; none keeps /rpc and /rest.
func a2aTransportsFor(basePath string) []A2ATransport {
	if basePath == "" {
		return a2aDefaultTransports()
	}
	// AMS only saves canonical paths; the trim guards a value edited on the resource outside AMS.
	if basePath != "/" {
		basePath = strings.TrimSuffix(basePath, "/")
	}
	return []A2ATransport{
		{ProtocolBinding: a2aTransportJSONRPC, PathPrefix: basePath},
		{ProtocolBinding: a2aTransportHTTPJSON, PathPrefix: basePath},
	}
}

// A2AAgentDeploymentYAML is the kind: Agent resource agent-manager publishes to
// the gateway. It is a structural sibling of MCPProxyDeploymentYAML.
//
// Three fields are deliberately absent, or nearly so:
//
//   - agentCard, beyond public.policies. The gateway's default for a proxied
//     card is passthrough WITH URL rewriting, which is exactly what we want — an
//     un-rewritten card advertises the agent's own address and sends every
//     client past the gateway. Only the card route's policy list is written,
//     because that route sits outside operationConfigs.policies and gets no
//     CORS otherwise.
//   - resilience. The gateway disables the Agent route's request timeout by
//     default precisely because A2A streaming operations are long-lived.
//     Writing agent-manager's resilienceTimeoutSeconds here would override that
//     and sever every stream at the timeout.
//   - vhost. A platform agent answers on its per-environment host and a proxied
//     agent on the gateway's own host; a vhost naming either rejects the other's requests.
type A2AAgentDeploymentYAML struct {
	ApiVersion string                 `yaml:"apiVersion" json:"apiVersion"`
	Kind       string                 `yaml:"kind" json:"kind"`
	Metadata   DeploymentMetadata     `yaml:"metadata" json:"metadata"`
	Spec       A2AAgentDeploymentSpec `yaml:"spec" json:"spec"`
}

// A2AAgentDeploymentSpec is the spec section of the Agent resource.
type A2AAgentDeploymentSpec struct {
	DisplayName string      `yaml:"displayName" json:"displayName"`
	Version     string      `yaml:"version" json:"version"`
	Context     string      `yaml:"context" json:"context"`
	Upstream    A2AUpstream `yaml:"upstream" json:"upstream"`
	A2A         A2AConfig   `yaml:"a2a" json:"a2a"`
}

// A2AUpstream is the address the gateway dials, plus a proxied origin's credential.
type A2AUpstream struct {
	URL  string               `yaml:"url" json:"url"`
	Auth *models.UpstreamAuth `yaml:"auth,omitempty" json:"auth,omitempty"`
}

// A2AConfig carries the protocol version, the per-operation configuration and,
// when the card needs its own CORS, the public card's policy list.
type A2AConfig struct {
	ProtocolVersion  string              `yaml:"protocolVersion" json:"protocolVersion"`
	OperationConfigs A2AOperationConfigs `yaml:"operationConfigs" json:"operationConfigs"`
	AgentCard        *A2AAgentCard       `yaml:"agentCard,omitempty" json:"agentCard,omitempty"`
}

// A2AAgentCard is written only to carry public card policies; see the type
// comment on A2AAgentDeploymentYAML for why nothing else is.
type A2AAgentCard struct {
	Public A2APublicAgentCard `yaml:"public" json:"public"`
}

// A2APublicAgentCard holds the policies the gateway runs on the public card
// route, the only chain that can answer its CORS preflight.
type A2APublicAgentCard struct {
	Policies []map[string]interface{} `yaml:"policies" json:"policies"`
}

// A2AOperationConfigs holds the transport bindings and the agent-wide policy
// chain. Per-operation policy overrides exist in the gateway schema but are out
// of scope for M1.
type A2AOperationConfigs struct {
	Transports []A2ATransport           `yaml:"transports" json:"transports"`
	Policies   []map[string]interface{} `yaml:"policies" json:"policies"`
}

// A2ATransport binds one A2A protocol to a gateway path prefix, omitted when empty.
type A2ATransport struct {
	ProtocolBinding string `yaml:"protocolBinding" json:"protocolBinding"`
	PathPrefix      string `yaml:"pathPrefix,omitempty" json:"pathPrefix,omitempty"`
}

// A2AAgentDeploymentInput is everything the builder needs, already resolved.
// Keeping resolution out of the builder is what lets the emitted contract be
// tested as a pure function against a golden file.
type A2AAgentDeploymentInput struct {
	// ArtifactName is the per-environment gateway resource name; see agentGatewayName.
	ArtifactName string
	DisplayName  string
	// AgentName is the component name, which becomes the URL context.
	AgentName string
	// UpstreamURL is the release binding's service URL, or a proxied origin's base URL. Empty is an error.
	UpstreamURL string
	// Policies is the output of buildPolicies — already in the gateway's
	// {name, version, params} shape, so no translation layer is needed.
	Policies []map[string]interface{}
	// CardPolicies is the output of buildCardPolicies. Empty means no agentCard
	// block is written.
	CardPolicies []map[string]interface{}
	// Transports are where each binding is published: a proxied agent's derived routes or a hosted agent's base
	// path. Nil means a2aDefaultTransports.
	Transports []A2ATransport
	// UpstreamAuth is a proxied origin's credential, as a secretRef the internal API decrypts.
	UpstreamAuth *models.UpstreamAuth
}

// generateA2AAgentDeploymentYAML renders the Agent resource as YAML.
func generateA2AAgentDeploymentYAML(in A2AAgentDeploymentInput) (string, error) {
	deployment, err := buildA2AAgentDeploymentYAML(in)
	if err != nil {
		return "", err
	}
	yamlBytes, err := yaml.Marshal(deployment)
	if err != nil {
		return "", fmt.Errorf("failed to marshal A2A agent deployment YAML: %w", err)
	}
	return string(yamlBytes), nil
}

// buildA2AAgentDeploymentYAML assembles the Agent resource.
//
// An empty upstream is refused rather than emitted: the release binding
// publishes its ServiceURL only once it has reconciled, and an Agent published
// before then would route nowhere while looking healthy. The publication
// reconciler retries instead.
func buildA2AAgentDeploymentYAML(in A2AAgentDeploymentInput) (*A2AAgentDeploymentYAML, error) {
	upstreamURL := strings.TrimSpace(in.UpstreamURL)
	if upstreamURL == "" {
		return nil, fmt.Errorf("refusing to publish agent %q: upstream url is not available yet", in.ArtifactName)
	}

	// Non-nil so "no authentication and no CORS" marshals to an empty array
	// rather than null, matching what buildPolicies guarantees for the trait.
	policies := in.Policies
	if policies == nil {
		policies = []map[string]interface{}{}
	}

	transports := in.Transports
	if transports == nil {
		transports = a2aDefaultTransports()
	}

	a2a := A2AConfig{
		ProtocolVersion: a2aProtocolVersion,
		OperationConfigs: A2AOperationConfigs{
			Transports: transports,
			Policies:   policies,
		},
	}
	if len(in.CardPolicies) > 0 {
		a2a.AgentCard = &A2AAgentCard{Public: A2APublicAgentCard{Policies: in.CardPolicies}}
	}

	return &A2AAgentDeploymentYAML{
		ApiVersion: apiVersionA2AAgent,
		Kind:       kindA2AAgent,
		Metadata:   DeploymentMetadata{Name: in.ArtifactName},
		Spec: A2AAgentDeploymentSpec{
			DisplayName: in.DisplayName,
			Version:     a2aAgentVersion,
			Context:     agentGatewayContext(in.AgentName),
			Upstream:    A2AUpstream{URL: upstreamURL, Auth: in.UpstreamAuth},
			A2A:         a2a,
		},
	}, nil
}
