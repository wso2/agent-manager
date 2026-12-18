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

// Package managedv1 is the typed face of modkit.ManagedResources: the kinds of core resource a module may manage,
// the spec each takes, and helpers that check the spec's type against the kind at compile time.
package managedv1

import (
	"context"
	"encoding/json"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// Kind is a kind of core resource whose spec is T.
type Kind[T any] string

// The kinds a module may list in Manifest.Manages.
const (
	LLMProviderTemplate Kind[Template] = "llm_provider_template/v1"
	LLMProvider         Kind[Provider] = "llm_provider/v1"
	MCPServer           Kind[Server]   = "mcp_server/v1"
	// ModelEndpoint is a model endpoint. The built-in `openai` may be applied: the managed row then stands for the
	// endpoint every gateway provisions, and stays read-only to users.
	ModelEndpoint Kind[ModelEndpointSpec] = "model_endpoint/v1"
	// Model is a Model. Its targets name providers, and its endpoints endpoints, by handle.
	Model Kind[ModelSpec] = "model/v1"
)

// Item is one resource as the outside system has it.
type Item[T any] struct {
	Spec T
	// Revision orders the source's versions of the item: a newer one replaces the row, an older or equal one
	// changes nothing.
	Revision int64
	// SourceLabel names the source to users, such as the gateway's name.
	SourceLabel string
}

// Endpoint is an upstream and its credential. Credentials follow the REST API's rules: an endpoint with no
// AuthType has no credential (a stored one is removed), a nil Credential keeps the stored one, and an empty one
// is refused.
type Endpoint struct {
	URL        string
	Ref        string
	AuthType   string
	AuthHeader string
	Credential *string
	// APIVersion is the provider API version a request sends, such as Azure OpenAI's api-version.
	APIVersion string
}

// Template is an LLM provider template.
type Template struct {
	Handle, DisplayName, Description                   string
	EndpointURL, AuthType, AuthHeader, AuthValuePrefix string
	LogoURL, OpenAPISpecURL                            string
}

// Provider is an LLM provider. Template names its template by handle.
type Provider struct {
	Handle, DisplayName, Description, Template string
	Main, Sandbox                              *Endpoint
	ModelProviders                             json.RawMessage
	OpenAPI                                    string
}

// Server is an MCP server, with what it offers as the source reports it. On an update, a nil Tools, Prompts or
// Resources keeps the list the row holds; an empty JSON array clears it.
type Server struct {
	Handle, DisplayName, Description string
	Upstream                         Endpoint
	SpecVersions                     []string
	Tools, Prompts, Resources        json.RawMessage
}

// ModelEndpointSpec is a model endpoint: the path a gateway serves Models on and the format clients call it in.
type ModelEndpointSpec struct {
	Handle, DisplayName, Description, Version string
	Context, InboundFormat                    string
}

// ModelSpec is a Model: the name clients send in `model`, the endpoints that serve it and the provider targets
// behind it. Routing is the routing policy as JSON, or empty.
type ModelSpec struct {
	Handle, DisplayName, Description, Version, ModelName string
	Endpoints                                            []string
	Targets                                              []ModelTarget
	Routing                                              json.RawMessage
}

// ModelTarget is a provider a Model routes to, by the provider's handle, and the upstream model name it calls.
type ModelTarget struct {
	Provider, Name, Alias string
}

// Do runs fn in one unit of work of the calling module (see modkit.ManagedResources.Do).
func Do(ctx context.Context, rt modkit.Runtime, fn func(ctx context.Context, u modkit.ManagedTx) error) error {
	return rt.Core().Managed().Do(ctx, fn)
}

// Apply creates or updates the row it.Spec names, inside a unit of work.
func Apply[T any](u modkit.ManagedTx, k Kind[T], it Item[T]) (modkit.ApplyResult, error) {
	return u.Apply(string(k), it.Spec, it.Revision, it.SourceLabel)
}

// Detach ends the module's management of the row with the handle, inside a unit of work.
func Detach[T any](u modkit.ManagedTx, k Kind[T], handle string) error {
	return u.Detach(string(k), handle)
}

// List is the calling module's rows of the kind in the context's organization.
func List[T any](ctx context.Context, rt modkit.Runtime, k Kind[T]) ([]modkit.ManagedRow, error) {
	return rt.Core().Managed().List(ctx, string(k))
}
