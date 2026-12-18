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

package apply

import (
	"errors"
	"fmt"
	"strings"
)

// kindOrder lists kinds in apply order: referenced resources before the
// resources that reference them. Delete walks it in reverse. A Model names its
// providers and endpoints, and is placed only on gateways that already serve
// them, so it and its gateway config follow both and their gateway configs;
// on delete, Models go before the endpoints and providers they name.
var kindOrder = []string{
	KindMcpServer,
	KindLlmProvider,
	KindModelEndpoint,
	KindMcpProxy,
	KindMcpProxyScope,
	KindLlmProviderGatewayConfig,
	KindModelEndpointGatewayConfig,
	KindModel,
	KindModelGatewayConfig,
	KindAgent,
	KindAgentGatewaySettings,
	KindAgentA2A,
	KindAgentModelConfig,
	KindAgentMcpConfig,
	KindAgentModelConfigSet,
	KindAgentMcpConfigSet,
}

// Order returns the apply position of kind, or -1 for an unknown kind. The
// two agent config kinds share a rank, as do the two set kinds, because
// neither of a pair depends on the other. The sets rank last so they prune
// configs only after the declared ones exist, and first on delete.
func Order(kind string) int {
	switch kind {
	case KindAgentMcpConfig:
		kind = KindAgentModelConfig
	case KindAgentMcpConfigSet:
		kind = KindAgentModelConfigSet
	}
	for i, k := range kindOrder {
		if k == kind {
			return i
		}
	}
	return -1
}

// Sort returns docs ordered by Order, keeping the given (file) order within a
// kind, so dependencies exist before their dependents. The input is not changed.
func Sort(docs []Doc) []Doc {
	out := make([]Doc, 0, len(docs))
	for rank := 0; rank < len(kindOrder); rank++ {
		for _, d := range docs {
			if Order(d.Kind) == rank {
				out = append(out, d)
			}
		}
	}
	// Unknown kinds are rejected by Validate; keep them rather than drop them.
	for _, d := range docs {
		if Order(d.Kind) < 0 {
			out = append(out, d)
		}
	}
	return out
}

// Validate checks every document before any request is made, so a bad file
// fails the whole apply instead of leaving a half-applied set. All problems
// are reported together.
func Validate(docs []Doc) error { return validateIdentity(docs, true) }

// ValidateIdentity is Validate without the spec checks, for delete, which
// reads only each document's kind, name and project.
func ValidateIdentity(docs []Doc) error { return validateIdentity(docs, false) }

// orgLevel reports whether kind is addressed by name alone, with no project:
// two documents of such a kind with one name are the same resource whatever
// project annotation they carry.
func orgLevel(kind string) bool {
	switch kind {
	case KindLlmProvider, KindLlmProviderGatewayConfig, KindMcpServer, KindMcpProxy, KindMcpProxyScope,
		KindModel, KindModelGatewayConfig, KindModelEndpoint, KindModelEndpointGatewayConfig:
		return true
	}
	return false
}

func validateIdentity(docs []Doc, spec bool) error {
	var errs []error
	seen := map[string]Doc{}
	for _, d := range docs {
		if Order(d.Kind) < 0 {
			errs = append(errs, fmt.Errorf("%s: unknown kind %q", d.File, d.Kind))
			continue
		}
		if d.Name == "" {
			errs = append(errs, fmt.Errorf("%s: %s has no metadata.name", d.File, d.Kind))
			continue
		}
		if (d.Kind == KindModelEndpoint || d.Kind == KindModelEndpointGatewayConfig) && d.Name == BuiltInModelEndpoint {
			errs = append(errs, fmt.Errorf("%s: ModelEndpoint %q is the built-in endpoint, which each gateway that serves Models provisions; "+
				"it cannot be created, changed or deleted, so leave it out (Models use it when spec.endpoints is omitted)", d.File, d.Name))
			continue
		}
		if spec && d.Kind == KindMcpProxy {
			errs = append(errs, proxySource(d)...)
		}
		if d.Kind == KindAgent && d.Project == "" {
			errs = append(errs, fmt.Errorf("%s: Agent %q has no project; add the project annotation or pass --project", d.File, d.Name))
		}
		if AgentOwned(d.Kind) && d.Project == "" {
			errs = append(errs, fmt.Errorf("%s: %s %q has no project; add the project annotation or pass --project", d.File, d.Kind, d.Name))
		}
		if (d.Kind == KindAgentA2A || d.Kind == KindAgentGatewaySettings || d.Kind == KindAgentModelConfigSet || d.Kind == KindAgentMcpConfigSet) && d.Name != d.Owner {
			errs = append(errs, fmt.Errorf("%s: %s name %q must equal its agent %q", d.File, d.Kind, d.Name, d.Owner))
		}
		owner := ""
		if AgentOwned(d.Kind) || d.Kind == KindMcpProxyScope {
			owner = d.Owner
		}
		project := d.Project
		if orgLevel(d.Kind) {
			project = ""
		}
		key := d.Kind + "\x00" + project + "\x00" + owner + "\x00" + d.Name
		if prev, ok := seen[key]; ok {
			errs = append(errs, fmt.Errorf("duplicate %s %q in %s and %s", d.Kind, d.Name, prev.File, d.File))
			continue
		}
		seen[key] = d
	}
	return errors.Join(errs...)
}

// proxySource checks an McpProxy's source: a URL (spec.upstream) for a proxy
// written on its own, or the server for one an McpServer's spec.mcpProxy wrote
// (its Owner). A server's proxy is written under its server, so a file cannot
// front a server from a separate McpProxy. It also catches the endpoint list a
// proxy no longer has.
func proxySource(d Doc) []error {
	var errs []error
	spec, _ := d.Body["spec"].(map[string]any)
	if _, ok := spec["endpoints"]; ok {
		errs = append(errs, fmt.Errorf("%s: McpProxy %q: spec.endpoints is gone; a proxy has one endpoint, so put its gateways, security, policies and resilience directly on spec",
			d.File, d.Name))
	}
	server, _ := spec["mcpServer"].(string)
	upstream, _ := spec["upstream"].(map[string]any)
	rawURL, _ := upstream["url"].(string)
	hasURL := strings.TrimSpace(rawURL) != ""
	switch {
	case d.Owner == "" && server != "":
		errs = append(errs, fmt.Errorf("%s: McpProxy %q fronts the MCP server %q; write it under that McpServer's spec.mcpProxy instead",
			d.File, d.Name, server))
	case d.Owner == "" && !hasURL:
		errs = append(errs, fmt.Errorf("%s: McpProxy %q needs spec.upstream.url, the MCP server it proxies; to front an McpServer, use its spec.mcpProxy",
			d.File, d.Name))
	}
	return errs
}
