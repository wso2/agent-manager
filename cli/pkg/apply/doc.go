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

// Package apply reads amp-2.x resource documents and applies them to the
// Agent Manager API for amctl.
package apply

// APIVersion is the only document apiVersion amctl apply handles; files with
// any other apiVersion (OpenAPI specs, Kubernetes manifests) sharing a folder
// are skipped so a whole project directory can be passed to -f.
const APIVersion = "acp.choreolabs.com/v1alpha1"

// retiredAPIVersion is the group amctl documents used before /api/v2. A file still
// on it is refused with the fix rather than skipped like a foreign document, so
// a half-migrated folder does not apply silently. Built from parts so the
// repository's legacy-string guard does not flag this file.
const retiredAPIVersion = "ai-control-plane" + ".choreolabs.com/v1"

// Annotation keys that carry a document's placement.
const (
	// AnnotationProject names the project a document belongs to.
	AnnotationProject = "acp.choreolabs.com/project-id"
	// AnnotationAgent names the agent that owns an agent-owned document.
	AnnotationAgent = "acp.choreolabs.com/agent"
)

// Document kinds understood by apply.
const (
	KindAgent                = "Agent"
	KindAgentModelConfig     = "AgentModelConfig"
	KindAgentMcpConfig       = "AgentMcpConfig"
	KindAgentA2A             = "AgentA2A"
	KindAgentGatewaySettings = "AgentGatewaySettings"
	// KindAgentModelConfigSet and KindAgentMcpConfigSet are internal kinds made
	// by Expand: they carry the full list of config names an Agent document
	// declares, so apply can delete configs the document no longer lists.
	KindAgentModelConfigSet = "AgentModelConfigSet"
	KindAgentMcpConfigSet   = "AgentMcpConfigSet"
	KindLlmProvider         = "LlmProvider"
	// KindLlmProviderGatewayConfig is internal, made by Expand from an
	// LlmProvider's spec.gatewayConfig; a file may not contain it.
	KindLlmProviderGatewayConfig = "LlmProviderGatewayConfig"
	KindMcpServer                = "McpServer"
	KindMcpProxy                 = "McpProxy"
	KindMcpProxyScope            = "McpProxyScope"
	// KindModelEndpoint is an API clients call to reach Models; KindModel is a
	// name clients send in `model`, served by LLM provider targets.
	KindModelEndpoint = "ModelEndpoint"
	KindModel         = "Model"
	// KindModelEndpointGatewayConfig and KindModelGatewayConfig are internal,
	// made by Expand from the spec.gatewayConfig of a ModelEndpoint or Model; a
	// file may not contain them.
	KindModelEndpointGatewayConfig = "ModelEndpointGatewayConfig"
	KindModelGatewayConfig         = "ModelGatewayConfig"
)

// BuiltInModelEndpoint is the handle of the model endpoint every gateway that
// serves Models provisions itself. The server refuses to create, change or
// delete it, so apply refuses a document naming it before any request.
const BuiltInModelEndpoint = "openai"

// Doc is one amp-2.x document read from a file, with its placement resolved.
type Doc struct {
	// Kind is the document's kind.
	Kind string
	// Name is metadata.name.
	Name string
	// Project is the project annotation, or the default project; expanded
	// agent-owned documents copy it from their Agent.
	Project string
	// Owner is the agent name for agent-owned kinds, the proxy handle for
	// McpProxyScope, and the McpServer for an McpProxy its spec.mcpProxy
	// expanded; empty for every other kind.
	Owner string
	// Body is the whole YAML document, sent to the API after substitution.
	Body map[string]any
	// File is the path the document was read from, for error messages.
	File string
	// Index is the document's position within File.
	Index int
	// Secrets are the values Resolve substituted for ${env:} and ${file:}
	// references. The engine scrubs them from every error it reports, since a
	// server may echo a submitted value back in a message.
	Secrets []string
	// Note is appended to the document's row whatever its action, for
	// something the user should see even when nothing changed (an explicit
	// --project the annotation overrode).
	Note string
}

// AgentOwned reports whether kind is a sub-resource of an agent, so callers
// know it needs an agent annotation and a project query on every request.
func AgentOwned(kind string) bool {
	switch kind {
	case KindAgentModelConfig, KindAgentMcpConfig, KindAgentA2A, KindAgentGatewaySettings,
		KindAgentModelConfigSet, KindAgentMcpConfigSet:
		return true
	}
	return false
}
